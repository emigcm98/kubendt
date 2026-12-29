import { act, renderHook } from '@testing-library/react';
import { emptyDraft, startOf } from './draft';
import { dropDraft, storedDraft, useDraft } from './useDraft';

const withNode = (name) => (d) => ({ ...d, nodes: [...d.nodes, { name }] });
const names = (result) => result.current.draft.nodes.map((n) => n.name);

beforeEach(() => localStorage.clear());

test('each change is a step back and forth, and one that changes nothing is none', () => {
  const { result } = renderHook(() => useDraft('lab'));
  expect(result.current.canUndo).toBe(false);
  act(() => {
    // Two in one gesture add up.
    result.current.change(withNode('a'));
    result.current.change(withNode('b'));
    result.current.change((d) => d);
  });
  expect(names(result)).toEqual(['a', 'b']);
  act(() => result.current.undo());
  expect(names(result)).toEqual(['a']);
  act(() => result.current.redo());
  expect(names(result)).toEqual(['a', 'b']);
  act(() => result.current.undo());
  act(() => result.current.change(withNode('c')));
  expect(names(result)).toEqual(['a', 'c']);
  expect(result.current.canRedo).toBe(false);
});

test('it is kept in the browser by namespace, until it is empty or dropped', () => {
  const { result, unmount } = renderHook(() => useDraft('lab'));
  act(() => result.current.change(withNode('a')));
  unmount();
  expect(storedDraft('lab').nodes).toEqual([{ name: 'a' }]);
  expect(storedDraft('other')).toBeNull();
  const again = renderHook(() => useDraft('lab'));
  expect(names(again.result)).toEqual(['a']);
  act(() => again.result.current.change(emptyDraft()));
  expect(storedDraft('lab')).toBeNull();
  act(() => again.result.current.undo());
  expect(storedDraft('lab')).not.toBeNull();
  dropDraft('lab');
  expect(storedDraft('lab')).toBeNull();
});

test('what is no draft in the storage is no draft', () => {
  for (const odd of ['not json', '{}', '{"nodes": 3}', 'null']) {
    localStorage.setItem('kubendt.draft.lab', odd);
    expect(storedDraft('lab')).toBeNull();
  }
});

const lab = (image = 'x:1') =>
  startOf({ nodes: [{ name: 'r1', image }], links: [], layout: { positions: {} } }, []);

test('on a lab that runs it starts as the lab, and only a change of it is kept', () => {
  const { result, unmount } = renderHook(() => useDraft('lab'));
  expect(result.current.start).toBeNull();
  act(() => result.current.open(lab()));
  expect(names(result)).toEqual(['r1']);
  expect(result.current).toMatchObject({ changed: false, strange: false, canUndo: false });
  expect(storedDraft('lab')).toBeNull();
  act(() => result.current.change(withNode('r2')));
  expect(result.current.changed).toBe(true);
  expect(storedDraft('lab').nodes).toHaveLength(2);
  act(() => result.current.undo());
  expect(result.current.changed).toBe(false);
  expect(storedDraft('lab')).toBeNull();
  act(() => result.current.redo());
  unmount();
  // Found again on the same lab it goes on, with nothing to ask.
  const again = renderHook(() => useDraft('lab'));
  act(() => again.result.current.open(lab()));
  expect(names(again.result)).toEqual(['r1', 'r2']);
  expect(again.result.current).toMatchObject({ changed: true, strange: false });
});

test('a draft of another lab says so until it is taken or left', () => {
  const { result, unmount } = renderHook(() => useDraft('lab'));
  act(() => result.current.open(lab()));
  act(() => result.current.change(withNode('r2')));
  // The lab changed while the edit was lost.
  act(() => result.current.open(lab('x:2')));
  expect(names(result)).toEqual(['r1', 'r2']);
  expect(result.current.strange).toBe(true);
  act(() => result.current.adopt());
  expect(result.current).toMatchObject({ strange: false, changed: true });
  unmount();

  const next = renderHook(() => useDraft('lab'));
  act(() => next.result.current.open(lab('x:3')));
  expect(next.result.current.strange).toBe(true);
  act(() => {
    next.result.current.change(next.result.current.start.draft);
    next.result.current.adopt();
  });
  expect(next.result.current).toMatchObject({ strange: false, changed: false });
  // Undo brings the draft back, as one of the lab as it is now.
  act(() => next.result.current.undo());
  expect(names(next.result)).toEqual(['r1', 'r2']);
  expect(next.result.current.strange).toBe(false);
});

test('a draft that is what the lab has become, or whose lab is gone, asks nothing', () => {
  const { result } = renderHook(() => useDraft('lab'));
  act(() => result.current.open(lab()));
  act(() => result.current.change(lab('x:2').draft));
  act(() => result.current.open(lab('x:2')));
  expect(result.current).toMatchObject({ strange: false, changed: false });
  act(() => result.current.change(withNode('r2')));
  act(() => result.current.open(startOf(null, [])));
  expect(result.current).toMatchObject({ strange: false, changed: true });
  expect(names(result)).toEqual(['r1', 'r2']);
});

test('what was moved on the graph and not saved is a change from the first moment', () => {
  const { result } = renderHook(() => useDraft('lab'));
  const start = lab();
  act(() =>
    result.current.open(start, { ...start.draft, positions: { 'r1-0': { x: 900, y: 1 } } })
  );
  expect(result.current).toMatchObject({ changed: true, strange: false, canUndo: false });
});
