import { act, renderHook, waitFor } from '@testing-library/react';
import { useEdit } from './useEdit';

// A backend with one edit at a time, as the real one.
let calls;
let held;
const answer = (status, data) => ({ ok: status < 400, status, json: async () => data });
beforeEach(() => {
  calls = [];
  held = null;
  let last = 0;
  global.fetch = jest.fn(async (url, { method, headers }) => {
    const id = headers['X-Kubendt-Edit'];
    calls.push(`${method} ${id || ''}`.trim());
    if (method === 'POST') {
      if (held) return answer(409, { error: "'ana' is editing this lab", code: 'BEING_EDITED' });
      last += 1;
      held = `e${last}`;
      return answer(200, { id: held });
    }
    if (method === 'PUT') {
      return held === id ? answer(200, {}) : answer(409, { code: 'EDIT_LOST' });
    }
    if (held === id) held = null;
    return answer(200, {});
  });
});
afterEach(() => jest.useRealTimers());

test('the namespace is held while the editor is open and let go after', async () => {
  const { result, unmount } = renderHook(() => useEdit('lab'));
  expect(result.current.phase).toBe('opening');
  await waitFor(() => expect(result.current.phase).toBe('open'));
  expect(result.current.headers()).toEqual({ 'X-Kubendt-Edit': 'e1' });
  unmount();
  // The next one waits for that end, or it would find itself refused.
  const next = renderHook(() => useEdit('lab'));
  await waitFor(() => expect(next.result.current.phase).toBe('open'));
  expect(calls).toEqual(['POST', 'DELETE e1', 'POST']);
  await act(() => next.result.current.finish());
  expect(held).toBeNull();
  next.unmount();
  expect(calls).toEqual(['POST', 'DELETE e1', 'POST', 'DELETE e2']);
});

test('leaving before it is open ends it too', async () => {
  const { result, unmount } = renderHook(() => useEdit('lab'));
  await act(() => result.current.finish());
  expect(calls).toEqual(['POST', 'DELETE e1']);
  expect(held).toBeNull();
  unmount();
});

test('one that another holds is refused with the reason, and can be tried again', async () => {
  held = 'ana';
  const { result, unmount } = renderHook(() => useEdit('lab'));
  await waitFor(() => expect(result.current.phase).toBe('refused'));
  expect(result.current.error).toMatch(/'ana' is editing/);
  held = null;
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.phase).toBe('open'));
  unmount();
});

const minutes = (n) =>
  act(async () => {
    jest.advanceTimersByTime(n * 60000);
  });

test('it is kept every minute, and one ended from outside is lost', async () => {
  jest.useFakeTimers();
  const { result, unmount } = renderHook(() => useEdit('lab'));
  await waitFor(() => expect(result.current.phase).toBe('open'));
  await minutes(1);
  expect(calls).toEqual(['POST', 'PUT e1']);
  expect(result.current.phase).toBe('open');
  held = null;
  await minutes(1);
  expect(result.current.phase).toBe('lost');
  await minutes(3);
  expect(calls).toEqual(['POST', 'PUT e1', 'PUT e1']);
  unmount();
});
