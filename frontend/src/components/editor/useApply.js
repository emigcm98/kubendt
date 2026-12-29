import { useState } from 'react';
import { API_BASE_URL } from '../../config';
import { podLogTailsText } from '../podLogTails';

// Sends the modify of an edit, under that edit so that nobody else gets in
// between. failure is why the last one did not go through, with needsMeshnet
// when it goes if it is forced.
export const useApply = (namespace, edit) => {
  const [state, setState] = useState({ applying: false, failure: null });

  // Answers what the backend did, null when it did not go through whole and
  // false when the edit was over.
  const apply = async (modify, force = false) => {
    setState({ applying: true, failure: null });
    let failed;
    try {
      const res = await fetch(
        `${API_BASE_URL}/network/modify-network/${namespace}${force ? '?force=true' : ''}`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', ...edit.headers() },
          body: JSON.stringify(modify),
        }
      );
      const data = await res.json().catch(() => null);
      if (res.ok) return data || {};
      if (data?.code === 'EDIT_LOST') {
        setState({ applying: false, failure: null });
        edit.lose();
        return false;
      }
      failed = {
        title: 'The changes did not go through',
        needsMeshnet: res.status === 412 && data?.reason === 'meshnet_missing',
        modify,
        error: data?.error || `HTTP ${res.status}`,
        logs: podLogTailsText(data?.pod_logs),
      };
    } catch (err) {
      failed = {
        title: 'No answer came back',
        error: err.message,
        logs: 'The changes may still be going in. What is left to apply is checked again until then.',
      };
    }
    setState({ applying: false, failure: failed });
    return null;
  };

  return { ...state, apply, forget: () => setState({ applying: false, failure: null }) };
};
