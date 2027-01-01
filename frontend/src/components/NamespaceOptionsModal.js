import React, { useCallback, useEffect, useState } from 'react';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as SlidersIcon } from '../assets/images/icons/sliders.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { useAuth } from '../auth/AuthContext';
import { API_BASE_URL } from '../config';
import AlertModal from './AlertModal';
import './Dialog.css';
import './NamespaceOptionsModal.css';

export const LEVELS = ['viewer', 'operator', 'editor'];
const LEVEL_HELP = {
  viewer: 'sees the lab',
  operator: 'works on the pods',
  editor: 'changes the lab',
};
export const LEVELS_HINT = 'Viewer sees, operator works on the pods, editor changes the lab.';

// What the options say, here and where a namespace is made.
export const CONFIGURATION_NOTE =
  'Off, nobody applies driver actions or custom commands here. Shaping, captures and shells go on.';
export const EXTERNAL_NOTE = 'Whether new links may go to an interface of the worker.';

const urlOf = (what, namespace) =>
  `${API_BASE_URL}/namespaces/${what}/${encodeURIComponent(namespace)}`;

// The guests of a namespace, each with its level and a way out.
export const GuestRows = ({ guests, onLevel, onRemove, busy = false, readOnly = false, empty }) => {
  const names = Object.keys(guests).sort();
  return (
    <div className="nsopt-list">
      {names.length === 0 && <div className="nsopt-empty">{empty}</div>}
      {names.map((name) => (
        <div key={name} className="nsopt-row">
          <span className="nsopt-name">{name}</span>
          {readOnly ? (
            <span className="nsopt-level" title={LEVEL_HELP[guests[name]]}>
              {guests[name]}
            </span>
          ) : (
            <>
              <select
                className="dlg-input nsopt-level-select"
                aria-label={`Level of ${name}`}
                value={guests[name]}
                onChange={(e) => onLevel(name, e.target.value)}
                disabled={busy}
                title={LEVEL_HELP[guests[name]]}
              >
                {LEVELS.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
              <button
                type="button"
                className="nsopt-remove"
                onClick={() => onRemove(name)}
                disabled={busy}
                title="Remove"
                aria-label={`Remove ${name}`}
              >
                <TrashIcon className="app-icon" aria-hidden="true" />
              </button>
            </>
          )}
        </div>
      ))}
    </div>
  );
};

// An account let in at a level. onAdd answers whether it was.
export const GuestInvite = ({ onAdd, disabled = false }) => {
  const [name, setName] = useState('');
  const [level, setLevel] = useState('viewer');
  const add = async () => {
    const account = name.trim();
    if (!account || disabled) return;
    if (await onAdd(account, level)) setName('');
  };
  return (
    <div className="dlg-inline nsopt-invite">
      <input
        className="dlg-input"
        placeholder="Account to invite"
        aria-label="Account to invite"
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Enter') return;
          e.preventDefault();
          e.stopPropagation();
          add();
        }}
      />
      <select
        className="dlg-input"
        aria-label="Level"
        value={level}
        onChange={(e) => setLevel(e.target.value)}
        title={LEVEL_HELP[level]}
      >
        {LEVELS.map((l) => (
          <option key={l} value={l}>
            {l}
          </option>
        ))}
      </select>
      <button
        type="button"
        className="dlg-btn dlg-btn-primary"
        onClick={add}
        disabled={disabled || !name.trim()}
      >
        Invite
      </button>
    </div>
  );
};

// One option of the lab, on or off. Fixed, it only says how it is and who
// changes it.
export const OptionSwitch = ({ label, note, on, onTurn, fixed = '', busy = false }) => (
  <label className={`nsopt-option${fixed ? ' nsopt-option-fixed' : ''}`}>
    <span className="nsopt-option-text">
      <strong>{label}</strong>
      <span>{fixed ? `${note} ${fixed}` : note}</span>
    </span>
    <span className="nsopt-option-state" aria-hidden="true">
      {on ? 'on' : 'off'}
    </span>
    <input
      type="checkbox"
      role="switch"
      aria-label={label}
      checked={!!on}
      disabled={!!fixed || busy}
      onChange={(e) => onTurn(e.target.checked)}
    />
    <span className="nsopt-option-track" aria-hidden="true" />
  </label>
);

// The options of a namespace: who is in it and at what level, and what the
// lab lets anybody do. Its owner changes them, the external network an admin.
// Read only, it tells a guest how things are.
export default function NamespaceOptionsModal({ namespace, onClose, onChanged, readOnly = false }) {
  const auth = useAuth();
  const [access, setAccess] = useState(null);
  const [newOwner, setNewOwner] = useState('');
  const [handoverTo, setHandoverTo] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);

  const load = useCallback(async () => {
    setError('');
    try {
      const res = await fetch(urlOf('access', namespace));
      const data = await res.json().catch(() => null);
      if (!res.ok) throw new Error(data?.error || `Error ${res.status}`);
      setAccess(data);
    } catch (e) {
      setError(e.message || 'Could not read the options');
    }
  }, [namespace]);

  useEffect(() => {
    load();
  }, [load]);

  // Esc closes the dialog, unless the handover confirmation is open on top.
  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape' && !handoverTo) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [handoverTo, onClose]);

  // One change sent, and what the dialog shows merged with the answer.
  const put = async (what, body) => {
    setBusy(true);
    setError('');
    setSaved(false);
    try {
      const res = await fetch(urlOf(what, namespace), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) throw new Error(data?.error || `Error ${res.status}`);
      setAccess((was) => ({ ...was, ...body, ...data }));
      setSaved(true);
      onChanged?.();
      return true;
    } catch (e) {
      setError(e.message || 'Could not save');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const owner = access?.owner || '';
  const guests = access?.guests || {};
  const saveAccess = (nextOwner, nextGuests) =>
    put('access', { owner: nextOwner, guests: nextGuests });

  const removeGuest = (name) => {
    const next = { ...guests };
    delete next[name];
    return saveAccess(owner, next);
  };

  const askHandOver = (e) => {
    e.preventDefault();
    const name = newOwner.trim();
    if (!name || name === owner) return;
    setHandoverTo(name);
  };

  const handOver = async () => {
    const name = handoverTo;
    setHandoverTo('');
    // A namespace from before the accounts has no owner to keep as a guest.
    const next = owner ? { ...guests, [owner]: 'editor' } : { ...guests };
    delete next[name];
    if (await saveAccess(name, next)) setNewOwner('');
  };

  const registries = access?.registries || [];

  return (
    <>
      <div className="dlg-overlay" onClick={onClose}>
        <div
          className="dlg nsopt-modal"
          role="dialog"
          aria-label="Namespace options"
          onClick={(e) => e.stopPropagation()}
        >
          <div className="dlg-head">
            <SlidersIcon className="app-icon" aria-hidden="true" />
            <h2 className="dlg-title">
              Options of <code className="nsopt-ns">{namespace}</code>
            </h2>
            <button className="dlg-close" onClick={onClose} title="Close">
              <CloseIcon className="app-icon" />
            </button>
          </div>

          <div className="dlg-body">
            {auth.enabled && (
              <>
                <div className="nsopt-owner">
                  <span className="dlg-label">Owner</span>
                  <strong>{access ? owner || 'nobody, the admins' : '…'}</strong>
                </div>

                <div className="dlg-label">Guests</div>
                <GuestRows
                  guests={guests}
                  onLevel={(name, level) => saveAccess(owner, { ...guests, [name]: level })}
                  onRemove={removeGuest}
                  busy={busy}
                  readOnly={readOnly}
                  empty="Nobody else sees this namespace."
                />
                {!readOnly && (
                  <GuestInvite
                    disabled={busy || !access}
                    onAdd={(name, level) => saveAccess(owner, { ...guests, [name]: level })}
                  />
                )}
                <p className="dlg-hint">{LEVELS_HINT}</p>

                {!readOnly && (
                  <>
                    <div className="dlg-label">Hand over</div>
                    <form className="dlg-inline" onSubmit={askHandOver}>
                      <input
                        className="dlg-input"
                        placeholder="New owner"
                        aria-label="New owner"
                        value={newOwner}
                        onChange={(e) => setNewOwner(e.target.value)}
                      />
                      <button
                        type="submit"
                        className="dlg-btn dlg-btn-quiet"
                        disabled={busy || !access || !newOwner.trim() || newOwner.trim() === owner}
                      >
                        Hand over
                      </button>
                    </form>
                  </>
                )}
              </>
            )}

            <div className="dlg-label">Lab</div>
            <OptionSwitch
              label="Configuration through KubeNDT"
              note={CONFIGURATION_NOTE}
              on={access ? access.configuration !== false : true}
              onTurn={(on) => put('configuration', { configuration: on })}
              fixed={readOnly ? 'Its owner changes it.' : ''}
              busy={busy || !access}
            />
            <OptionSwitch
              label="External network"
              note={EXTERNAL_NOTE}
              on={access ? access.external !== false : true}
              onTurn={(on) => put('external', { external: on })}
              fixed={auth.isAdmin ? '' : 'An admin changes it.'}
              busy={busy || !access}
            />
            <div className="nsopt-registries">
              <strong>Private registries</strong>
              <span>
                {registries.length > 0 ? registries.join(', ') : 'None.'} An admin gives them in
                Settings.
              </span>
            </div>

            {error && <div className="nsopt-error">{error}</div>}
            {saved && !error && <div className="nsopt-saved">Saved.</div>}
          </div>

          <div className="dlg-foot">
            <button className="dlg-btn dlg-btn-quiet" onClick={onClose}>
              Close
            </button>
          </div>
        </div>
      </div>

      <AlertModal
        isOpen={!!handoverTo}
        type="confirm"
        title="Hand over"
        message={
          <>
            Hand <strong>{namespace}</strong> over to <strong>{handoverTo}</strong>?
            {owner ? ` ${owner} stays as an editor.` : ''}
          </>
        }
        confirmText="Hand over"
        onConfirm={handOver}
        onCancel={() => setHandoverTo('')}
      />
    </>
  );
}
