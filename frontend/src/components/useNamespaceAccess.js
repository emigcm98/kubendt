import { useCallback, useEffect, useRef, useState } from 'react';
import { API_BASE_URL } from '../config';

// Who owns a namespace, who is in it and whether its nodes may link to the
// external network. access is null until it is read, false when it cannot be.
export const useNamespaceAccess = (namespace) => {
  const [access, setAccess] = useState(null);
  const shown = useRef(namespace);
  shown.current = namespace;

  const readAccess = useCallback(async () => {
    let read = false;
    try {
      const res = await fetch(`${API_BASE_URL}/namespaces/access/${encodeURIComponent(namespace)}`);
      const data = await res.json().catch(() => null);
      if (res.ok && data) read = data;
    } catch {
      // not answered
    }
    if (shown.current === namespace) setAccess(read);
  }, [namespace]);

  useEffect(() => {
    setAccess(null);
    readAccess();
  }, [readAccess]);

  // Answers what went wrong, or nothing.
  const turnExternal = useCallback(
    async (external) => {
      try {
        const res = await fetch(
          `${API_BASE_URL}/namespaces/external/${encodeURIComponent(namespace)}`,
          {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ external }),
          }
        );
        const data = await res.json().catch(() => null);
        if (!res.ok) return data?.error || `Error ${res.status}`;
        if (shown.current === namespace) setAccess((was) => ({ ...was, external }));
        return '';
      } catch (e) {
        return e.message || 'The backend does not answer.';
      }
    },
    [namespace]
  );

  return { access, readAccess, turnExternal };
};
