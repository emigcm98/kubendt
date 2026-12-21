import React, { useEffect, useState } from 'react';
import { API_BASE_URL } from '../config';
import kubendtLogo from '../assets/images/kubendt-logo.svg';
import { ReactComponent as LockIcon } from '../assets/images/icons/lock.svg';
import { ReactComponent as GlobeIcon } from '../assets/images/icons/globe.svg';
import { ReactComponent as KeyIcon } from '../assets/images/icons/key.svg';
import GithubMark from '../components/GithubMark';
import './Login.css';

export const Shell = ({ title, lead, children }) => (
  <div className="login-wrapper">
    <div className="login-card">
      <div className="login-brand">
        <img src={kubendtLogo} alt="KubeNDT" className="login-logo" />
        <span className="login-brand-sub">
          A Kubernetes-native platform for Network Digital Twins
        </span>
      </div>
      <h1 className="login-title">{title}</h1>
      {lead && <p className="login-lead">{lead}</p>}
      {children}
    </div>
    <div className="login-links">
      <a
        className="login-site"
        href="https://kubendt.org"
        target="_blank"
        rel="noopener noreferrer"
      >
        <GlobeIcon className="app-icon" aria-hidden="true" />
        kubendt.org
      </a>
      <a
        className="login-site"
        href="https://github.com/emigcm98/kubendt"
        target="_blank"
        rel="noopener noreferrer"
      >
        <GithubMark />
        GitHub
      </a>
    </div>
  </div>
);

const Field = ({ id, label, children }) => (
  <div className="login-field">
    <label className="login-label" htmlFor={id}>
      {label}
    </label>
    {children}
  </div>
);

// Why a sign-in with the provider came back without a session, by the word
// the backend sends in the address.
const SSO_REFUSED = {
  off: 'Sign-in with a provider is not set up.',
  not_member: 'Your account is not in the group that may use KubeNDT.',
  bad_name:
    'Your username at the provider is not one KubeNDT can use: lowercase letters, digits and dashes. Ask an admin.',
  local_account:
    'An account with your username signs in with a password here. An admin can move it to the provider.',
  other_identity:
    'The account with your username belongs to another identity of the provider. Ask an admin.',
  disabled: 'Your account is disabled.',
  state: 'The sign-in took too long, or was not started here. Try again.',
  provider: 'The provider did not sign you in.',
  cluster: 'KubeNDT is waiting for its cluster. Try again in a moment.',
};
const SSO_FAILED = "The sign-in did not go through. The backend's log says why.";

// The word is read once and taken off the address, so a reload is clean.
const ssoRefusal = () => {
  const query = new URLSearchParams(window.location.search);
  const code = query.get('sso');
  if (!code) return '';
  query.delete('sso');
  const rest = query.toString();
  window.history.replaceState(
    null,
    '',
    `${window.location.pathname}${rest ? `?${rest}` : ''}${window.location.hash}`
  );
  return SSO_REFUSED[code] || SSO_FAILED;
};

// The sign-in screen: an account and its password. The account is admin
// when left empty, as it was before there were accounts. On success it calls
// onSuccess so AuthGate re-checks and renders the app, or asks for a new
// password first. With a provider set up, a second button goes there.
export default function Login({ onSuccess, sso }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  // The page stays as it is while the browser goes to the provider and
  // back, so the button says it is on its way: a second click would drop
  // the sign-in under way.
  const [leaving, setLeaving] = useState(false);

  useEffect(() => {
    const refused = ssoRefusal();
    if (refused) setError(refused);
    // Back with the browser's own button, the page is shown as it was left.
    const shown = (e) => e.persisted && setLeaving(false);
    window.addEventListener('pageshow', shown);
    return () => window.removeEventListener('pageshow', shown);
  }, []);

  const toProvider = () => {
    setLeaving(true);
    const back = encodeURIComponent(window.location.origin);
    window.location.assign(`${API_BASE_URL}/auth/sso/start?return=${back}`);
  };

  const submit = async (e) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const res = await fetch(`${API_BASE_URL}/auth/login`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: username.trim(), password }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        if (res.status === 429) throw new Error('Too many attempts. Try again later.');
        // Nobody can sign in yet: the gate has a page for that.
        if (data.code === 'CLUSTER_UNREACHABLE') onSuccess();
        throw new Error(data.error || 'Login failed');
      }
      onSuccess?.();
    } catch (err) {
      setError(err.message || 'Login failed');
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell title="Sign in">
      <form className="login-form" onSubmit={submit}>
        <Field id="login-username" label="Account">
          <input
            id="login-username"
            type="text"
            className="login-input"
            placeholder="user"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            autoFocus
          />
        </Field>
        <Field id="login-password" label="Password">
          <input
            id="login-password"
            type="password"
            className="login-input"
            placeholder="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        {error && (
          <div className="login-error" role="alert">
            {error}
          </div>
        )}
        <button type="submit" className="login-btn" disabled={busy || !password}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
        {sso && (
          <>
            <div className="login-or">or</div>
            <button type="button" className="login-btn-alt" onClick={toProvider} disabled={leaving}>
              <KeyIcon className="app-icon" aria-hidden="true" />
              {leaving ? `Going to ${sso.name}…` : `Sign in with ${sso.name}`}
            </button>
          </>
        )}
      </form>
    </Shell>
  );
}

// An account with a password to change sets it here before anything else:
// the one it signed in with, the new one twice.
export function SetPassword({ username, onDone, onLogout }) {
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [again, setAgain] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const mismatch = again !== '' && next !== again;

  const submit = async (e) => {
    e.preventDefault();
    if (mismatch) return;
    setBusy(true);
    setError('');
    try {
      const res = await fetch(`${API_BASE_URL}/auth/password`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ current_password: current, new_password: next }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error || 'Could not change the password');
      }
      onDone?.();
    } catch (err) {
      setError(err.message || 'Could not change the password');
    } finally {
      setBusy(false);
    }
  };

  return (
    <Shell
      title="Set a new password"
      lead={
        <>
          <LockIcon className="app-icon login-lead-icon" aria-hidden="true" />
          <strong>{username}</strong> has to set a new password.
        </>
      }
    >
      <form className="login-form" onSubmit={submit}>
        <Field id="pw-current" label="Current password">
          <input
            id="pw-current"
            type="password"
            className="login-input"
            autoComplete="current-password"
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
            autoFocus
          />
        </Field>
        <Field id="pw-new" label="New password">
          <input
            id="pw-new"
            type="password"
            className="login-input"
            autoComplete="new-password"
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
        </Field>
        <Field id="pw-again" label="New password, again">
          <input
            id="pw-again"
            type="password"
            className={`login-input${mismatch ? ' login-input-bad' : ''}`}
            autoComplete="new-password"
            value={again}
            onChange={(e) => setAgain(e.target.value)}
          />
        </Field>
        {mismatch && <div className="login-note">The two do not match.</div>}
        {error && (
          <div className="login-error" role="alert">
            {error}
          </div>
        )}
        <button
          type="submit"
          className="login-btn"
          disabled={busy || !current || !next || next !== again}
        >
          {busy ? 'Saving…' : 'Save and continue'}
        </button>
        <button type="button" className="login-link" onClick={onLogout}>
          Sign in as someone else
        </button>
      </form>
    </Shell>
  );
}
