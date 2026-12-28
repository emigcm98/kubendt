import React, { useCallback, useEffect, useState } from 'react';
import { ReactComponent as BoxIcon } from '../assets/images/icons/box.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as EditIcon } from '../assets/images/icons/edit.svg';
import { ReactComponent as PlusIcon } from '../assets/images/icons/plus.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { ReactComponent as WarningIcon } from '../assets/images/icons/warning.svg';
import { useAuth } from '../auth/AuthContext';
import { API_BASE_URL } from '../config';
import AlertModal from './AlertModal';
import './Dialog.css';
import './RegistriesCard.css';

const ask = async (path, init) => {
  const res = await fetch(`${API_BASE_URL}${path}`, init);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `Error ${res.status}`);
  return data;
};

const send = (method, path, body) =>
  ask(path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });

// What an image is called inside its registry.
export const shortImage = (image, address) =>
  image.startsWith(`${address}/`) ? image.slice(address.length + 1) : image;

const lastOf = (image) => image.slice(image.lastIndexOf('/') + 1);
const nameOf = (image) =>
  image.slice(0, image.length - lastOf(image).replace(/^[^:@]*/, '').length);
const versionOf = (image) => image.slice(nameOf(image).length + 1);

// Which driver an image is for, or why a node of it deploys with a warning.
export const coverage = ({ image, drivers, tried }) => {
  if (drivers.length > 0) return { known: true, text: drivers.join(', ') };
  const byVersion = {};
  tried.forEach((t) => {
    // The same version under another name is another image.
    const version = versionOf(t.image) === versionOf(image) ? t.image : versionOf(t.image);
    byVersion[version] = [...(byVersion[version] || []), t.driver];
  });
  const said = Object.entries(byVersion).map(
    ([version, names]) =>
      `${names.join(', ')} ${names.length > 1 ? 'were' : 'was'} tried with ${version}`
  );
  if (said.length > 0) return { known: false, text: said.join(', ') };
  return { known: false, text: 'No driver was tried with it' };
};

export const whoUses = ({ everyone, users, namespaces }) => {
  if (everyone) return 'everyone';
  const named = [...users, ...namespaces.map((n) => `namespace ${n}`)];
  return named.length > 0 ? `the admins, ${named.join(', ')}` : 'the admins';
};

const checkText = {
  ok: 'It takes the credential.',
  refused: 'It refuses the credential.',
  unreachable: 'The backend could not reach it. The workers may.',
};

// The first versions of each image. They come best first.
const TAGS_SHOWN = 3;
export const firstTags = (images) => {
  const seen = {};
  return images.filter(({ image }) => {
    const name = nameOf(image);
    seen[name] = (seen[name] || 0) + 1;
    return seen[name] <= TAGS_SHOWN;
  });
};

const Images = ({ address, images }) => {
  const [all, setAll] = useState(false);
  const some = firstTags(images);
  return (
    <>
      <ul className="reg-images">
        {(all ? images : some).map((entry) => {
          const cover = coverage(entry);
          const missing = entry.state === 'missing';
          return (
            <li key={entry.image}>
              <code title={entry.image}>{shortImage(entry.image, address)}</code>
              {missing ? (
                <span className="reg-missing">not in the registry</span>
              ) : (
                <span className={cover.known ? 'reg-driver' : 'reg-untried'}>
                  {!cover.known && <WarningIcon className="app-icon" aria-hidden="true" />}
                  {cover.text}
                </span>
              )}
            </li>
          );
        })}
      </ul>
      {some.length < images.length && (
        <button type="button" className="reg-more" onClick={() => setAll(!all)}>
          {all ? 'Show fewer' : `Show ${images.length - some.length} more`}
        </button>
      )}
    </>
  );
};

const Choices = ({ label, names, chosen, onChange }) => (
  <>
    <span className="dlg-label">{label}</span>
    <div className="reg-choices" role="group" aria-label={label}>
      {names.length === 0 && <span className="dlg-muted">None yet.</span>}
      {names.map((name) => (
        <label key={name}>
          <input
            type="checkbox"
            checked={chosen.includes(name)}
            onChange={(e) =>
              onChange(e.target.checked ? [...chosen, name] : chosen.filter((n) => n !== name))
            }
          />
          {name}
        </label>
      ))}
    </div>
  </>
);

const RegistryDialog = ({ registry, withAccounts, onClose, onSaved }) => {
  const [form, setForm] = useState({
    name: registry?.name || '',
    address: registry?.address || '',
    username: registry?.username || '',
    password: '',
    images: (registry?.images || []).map((i) => shortImage(i, registry.address)).join('\n'),
    everyone: registry?.everyone || false,
    users: registry?.users || [],
    namespaces: registry?.namespaces || [],
  });
  const [people, setPeople] = useState({ users: [], namespaces: [] });
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const set = (field, value) => setForm((f) => ({ ...f, [field]: value }));

  // The admins' namespaces use every registry, so only the others are named.
  useEffect(() => {
    if (!withAccounts) return;
    Promise.all([ask('/users'), ask('/namespaces/')])
      .then(([accounts, spaces]) => {
        const plain = (accounts.users || []).filter((u) => u.role === 'user');
        const names = plain.map((u) => u.username);
        setPeople({
          users: names,
          namespaces: (spaces.namespaces || [])
            .filter((n) => names.includes(n.owner))
            .map((n) => n.name),
        });
      })
      .catch((e) => setError(e.message));
  }, [withAccounts]);

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [busy, onClose]);

  const save = async (e) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    const body = {
      username: form.username.trim(),
      images: form.images
        .split('\n')
        .map((i) => i.trim())
        .filter(Boolean),
      everyone: form.everyone,
      users: form.users,
      namespaces: form.namespaces,
    };
    if (form.password) body.password = form.password;
    try {
      const data = registry
        ? await send('PUT', `/registries/${encodeURIComponent(registry.name)}`, body)
        : await send('POST', '/registries', {
            ...body,
            name: form.name.trim(),
            address: form.address.trim(),
          });
      onSaved(data);
    } catch (err) {
      setError(err.message);
      setBusy(false);
    }
  };

  const merged = (all, chosen) => [...new Set([...all, ...chosen])].sort();
  const title = registry ? `Edit ${registry.name}` : 'Add a registry';
  return (
    <div className="dlg-overlay">
      <form className="dlg dlg-mid" role="dialog" aria-label={title} onSubmit={save}>
        <div className="dlg-head">
          <BoxIcon className="app-icon" aria-hidden="true" />
          <h2 className="dlg-title">{title}</h2>
          <button type="button" className="dlg-close" onClick={onClose} title="Close">
            <CloseIcon className="app-icon" />
          </button>
        </div>
        <div className="dlg-body">
          <div className="reg-fields">
            <div>
              <label className="dlg-label" htmlFor="reg-name">
                Name
              </label>
              <input
                id="reg-name"
                className="dlg-input"
                value={form.name}
                disabled={!!registry}
                placeholder="campus"
                onChange={(e) => set('name', e.target.value)}
                autoFocus={!registry}
              />
            </div>
            <div>
              <label className="dlg-label" htmlFor="reg-address">
                Address
              </label>
              <input
                id="reg-address"
                className="dlg-input"
                value={form.address}
                disabled={!!registry}
                placeholder="registry.example.org/group"
                onChange={(e) => set('address', e.target.value)}
              />
            </div>
            <div>
              <label className="dlg-label" htmlFor="reg-username">
                Username
              </label>
              <input
                id="reg-username"
                className="dlg-input"
                autoComplete="off"
                value={form.username}
                onChange={(e) => set('username', e.target.value)}
              />
            </div>
            <div>
              <label className="dlg-label" htmlFor="reg-password">
                Password or token
              </label>
              <input
                id="reg-password"
                className="dlg-input"
                type="password"
                autoComplete="new-password"
                value={form.password}
                placeholder={registry ? 'set, type to replace it' : ''}
                onChange={(e) => set('password', e.target.value)}
              />
            </div>
          </div>
          <p className="dlg-hint">A token that can only read is enough.</p>

          <label className="dlg-label" htmlFor="reg-images">
            Other images
          </label>
          <textarea
            id="reg-images"
            className="dlg-input reg-textarea"
            rows={4}
            spellCheck={false}
            value={form.images}
            placeholder={'one per line\nprobe\nprobe:2.1'}
            onChange={(e) => set('images', e.target.value)}
          />
          <p className="dlg-hint">
            The ones KubeNDT&apos;s drivers know are found on their own. Name any other here, with a
            tag to offer that one alone.
          </p>

          {withAccounts && (
            <>
              <span className="dlg-label">Who may use it</span>
              <label className="reg-everyone">
                <input
                  type="checkbox"
                  checked={form.everyone}
                  onChange={(e) => set('everyone', e.target.checked)}
                />
                Everyone
              </label>
              {!form.everyone && (
                <div className="reg-fields">
                  <div>
                    <Choices
                      label="Accounts"
                      names={merged(people.users, form.users)}
                      chosen={form.users}
                      onChange={(v) => set('users', v)}
                    />
                  </div>
                  <div>
                    <Choices
                      label="Namespaces"
                      names={merged(people.namespaces, form.namespaces)}
                      chosen={form.namespaces}
                      onChange={(v) => set('namespaces', v)}
                    />
                  </div>
                </div>
              )}
              <p className="dlg-hint">
                An account uses it in the namespaces it owns, the admins always.
              </p>
            </>
          )}
          {error && <p className="reg-error">{error}</p>}
        </div>
        <div className="dlg-foot">
          <button type="button" className="dlg-btn dlg-btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" className="dlg-btn dlg-btn-primary" disabled={busy}>
            {busy ? 'Checking…' : 'Save'}
          </button>
        </div>
      </form>
    </div>
  );
};

// The private registries images come from and who may use each. The credential
// goes in and is never read back.
const RegistriesCard = () => {
  const auth = useAuth();
  const [registries, setRegistries] = useState(null);
  // What each registry answered, and which were asked from here.
  const [answers, setAnswers] = useState({});
  const [checked, setChecked] = useState({});
  const [error, setError] = useState('');
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [busy, setBusy] = useState('');

  const read = useCallback(async (name, fresh) => {
    const answer = await ask(
      `/registries/${encodeURIComponent(name)}/images${fresh ? '?fresh=true' : ''}`
    );
    setAnswers((a) => ({ ...a, [name]: answer }));
  }, []);

  const load = useCallback(
    () =>
      ask('/registries')
        .then((d) => {
          setRegistries(d.registries || []);
          (d.registries || []).forEach((r) => read(r.name).catch((e) => setError(e.message)));
        })
        .catch((e) => setError(e.message)),
    [read]
  );
  useEffect(() => {
    load();
  }, [load]);

  const check = async (name) => {
    setBusy(name);
    setError('');
    try {
      await read(name, true);
      setChecked((c) => ({ ...c, [name]: true }));
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy('');
    }
  };

  const remove = async () => {
    const { name } = deleting;
    setDeleting(null);
    setError('');
    try {
      await ask(`/registries/${encodeURIComponent(name)}`, { method: 'DELETE' });
    } catch (e) {
      setError(e.message);
    }
    load();
  };

  return (
    <section className="set-card set-card-wide reg-card">
      <div className="reg-head">
        <h3>Private registries</h3>
        <button type="button" className="set-btn-quiet reg-btn" onClick={() => setEditing({})}>
          <PlusIcon className="app-icon" aria-hidden="true" />
          Add
        </button>
      </div>
      <p className="set-note">Images that need a credential, and who may use them.</p>
      {error && <p className="set-error">{error}</p>}
      {registries?.length === 0 && <p className="reg-empty">None yet.</p>}
      {(registries || []).map((r) => {
        const answer = answers[r.name];
        return (
          <div className="reg-row" key={r.name}>
            <div className="reg-row-head">
              <b>{r.name}</b>
              <code>{r.address}</code>
              <span className="reg-actions">
                <button
                  type="button"
                  className="set-btn-quiet reg-btn"
                  disabled={busy === r.name}
                  onClick={() => check(r.name)}
                >
                  {busy === r.name ? 'Checking…' : 'Check'}
                </button>
                <button
                  type="button"
                  className="set-btn-quiet reg-btn reg-btn-icon"
                  title={`Edit ${r.name}`}
                  onClick={() => setEditing(r)}
                >
                  <EditIcon className="app-icon" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="set-btn-quiet reg-btn reg-btn-icon"
                  title={`Delete ${r.name}`}
                  onClick={() => setDeleting(r)}
                >
                  <TrashIcon className="app-icon" aria-hidden="true" />
                </button>
              </span>
            </div>
            <p className="reg-facts">
              {auth.enabled && <span>Available to {whoUses(r)}</span>}
              {r.used_by.length > 0 && <span>Running in {r.used_by.join(', ')}</span>}
            </p>
            {answer && (checked[r.name] || answer.state !== 'ok') && (
              <p className={`reg-check reg-check-${answer.state}`}>{checkText[answer.state]}</p>
            )}
            {!answer && <p className="reg-empty">Reading its images…</p>}
            {answer?.state === 'ok' && answer.images.length === 0 && (
              <p className="reg-empty">
                It has none of the images the drivers know. Edit it to name others.
              </p>
            )}
            {answer && <Images address={r.address} images={answer.images} />}
          </div>
        );
      })}
      {editing && (
        <RegistryDialog
          registry={editing.name ? editing : null}
          withAccounts={auth.enabled}
          onClose={() => setEditing(null)}
          onSaved={({ registry, check: answer }) => {
            setEditing(null);
            if (answer) {
              setAnswers((a) => ({ ...a, [registry.name]: answer }));
              setChecked((c) => ({ ...c, [registry.name]: true }));
            }
            load();
          }}
        />
      )}
      <AlertModal
        isOpen={!!deleting}
        type="warning"
        danger
        title="Delete registry"
        message={
          <>
            Delete <strong>{deleting?.name}</strong>? No new node will be able to use its images.
            {deleting?.used_by.length > 0 &&
              ` What runs in ${deleting.used_by.join(', ')} stays until it is cleared.`}
          </>
        }
        confirmText="Delete registry"
        onConfirm={remove}
        onCancel={() => setDeleting(null)}
      />
    </section>
  );
};

export default RegistriesCard;
