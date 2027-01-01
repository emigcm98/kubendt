import { act, renderHook } from '@testing-library/react';
import { useApply } from './useApply';

const answer = (status, data) => ({ ok: status < 400, status, json: async () => data });

// Applies a plan with the answers in turn, an Error being one that never came.
const applied = async (plan, answers, again) => {
  global.fetch = jest.fn();
  answers.forEach((a) =>
    a instanceof Error
      ? global.fetch.mockRejectedValueOnce(a)
      : global.fetch.mockResolvedValueOnce(a)
  );
  const edit = { headers: () => ({ 'X-Kubendt-Edit': 'e1' }), lose: jest.fn() };
  const { result } = renderHook(() => useApply('lab', edit));
  let done;
  await act(async () => {
    done = await result.current.apply(plan, again);
  });
  const calls = global.fetch.mock.calls.map(
    ([url, { method }]) => `${method} ${url.slice(url.search(/\/(network|drivers|pods)\//))}`
  );
  return { done, edit, result, calls };
};

const modify = { scale: [] };
// Two undos on r1, a row of h2 that only goes with a restart.
const undo = {
  rows: [
    { id: 3, pod: 'h2-0', action: 'set_mac', restart: true },
    { id: 9, pod: 'r1-0', action: 'ospf_add_network', undo: { type: 'ospf_remove_network' } },
    { id: 7, pod: 'r1-0', action: 'set_ip', undo: { type: 'remove_ip' } },
  ],
  takes: [{ id: 4, pod: 'h2-0', action: 'x', by: 3 }],
  configure: {
    targets: [{ pod: 'r1-0', actions: [{ type: 'ospf_remove_network' }, { type: 'remove_ip' }] }],
  },
  forget: [
    { pod: 'h2-0', id: 3 },
    { pod: 'h2-0', id: 4 },
  ],
  restart: ['h2-0'],
};
const ran = (...statuses) =>
  answer(200, {
    failures: statuses.filter((s) => s === 'failed').length,
    action_results: statuses.map((status, i) => ({
      pod: 'r1-0',
      resolved_pod: 'r1-0',
      action: ['ospf_remove_network', 'remove_ip'][i],
      status,
      error: status === 'failed' ? 'no such network' : undefined,
    })),
    warnings: [{ kind: 'a' }],
  });

test('a change goes under its edit, and stays on its way until the editor is left', async () => {
  const { done, result, calls } = await applied({ modify }, [answer(200, { took_time: '3s' })], {
    force: true,
  });
  expect(done).toEqual({ took_time: '3s', warnings: [] });
  expect(result.current).toMatchObject({ applying: true, failure: null });
  expect(calls).toEqual(['POST /network/modify-network/lab?force=true']);
  const { headers, body } = global.fetch.mock.calls[0][1];
  expect(headers['X-Kubendt-Edit']).toBe('e1');
  expect(body).toBe('{"scale":[]}');
});

test('one that does not go through says why, with the end of the logs', async () => {
  const logs = [{ pod: 'r1-0', restarts: 2, log: 'no such command' }];
  const { done, result } = await applied({ modify }, [
    answer(500, { error: 'not Ready', pod_logs: logs }),
  ]);
  expect(done).toBeNull();
  expect(result.current.applying).toBe(false);
  expect(result.current.failure).toMatchObject({
    title: 'The changes did not go through',
    error: 'not Ready',
  });
  expect(result.current.failure.logs).toMatch(/r1-0, restarted 2 times.*\nno such command/);
  act(() => result.current.forget());
  expect(result.current.failure).toBeNull();
  const cut = await applied({ modify }, [new Error('cut')]);
  expect(cut.result.current.failure).toMatchObject({ title: 'No answer came back', error: 'cut' });
});

test('the undos go first, then the modify, then each pod forgets and starts again', async () => {
  const { done, calls, result } = await applied({ modify, undo }, [
    ran('success', 'success'),
    answer(200, { message: 'done', warnings: [{ kind: 'b' }] }),
    answer(200, {}),
    answer(404, { error: 'operation not found' }),
    answer(200, { warnings: [{ kind: 'c' }], replay: { total: 3, replayed: 2, pruned: 1 } }),
  ]);
  expect(calls).toEqual([
    'POST /network/configure/lab',
    'POST /network/modify-network/lab',
    'DELETE /drivers/history/namespace/lab/pod/h2-0/3',
    // One that the modify took already is as wanted.
    'DELETE /drivers/history/namespace/lab/pod/h2-0/4',
    'PATCH /pods/restart/lab/h2-0',
  ]);
  expect(JSON.parse(global.fetch.mock.calls[0][1].body)).toEqual(undo.configure);
  expect(global.fetch.mock.calls.every(([, o]) => o.headers['X-Kubendt-Edit'] === 'e1')).toBe(true);
  // What the replay of the pod dropped is a warning of it.
  const pruned = {
    node: 'h2-0',
    kind: 'replay_pruned',
    detail: '1 action of its configuration did not run again and left its history.',
  };
  expect(done).toEqual({
    message: 'done',
    warnings: [{ kind: 'a' }, { kind: 'b' }, { kind: 'c' }, pruned],
  });
  expect(result.current.step).toBe('Starting h2-0 again...');
});

test('with no change of the topology no modify is sent, and the answer is its own', async () => {
  const { done, calls } = await applied({ modify: null, undo }, [
    ran('success', 'skipped'),
    answer(200, {}),
    answer(200, {}),
    answer(200, {}),
  ]);
  expect(calls).toHaveLength(4);
  expect(calls.join()).not.toMatch(/modify-network/);
  expect(done).toMatchObject({
    title: 'Configuration taken away',
    message: '4 actions are out of the lab.',
  });
});

test('an undo its node refuses stops it there, and says which row it was', async () => {
  const { done, calls, result } = await applied({ modify, undo }, [ran('success', 'failed')]);
  expect(done).toBeNull();
  expect(calls).toEqual(['POST /network/configure/lab']);
  expect(result.current.failure).toMatchObject({
    title: 'The configuration was not taken away',
    error: 'r1-0: remove_ip: no such network',
    // The second undo sent to r1 is the one of its second row.
    refused: [{ pod: 'r1-0', id: 7 }],
  });
  const refused = await applied({ modify, undo }, [answer(400, { error: 'unknown action' })]);
  expect(refused.result.current.failure).toMatchObject({ error: 'unknown action' });
  expect(refused.result.current.failure.refused).toBeUndefined();
});

test('a pod that does not start again as it should is told, with what the backend adds', async () => {
  const { done, calls, result } = await applied({ modify: null, undo }, [
    ran('success', 'success'),
    answer(200, {}),
    answer(200, {}),
    answer(500, { error: 'replay failed', details: 'ospf: no such area' }),
  ]);
  expect(done).toBeNull();
  expect(calls.at(-1)).toBe('PATCH /pods/restart/lab/h2-0');
  expect(result.current.failure).toMatchObject({
    title: 'h2-0 did not start again as it should',
    error: 'replay failed\nospf: no such area',
  });
  const kept = await applied({ modify: null, undo }, [
    ran('success', 'success'),
    answer(500, { error: 'no' }),
  ]);
  expect(kept.calls).toHaveLength(2);
  expect(kept.result.current.failure.title).toBe('h2-0 did not start again as it should');
});

test('with no Meshnet it can be forced, without sending the undos again', async () => {
  const gate = await applied({ modify, undo }, [
    ran('success', 'success'),
    answer(412, { error: 'x', reason: 'meshnet_missing' }),
  ]);
  const { failure } = gate.result.current;
  expect(failure).toMatchObject({
    needsMeshnet: true,
    plan: { modify, undo },
    done: { undos: true },
  });
  const forced = await applied(
    failure.plan,
    [answer(200, {}), answer(200, {}), answer(200, {}), answer(200, {})],
    { force: true, done: failure.done }
  );
  expect(forced.calls[0]).toBe('POST /network/modify-network/lab?force=true');
  expect(forced.calls).toHaveLength(4);
});

test('an edit that is over is told apart, whichever step finds it', async () => {
  const lost = answer(409, { error: 'x', code: 'EDIT_LOST' });
  for (const answers of [
    [lost],
    [ran('success', 'success'), lost],
    [ran('success', 'success'), answer(200, {}), lost],
    [ran('success', 'success'), answer(200, {}), answer(200, {}), answer(200, {}), lost],
  ]) {
    // eslint-disable-next-line no-await-in-loop
    const over = await applied({ modify, undo }, answers);
    expect(over.done).toBe(false);
    expect(over.edit.lose).toHaveBeenCalled();
    expect(over.result.current).toMatchObject({ applying: false, failure: null });
    expect(over.calls).toHaveLength(answers.length);
  }
});
