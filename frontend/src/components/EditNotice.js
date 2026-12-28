import React, { useState } from 'react';
import AlertModal from './AlertModal';
import { useAuth } from '../auth/AuthContext';
import { API_BASE_URL } from '../config';
import { ReactComponent as EditIcon } from '../assets/images/icons/edit.svg';
import './EditNotice.css';

// The time alone for an edit of today, with the day for an older one.
const since = (iso) => {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const time = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  return at.toDateString() === new Date().toDateString()
    ? ` since ${time}`
    : ` since ${at.toLocaleDateString()} ${time}`;
};

// Under the bar of a namespace someone is editing elsewhere.
function EditNotice({ namespace, edit, onEnded }) {
  const { identity } = useAuth();
  const [asking, setAsking] = useState(false);
  const [ending, setEnding] = useState(false);
  const [error, setError] = useState('');

  if (!edit) return null;
  const mine = !!edit.by && edit.by === identity;

  const end = async () => {
    setEnding(true);
    setError('');
    try {
      const res = await fetch(`${API_BASE_URL}/namespaces/edit/${namespace}`, { method: 'DELETE' });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        setError(data?.error || `HTTP ${res.status}`);
      }
      await onEnded();
    } catch (err) {
      setError(err.message);
    } finally {
      setEnding(false);
      setAsking(false);
    }
  };

  return (
    <div className="edit-notice" role="status">
      <EditIcon className="app-icon" aria-hidden="true" />
      <span>
        {mine ? (
          <>You are editing this lab in another window</>
        ) : (
          <>
            <strong>{edit.by || 'Someone'}</strong> is editing this lab
          </>
        )}
        {since(edit.started_at)}. It cannot be changed from here meanwhile.
        {error && <span className="edit-notice-error"> {error}</span>}
      </span>
      {edit.may_end && (
        <button type="button" onClick={() => setAsking(true)}>
          End the edit
        </button>
      )}
      <AlertModal
        isOpen={asking}
        type="warning"
        danger
        title="End the edit"
        message={
          mine
            ? 'What the other window has not applied yet is lost.'
            : `What ${edit.by || 'the other window'} has not applied yet is lost.`
        }
        confirmText="End the edit"
        onConfirm={end}
        onCancel={() => setAsking(false)}
        loading={ending}
      />
    </div>
  );
}

export default EditNotice;
