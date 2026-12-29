import { act, renderHook } from '@testing-library/react';
import { emptyDraft } from './draft';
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
