import { useState } from 'react';
import { API_BASE_URL } from '../../config';
import { podLogTailsText } from '../podLogTails';

const IDLE = { applying: false, step: '', failure: null };
const path = (...parts) => parts.map(encodeURIComponent).join('/');

// What is left is asked of the lab again after any of these.
const AGAIN = 'What is left to apply is checked again.';

// The undos of a configure that did not run, a line each.
const failedUndos = (data) =>
  (data?.action_results || [])
    .filter((r) => r.status === 'failed')
    .map((r) => `${r.resolved_pod || r.pod}: ${r.action}: ${r.error || 'rejected'}`);

// The rows whose undo failed. A pod's results come in the order its undos
// were sent, which is the plan's.
const refusedRows = (undo, data) => {
  const sent = new Map();
  for (const row of undo.rows || []) {
    if (row.undo) sent.set(row.pod, [...(sent.get(row.pod) || []), row]);
  }
  const seen = new Map();
  const rows = [];
  for (const r of data?.action_results || []) {
    const pod = r.resolved_pod || r.pod;
    const i = seen.get(pod) || 0;
    seen.set(pod, i + 1);
    const row = sent.get(pod)?.[i];
    if (r.status === 'failed' && row?.undo.type === r.action) rows.push({ pod, id: row.id });
  }
  return rows;
};

// What a restart's replay could not run again leaves the history, which is
// told as a warning of that pod.
const prunedOf = (pod, data) => {
  const n = data?.replay?.pruned || 0;
  const what = n === 1 ? 'action' : 'actions';
  return n
    ? [
        {
          node: pod,
          kind: 'replay_pruned',
          detail: `${n} ${what} of its configuration did not run again and left its history.`,
        },
      ]
    : [];
};

// Applies an edit, under that edit so that nobody else gets in between: the
// undos of the configuration taken away, the modify, and then the rows that
// only go by being forgotten, each pod's right before it starts again. step
// says where it is, and failure why the last one did not go through, with
// needsMeshnet when the modify goes if it is forced, and refused for the rows
// whose undo their node did not take.
export const useApply = (namespace, edit) => {
  const [state, setState] = useState(IDLE);

  // Answers what the backend did, null when it did not go through whole and
  // false when the edit was over. What is done is not sent again: done is the
  // steps a forced second try skips.
  const apply = async ({ modify, undo }, { force = false, done = {} } = {}) => {
    let stopped = null;
    const send = async (step, method, url, body) => {
      setState({ applying: true, step, failure: null });
      const res = await fetch(`${API_BASE_URL}${url}`, {
        method,
        headers: { ...(body ? { 'Content-Type': 'application/json' } : {}), ...edit.headers() },
        body: body ? JSON.stringify(body) : undefined,
      });
      const data = await res.json().catch(() => null);
      if (data?.code === 'EDIT_LOST') stopped = 'lost';
      return { res, data };
    };
    const fail = (failure) => {
      setState({ ...IDLE, failure });
      return null;
    };
    const lost = () => {
      setState(IDLE);
      edit.lose();
      return false;
    };

    // With no modify the answer is the editor's own.
    const rows = (undo?.rows?.length || 0) + (undo?.takes?.length || 0);
    let answer = {
      title: 'Configuration taken away',
      message: `${rows} ${rows === 1 ? 'action is' : 'actions are'} out of the lab.`,
    };
    let at = 'The configuration was not taken away';
    try {
      const undos = undo?.configure?.targets?.length ? undo.configure : null;
      if (undos && !done.undos) {
        const { res, data } = await send(
          'Taking configuration away...',
          'POST',
          `/network/configure/${path(namespace)}`,
          undos
        );
        if (stopped) return lost();
        if (!res.ok) return fail({ title: at, error: data?.error || `HTTP ${res.status}` });
        const failed = failedUndos(data);
        if (failed.length || data?.failures > 0) {
          return fail({
            title: at,
            error: failed.join('\n') || (data.errors || []).map((e) => e.error).join('\n'),
            logs: `What else was sent went. ${AGAIN}`,
            refused: refusedRows(undo, data),
          });
        }
        answer = { ...answer, warnings: data?.warnings || [] };
      }

      at = 'The changes did not go through';
      if (modify) {
        const { res, data } = await send(
          'Applying topology changes...',
          'POST',
          `/network/modify-network/${path(namespace)}${force ? '?force=true' : ''}`,
          modify
        );
        if (stopped) return lost();
        if (!res.ok) {
          return fail({
            title: at,
            needsMeshnet: res.status === 412 && data?.reason === 'meshnet_missing',
            // What a forced try sends, the undos being in already.
            plan: { modify, undo },
            done: { undos: true },
            error: data?.error || `HTTP ${res.status}`,
            logs: podLogTailsText(data?.pod_logs),
          });
        }
        // The modify's answer is the one told, with every warning.
        answer = { ...data, warnings: [...(answer.warnings || []), ...(data?.warnings || [])] };
      }

      for (const pod of undo?.restart || []) {
        at = `${pod} did not start again as it should`;
        for (const row of (undo.forget || []).filter((r) => r.pod === pod)) {
          // eslint-disable-next-line no-await-in-loop
          const { res, data } = await send(
            `Starting ${pod} again...`,
            'DELETE',
            `/drivers/history/namespace/${path(namespace)}/pod/${path(pod, String(row.id))}`
          );
          if (stopped) return lost();
          // One that is gone already is what was wanted.
          if (!res.ok && res.status !== 404) {
            return fail({ title: at, error: data?.error || `HTTP ${res.status}`, logs: AGAIN });
          }
        }
        // eslint-disable-next-line no-await-in-loop
        const { res, data } = await send(
          `Starting ${pod} again...`,
          'PATCH',
          `/pods/restart/${path(namespace, pod)}`
        );
        if (stopped) return lost();
        if (!res.ok) {
          return fail({
            title: at,
            error: [data?.error || `HTTP ${res.status}`, data?.details].filter(Boolean).join('\n'),
            logs: `Its rows are out of the history already. ${AGAIN}`,
          });
        }
        answer = {
          ...answer,
          warnings: [...(answer.warnings || []), ...(data?.warnings || []), ...prunedOf(pod, data)],
        };
      }
    } catch (err) {
      return fail({
        title: 'No answer came back',
        error: err.message,
        logs: `The changes may still be going in. ${AGAIN}`,
      });
    }
    return answer;
  };

  return { ...state, apply, forget: () => setState(IDLE) };
};
