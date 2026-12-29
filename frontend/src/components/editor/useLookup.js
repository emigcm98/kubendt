import { useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

const WAIT_MS = 400;

// What the backend finds of an image as it is written, or of the address of its
// page, a moment after the last letter. null while it is not known yet, with an
// error when it is no image.
export const useLookup = (namespace, text) => {
  const [answer, setAnswer] = useState({ of: '', found: null });
  useEffect(() => {
    if (!text) return undefined;
    const stop = new AbortController();
    const timer = setTimeout(async () => {
      let found;
      try {
        const res = await fetch(
          `${API_BASE_URL}/network/image/${namespace}?image=${encodeURIComponent(text)}`,
          { signal: stop.signal }
        );
        const data = await res.json().catch(() => null);
        if (res.ok) found = data;
        else if (res.status === 400) found = { error: 'That is not the name of an image.' };
        else found = { state: 'unknown', detail: data?.error || `HTTP ${res.status}` };
      } catch (err) {
        found = { state: 'unknown', detail: err.message };
      }
      if (!stop.signal.aborted) setAnswer({ of: text, found });
    }, WAIT_MS);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  }, [namespace, text]);
  return answer.of === text ? answer.found : null;
};
