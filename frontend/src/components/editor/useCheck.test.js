import { act, renderHook } from '@testing-library/react';
import { useCheck } from './useCheck';

const answer = (status, data) => ({ ok: status < 400, status, json: async () => data });
const drawn = { nodes: [{ name: 'r1' }], links: [] };
const [empty, lab] = [{ runs: false }, { runs: true }];

const onBusy = jest.fn();

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

const settled = (ms = 600) =>
  act(async () => {
    jest.advanceTimersByTime(ms);
    // The answer and its JSON.
    for (let i = 0; i < 6; i += 1) await Promise.resolve();
  });
const asked = async (start, ...answers) => {
  global.fetch = jest.fn();
  answers.forEach((a) => global.fetch.mockResolvedValueOnce(a));
  const hook = renderHook(({ s, wanted }) => useCheck('lab', wanted, s, true, onBusy), {
    initialProps: { s: start, wanted: drawn },
  });
  expect(hook.result.current.phase).toBe('checking');
  await settled();
  return hook;
};

test('a lab that runs is ready with its modify and what it does to the pods', async () => {
  const modify = { add: { nodes: [{ name: 'r1' }] } };
  const pods = [{ pod: 'r1-0', change: 'created' }];
  const { result } = await asked(lab, answer(200, { same: false, modify, pods, warnings: null }));
  expect(result.current).toEqual({ phase: 'ok', told: true, modify, pods, warnings: [] });
  const same = await asked(lab, answer(200, { same: true, modify: {}, pods: [], warnings: [] }));
  expect(same.result.current).toMatchObject({ phase: 'same', told: false });
});

test('what was told stays in sight while the next change is checked', async () => {
  const ok = answer(200, { same: false, modify: { scale: [] }, pods: [] });
  const { result, rerender } = await asked(lab, ok, answer(200, { same: true, modify: {} }));
  rerender({ s: lab, wanted: { ...drawn, links: [{ node: 'r1' }] } });
  expect(result.current).toMatchObject({ phase: 'checking', told: true });
  await settled();
  expect(result.current).toMatchObject({ phase: 'same', told: false });
});

test('an empty one is ready to deploy, and either found as the other is wrong', async () => {
  const deploy = answer(200, { same: false, deploy: true, modify: {}, pods: [], warnings: [] });
  const change = answer(200, { same: false, modify: {}, pods: [], warnings: [] });
  expect((await asked(empty, deploy)).result.current.phase).toBe('ok');
  expect((await asked(empty, change)).result.current.error).toMatch(/has a topology now/);
  expect((await asked(lab, deploy)).result.current.error).toMatch(/no topology any more/);
});

test('an operation in course is told of to read the lab again, which asks again', async () => {
  const { result, rerender } = await asked(
    lab,
    answer(409, { error: 'in progress', current_operation: 'modify-network' }),
    answer(200, { same: true }),
    answer(400, { error: 'no such image' })
  );
  expect(result.current).toMatchObject({ phase: 'wrong', error: 'in progress' });
  expect(onBusy).not.toHaveBeenCalled();
  await settled(3000);
  expect(onBusy).toHaveBeenCalledTimes(1);
  rerender({ s: { runs: true }, wanted: drawn });
  await settled();
  expect(result.current.phase).toBe('same');
  rerender({ s: { runs: true }, wanted: drawn });
  await settled();
  expect(result.current).toMatchObject({ phase: 'wrong', error: 'no such image' });
  // What is refused for itself is not asked again until it changes.
  await settled(10000);
  expect(global.fetch).toHaveBeenCalledTimes(3);
  expect(onBusy).toHaveBeenCalledTimes(1);
});

test('a lab is not emptied from here, a drawing with nothing on it is just that', () => {
  const nothing = { nodes: [], links: [] };
  const check = (start) => renderHook(() => useCheck('lab', nothing, start, true)).result.current;
  expect(check(empty).phase).toBe('empty');
  expect(check(lab)).toMatchObject({
    phase: 'wrong',
    error: expect.stringMatching(/needs a node/),
  });
});
