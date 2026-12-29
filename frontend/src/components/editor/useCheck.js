import { useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

const WAIT_MS = 500;

// What the backend says of the topology drawn, asked a moment after it stops
// changing. phase is empty, checking, ok or wrong. Where things are drawn is no
// part of it. outside, whether it may use the external network, asks it again.
export const useCheck = (namespace, topology, outside) => {
  const [check, setCheck] = useState({ phase: 'empty', warnings: [] });
  const { layout, ...drawn } = topology;
  const body = drawn.nodes.length ? JSON.stringify(drawn) : '';

  useEffect(() => {
    if (!body) {
      setCheck({ phase: 'empty', warnings: [] });
      return undefined;
    }
    setCheck((was) => ({ ...was, phase: 'checking' }));
    const stop = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/network/diff-network/${namespace}`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body,
          signal: stop.signal,
        });
        const data = await res.json().catch(() => null);
        if (stop.signal.aborted) return;
        if (!res.ok) {
          setCheck({ phase: 'wrong', error: data?.error || `HTTP ${res.status}`, warnings: [] });
        } else if (!data?.deploy) {
          // Someone deployed here meanwhile, before this edit or past it.
          setCheck({
            phase: 'wrong',
            error: 'This namespace has a topology now. Leave the editor to see it.',
            warnings: [],
          });
        } else {
          setCheck({ phase: 'ok', warnings: data.warnings || [] });
        }
      } catch (err) {
        if (!stop.signal.aborted) setCheck({ phase: 'wrong', error: err.message, warnings: [] });
      }
    }, WAIT_MS);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  }, [namespace, body, outside]);

  return check;
};
