import { useCallback, useEffect, useRef, useState } from 'react';
import { API_BASE_URL } from '../../config';

export const EDIT_HEADER = 'X-Kubendt-Edit';
// The backend lets go of an edit three minutes after it last heard of it.
const KEEP_MS = 60000;

const call = async (namespace, method, id) => {
  const res = await fetch(`${API_BASE_URL}/namespaces/edit/${namespace}`, {
    method,
    headers: id ? { [EDIT_HEADER]: id } : {},
    // The one that ends it may go out with the page.
    keepalive: method === 'DELETE',
  });
  return { status: res.status, ok: res.ok, data: await res.json().catch(() => null) };
};

// One call after another, so an edit opened right after leaving another finds
// it ended.
let last = Promise.resolve();
const inTurn = (fn) => {
  last = last.then(fn, fn).catch(() => {});
  return last;
};

// Keeps the namespace for whoever edits it here while the editor is open.
// phase is opening, open, refused with its error, or lost.
export const useEdit = (namespace) => {
  const [state, setState] = useState({ phase: 'opening' });
  const [attempt, setAttempt] = useState(0);
  const idRef = useRef(null);

  // In turn, so one still being opened is ended too.
  const finish = useCallback(
    () =>
      inTurn(async () => {
        const id = idRef.current;
        idRef.current = null;
        if (id) await call(namespace, 'DELETE', id);
      }),
    [namespace]
  );

  useEffect(() => {
    let over = false;
    let timer = null;
    const lost = () => {
      idRef.current = null;
      clearInterval(timer);
      if (!over) setState({ phase: 'lost' });
    };
    const keep = async () => {
      if (!idRef.current) return;
      try {
        const { status, data } = await call(namespace, 'PUT', idRef.current);
        if (status === 409 && data?.code === 'EDIT_LOST') lost();
      } catch {
        // Not reached now, the next one may.
      }
    };
    setState({ phase: 'opening' });
    inTurn(async () => {
      if (over) return;
      let answer;
      try {
        answer = await call(namespace, 'POST');
      } catch (err) {
        if (!over) setState({ phase: 'refused', error: err.message });
        return;
      }
      const { ok, status, data } = answer;
      if (!ok) {
        if (!over) setState({ phase: 'refused', error: data?.error || `HTTP ${status}` });
        return;
      }
      if (over) {
        await call(namespace, 'DELETE', data.id);
        return;
      }
      idRef.current = data.id;
      timer = setInterval(keep, KEEP_MS);
      setState({ phase: 'open' });
    });
    const leave = () => {
      if (idRef.current) call(namespace, 'DELETE', idRef.current).catch(() => {});
    };
    window.addEventListener('pagehide', leave);
    return () => {
      over = true;
      clearInterval(timer);
      window.removeEventListener('pagehide', leave);
      finish();
    };
  }, [namespace, attempt, finish]);

  return {
    ...state,
    finish,
    retry: useCallback(() => setAttempt((n) => n + 1), []),
    // For a request that was told the edit is over.
    lose: useCallback(() => {
      idRef.current = null;
      setState({ phase: 'lost' });
    }, []),
    // What the requests of this edit carry.
    headers: useCallback(() => (idRef.current ? { [EDIT_HEADER]: idRef.current } : {}), []),
  };
};
