import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { emptyDraft, isEmpty, sameDraft, withRowsOf } from './draft';

const STEPS = 100;
const keyOf = (namespace) => `kubendt.draft.${namespace}`;

// What this browser keeps of a namespace, the draft and the base of the lab it
// was drawn on, null for none. Storage may be off or hold something else.
const stored = (namespace) => {
  try {
    const { base = '', ...kept } = JSON.parse(localStorage.getItem(keyOf(namespace)));
    const whole =
      ['nodes', 'links', 'externals', 'annotations'].every((f) => Array.isArray(kept[f])) &&
      typeof kept.positions === 'object';
    // One kept before the editor took configuration away has no marks.
    const removed = (Array.isArray(kept.removed) ? kept.removed : []).filter(
      (r) => typeof r?.pod === 'string' && Number.isSafeInteger(r.id)
    );
    const draft = { ...kept, removed };
    return whole && !isEmpty(draft) ? { draft, base } : null;
  } catch {
    return null;
  }
};

export const storedDraft = (namespace) => stored(namespace)?.draft || null;

export const dropDraft = (namespace) => {
  try {
    localStorage.removeItem(keyOf(namespace));
  } catch {
    /* nothing kept, nothing to drop */
  }
};

// Only a draft that says something is kept.
const store = (namespace, { start, base, now }) => {
  if (isEmpty(now) || (start && sameDraft(now, start.draft))) {
    dropDraft(namespace);
    return;
  }
  try {
    localStorage.setItem(keyOf(namespace), JSON.stringify({ ...now, base }));
  } catch {
    /* it lives as long as the editor does */
  }
};

// The draft with its undo. A change is a draft or what makes one of the
// current; one that changes nothing is no step. start is what the namespace has
// as startOf reads it, null until open is told, and base the lab the draft was
// drawn on.
export const useDraft = (namespace) => {
  const [history, setHistory] = useState(() => {
    const kept = stored(namespace);
    return {
      start: null,
      base: kept?.base || '',
      past: [],
      now: kept?.draft || emptyDraft(),
      future: [],
    };
  });
  // Read here and not from the state, so two changes of one gesture add up.
  const ref = useRef(history);
  const put = useCallback((next) => {
    ref.current = { ...ref.current, ...next };
    setHistory(ref.current);
  }, []);

  const change = useCallback(
    (next) => {
      const { past, now } = ref.current;
      const draft = typeof next === 'function' ? next(now) : next;
      if (draft === now) return;
      put({ past: [...past.slice(1 - STEPS), now], now: draft, future: [] });
    },
    [put]
  );
  const undo = useCallback(() => {
    const { past, now, future } = ref.current;
    if (past.length) put({ past: past.slice(0, -1), now: past.at(-1), future: [now, ...future] });
  }, [put]);
  const redo = useCallback(() => {
    const { past, now, future } = ref.current;
    if (future.length) put({ past: [...past, now], now: future[0], future: future.slice(1) });
  }, [put]);

  // Takes what the namespace has now. With nothing drawn the draft is that, or
  // first, which is that with what was not saved of the graph. The rows that
  // are not applied any more are no marks of what is drawn, whichever step.
  const open = useCallback(
    (start, first = start.draft) => {
      const { start: had, now, past, future } = ref.current;
      const drawn = had ? !sameDraft(now, had.draft) : !isEmpty(now);
      if (!drawn) {
        put({ start, base: start.base, past: [], now: first, future: [] });
        return;
      }
      // Where configuring is off nothing is taken away, so no mark is left.
      const left = (draft) => withRowsOf(draft, start.fixed ? [] : start.rows);
      const steps = { past: past.map(left), now: left(now), future: future.map(left) };
      if (!start.runs || sameDraft(steps.now, start.draft))
        put({ start, base: start.base, ...steps });
      else put({ start, ...steps });
    },
    [put]
  );
  // The draft goes on as one of the lab as it is now.
  const adopt = useCallback(() => put({ base: ref.current.start.base }), [put]);

  useEffect(() => store(namespace, history), [namespace, history]);

  const { start, base, now, past, future } = history;
  return {
    draft: now,
    // What the draft is right now, for a gesture that needs the answer.
    current: useCallback(() => ref.current.now, []),
    change,
    undo,
    redo,
    canUndo: past.length > 0,
    canRedo: future.length > 0,
    start,
    open,
    adopt,
    changed: useMemo(() => (start ? !sameDraft(now, start.draft) : !isEmpty(now)), [start, now]),
    // Whether the lab is another than the one it was drawn on.
    strange: !!start?.runs && base !== start.base,
  };
};
