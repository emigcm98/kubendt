import { useCallback, useEffect, useRef, useState } from 'react';
import { emptyDraft, isEmpty } from './draft';

const STEPS = 100;
const keyOf = (namespace) => `kubendt.draft.${namespace}`;

// The draft this browser keeps of a namespace, null for none. Storage may be
// off or hold something else, and the editor then starts empty.
export const storedDraft = (namespace) => {
  try {
    const draft = JSON.parse(localStorage.getItem(keyOf(namespace)));
    const whole =
      ['nodes', 'links', 'externals', 'annotations'].every((f) => Array.isArray(draft?.[f])) &&
      typeof draft.positions === 'object';
    return whole && !isEmpty(draft) ? draft : null;
  } catch {
    return null;
  }
};

export const dropDraft = (namespace) => {
  try {
    localStorage.removeItem(keyOf(namespace));
  } catch {
    /* nothing kept, nothing to drop */
  }
};

const store = (namespace, draft) => {
  if (isEmpty(draft)) {
    dropDraft(namespace);
    return;
  }
  try {
    localStorage.setItem(keyOf(namespace), JSON.stringify(draft));
  } catch {
    /* it lives as long as the editor does */
  }
};

// The draft with its undo. A change is a draft or what makes one of the
// current; one that changes nothing is no step.
export const useDraft = (namespace) => {
  const [history, setHistory] = useState(() => ({
    past: [],
    now: storedDraft(namespace) || emptyDraft(),
    future: [],
  }));
  // Read here and not from the state, so two changes of one gesture add up.
  const ref = useRef(history);
  const put = useCallback((next) => {
    ref.current = next;
    setHistory(next);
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

  useEffect(() => store(namespace, history.now), [namespace, history.now]);

  return {
    draft: history.now,
    // What the draft is right now, for a gesture that needs the answer.
    current: useCallback(() => ref.current.now, []),
    change,
    undo,
    redo,
    canUndo: history.past.length > 0,
    canRedo: history.future.length > 0,
  };
};
