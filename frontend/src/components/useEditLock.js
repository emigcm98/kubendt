import { useCallback, useEffect, useState } from 'react';
import { API_BASE_URL } from '../config';

const POLL_MS = 15000;

// Who else is editing the lab, or null. Read on a slow poll: the API refuses
// what does not wait, this only says it beforehand.
export const useEditLock = (namespace) => {
  const [edit, setEdit] = useState(null);

  const read = useCallback(async () => {
    try {
      const res = await fetch(`${API_BASE_URL}/namespaces/operation/${namespace}`);
      return res.ok ? (await res.json())?.edit_lock || null : undefined;
    } catch {
      return undefined;
    }
  }, [namespace]);

  const refresh = useCallback(async () => {
    const now = await read();
    if (now !== undefined) setEdit(now);
  }, [read]);

  useEffect(() => {
    let stopped = false;
    const poll = async () => {
      const now = await read();
      // Not answered: what was last known stays.
      if (!stopped && now !== undefined) setEdit(now);
    };
    setEdit(null);
    poll();
    const timer = setInterval(poll, POLL_MS);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [read]);

  return [edit, refresh];
};
