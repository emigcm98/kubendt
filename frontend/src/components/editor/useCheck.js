import { useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

const WAIT_MS = 500;
const AGAIN_MS = 3000;

const NOTHING = { phase: 'empty', warnings: [], pods: [], told: false, undo: null };
const wrong = (error) => ({ ...NOTHING, phase: 'wrong', error });
const NO_ROWS = [];

const ask = async (path, body, signal) => {
  const res = await fetch(`${API_BASE_URL}${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
    signal,
  });
  return { res, data: await res.json().catch(() => null) };
};

// What the backend says of the topology drawn, asked a moment after it stops
// changing. phase is empty, checking, same, ok or wrong, and on a lab that runs
// ok comes with the modify that takes it there and what that does to its pods,
// told while it checks what follows an ok. start is what the namespace has, read
// again it is asked again, and so it is by outside, whether the external network
// may be used. onBusy is called a while after an operation was found in course.
// taking is the rows of the applied configuration to take away: their plan comes
// as undo, and same says the topology itself does not change.
export const useCheck = (namespace, wanted, start, outside, onBusy, taking = NO_ROWS) => {
  const [check, setCheck] = useState(NOTHING);
  const body = wanted?.nodes.length ? JSON.stringify(wanted) : '';
  const runs = !!start?.runs;
  const rows = runs && taking.length ? JSON.stringify({ rows: taking }) : '';

  useEffect(() => {
    if (!body) {
      setCheck(
        runs ? wrong('A lab needs a node. To take it all away, leave and clear it there.') : NOTHING
      );
      return undefined;
    }
    setCheck((was) => ({ ...was, phase: 'checking' }));
    const stop = new AbortController();
    let timer = setTimeout(async () => {
      try {
        const [{ res, data }, undo] = await Promise.all([
          ask(`/network/diff-network/${namespace}`, body, stop.signal),
          rows ? ask(`/network/undo-conf/${namespace}`, rows, stop.signal) : null,
        ]);
        if (stop.signal.aborted) return;
        if (!res.ok) {
          setCheck(wrong(data?.error || `HTTP ${res.status}`));
          if (data?.current_operation) timer = setTimeout(onBusy, AGAIN_MS);
        } else if (!!data?.deploy === runs) {
          // Someone deployed or cleared it, before this edit or past it.
          setCheck(
            wrong(
              runs
                ? 'This namespace has no topology any more. Leave the editor to see it.'
                : 'This namespace has a topology now. Leave the editor to see it.'
            )
          );
        } else if (undo && !undo.res.ok) {
          setCheck(wrong(undo.data?.error || `HTTP ${undo.res.status}`));
        } else {
          setCheck({
            phase: data.same && !undo ? 'same' : 'ok',
            told: !data.same || !!undo,
            same: !!data.same,
            warnings: data.warnings || [],
            pods: data.pods || [],
            modify: data.modify,
            undo: undo?.data || null,
          });
        }
      } catch (err) {
        if (!stop.signal.aborted) setCheck(wrong(err.message));
      }
    }, WAIT_MS);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  }, [namespace, body, rows, start, runs, outside, onBusy]);

  return check;
};
