import { act, renderHook } from '@testing-library/react';
import { useApply } from './useApply';

const answer = (status, data) => ({ ok: status < 400, status, json: async () => data });
const applied = async (res, force) => {
  global.fetch = jest.fn(async () => {
    if (res instanceof Error) throw res;
    return res;
  });
  const edit = { headers: () => ({ 'X-Kubendt-Edit': 'e1' }), lose: jest.fn() };
  const { result } = renderHook(() => useApply('lab', edit));
  let done;
  await act(async () => {
    done = await result.current.apply({ scale: [] }, force);
  });
  return { done, edit, result };
};

test('a change goes under its edit, and stays on its way until the editor is left', async () => {
  const { done, result } = await applied(answer(200, { took_time: '3s' }), true);
  expect(done).toEqual({ took_time: '3s' });
  expect(result.current).toMatchObject({ applying: true, failure: null });
  const [url, { headers, body }] = global.fetch.mock.calls[0];
  expect(url).toMatch(/modify-network\/lab\?force=true$/);
  expect(headers['X-Kubendt-Edit']).toBe('e1');
  expect(body).toBe('{"scale":[]}');
});

test('one that does not go through says why, with the end of the logs', async () => {
  const logs = [{ pod: 'r1-0', restarts: 2, log: 'no such command' }];
  const { done, result } = await applied(answer(500, { error: 'not Ready', pod_logs: logs }));
  expect(done).toBeNull();
  expect(result.current.applying).toBe(false);
  expect(result.current.failure).toMatchObject({
    title: 'The changes did not go through',
    error: 'not Ready',
  });
  expect(result.current.failure.logs).toMatch(/r1-0, restarted 2 times.*\nno such command/);
  act(() => result.current.forget());
  expect(result.current.failure).toBeNull();
  const cut = await applied(new Error('cut'));
  expect(cut.result.current.failure).toMatchObject({ title: 'No answer came back', error: 'cut' });
});

test('with no Meshnet it can be forced, and an edit that is over is told apart', async () => {
  const gate = await applied(answer(412, { error: 'x', reason: 'meshnet_missing' }));
  expect(gate.result.current.failure).toMatchObject({
    needsMeshnet: true,
    modify: { scale: [] },
  });
  const over = await applied(answer(409, { error: 'x', code: 'EDIT_LOST' }));
  expect(over.done).toBe(false);
  expect(over.edit.lose).toHaveBeenCalled();
  expect(over.result.current).toMatchObject({ applying: false, failure: null });
});
