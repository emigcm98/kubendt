import { useCallback, useEffect, useRef, useState } from 'react';
import { API_BASE_URL } from '../config';

// What a lab says where it would be configured, once its owner turned that off.
export const CONFIGURATION_OFF = 'Configuring through KubeNDT is off in this namespace';

// Who owns a namespace, who is in it and the options of its lab. access is
// null until it is read, false when it cannot be.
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

  return { access, readAccess };
};
