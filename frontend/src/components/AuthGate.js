import React, { useCallback, useEffect, useState } from 'react';
import { API_BASE_URL } from '../config';
import { AuthContext } from '../auth/AuthContext';
import Login, { SetPassword } from '../pages/Login';
import Unavailable from '../pages/Unavailable';
import { ReactComponent as WarningIcon } from '../assets/images/icons/warning.svg';
import './AuthGate.css';

const isAdminRole = (role) => role === 'admin' || role === 'owner';

const HEALTH_EVERY = 15000;
const HEALTH_EVERY_WHEN_BAD = 5000;
const ANSWER_WITHIN = 8000;

// A read that gives up: a backend whose host drops the connection never
// refuses it, and the gate would wait on it for ever.
const ask = async (path) => {
  const control = new AbortController();
  const timer = setTimeout(() => control.abort(), ANSWER_WITHIN);
  try {
    const res = await fetch(`${API_BASE_URL}${path}`, { signal: control.signal });
    return await res.json();
  } finally {
    clearTimeout(timer);
  }
};

// AuthGate resolves the current auth state before rendering the app. When auth
// is enabled and there is no valid session it shows the login screen; an
// account with a password to change sees that screen first; when auth is
// disabled it lets everything through. A backend that does not answer, or one
// still waiting for its cluster, gets a page of its own in place of a login
// that could not work.
export default function AuthGate({ children }) {
  const [state, setState] = useState({
    status: 'loading', // 'loading' | 'authed' | 'anon' | 'change' | 'down' | 'waiting'
    enabled: true,
    identity: '',
    role: '',
    roles: [],
    canCreateNamespaces: false,
    mustChangePassword: false,
    source: '',
    sso: null,
  });

  const refresh = useCallback(async () => {
    let data;
    try {
      data = await ask('/auth/me');
    } catch {
      // No answer, or the proxy's own error page. Someone already in keeps
      // their page, the notice below says what happens.
      setState((s) =>
        s.status === 'authed' || s.status === 'change' ? s : { ...s, status: 'down' }
      );
      return;
    }
    const enabled = data.enabled !== false;
    const role = data.role || (Array.isArray(data.roles) && data.roles[0]) || '';
    // A backend that came back before its cluster cannot check a session.
    // The page of someone who was in stays, their cookie is good again once
    // the accounts are read.
    if (!data.authenticated && data.cluster_waiting) {
      setState((s) => (s.status === 'authed' ? s : { ...s, status: 'waiting' }));
      return;
    }
    setState({
      status: !data.authenticated ? 'anon' : data.must_change_password ? 'change' : 'authed',
      enabled,
      identity: data.identity || data.username || '',
      role,
      roles: Array.isArray(data.roles) ? data.roles : role ? [role] : [],
      canCreateNamespaces: !enabled || data.can_create_namespaces === true || isAdminRole(role),
      mustChangePassword: data.must_change_password === true,
      source: data.source || '',
      // The provider: the one the login page offers, or the one the account
      // signed in with.
      sso: data.sso || null,
    });
  }, []);

  const logout = useCallback(async () => {
    try {
      await fetch(`${API_BASE_URL}/auth/logout`, { method: 'POST' });
    } catch {
      // ignore network errors; we drop to login regardless
    }
    setState((s) => ({ ...s, status: 'anon', identity: '', role: '', roles: [], source: '' }));
    // What the login page may offer is told only to who is not in.
    refresh();
  }, [refresh]);

  useEffect(() => {
    refresh();
    // A 401 is asked about, not taken at its word: the answer says whether
    // the session is gone or the backend cannot tell yet.
    const onUnauthorized = () => refresh();
    const onChangeRequired = () =>
      setState((s) => ({ ...s, status: 'change', mustChangePassword: true }));
    window.addEventListener('kubendt:unauthorized', onUnauthorized);
    window.addEventListener('kubendt:password-change-required', onChangeRequired);
    return () => {
      window.removeEventListener('kubendt:unauthorized', onUnauthorized);
      window.removeEventListener('kubendt:password-change-required', onChangeRequired);
    };
  }, [refresh]);

  // While someone is in, the backend and its cluster are asked now and then
  // whether they still answer, more often once one of them does not.
  const [health, setHealth] = useState('ok'); // 'ok' | 'down' | 'unreachable'
  const watching = state.status === 'authed';
  useEffect(() => {
    if (!watching) return undefined;
    let alive = true;
    let timer;
    const read = async () => {
      let next = 'ok';
      try {
        const data = await ask('/readyz');
        if (data?.checks?.kubernetes === 'unreachable') next = 'unreachable';
      } catch {
        next = 'down';
      }
      if (!alive) return;
      setHealth(next);
      timer = setTimeout(read, next === 'ok' ? HEALTH_EVERY : HEALTH_EVERY_WHEN_BAD);
    };
    read();
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [watching]);

  if (state.status === 'loading') {
    return (
      <div className="authgate-loading">
        <div className="authgate-spinner" />
        <span>Loading…</span>
      </div>
    );
  }

  if (state.status === 'down' || state.status === 'waiting') {
    return <Unavailable what={state.status} onRetry={refresh} />;
  }

  if (state.status === 'anon') {
    return <Login onSuccess={refresh} sso={state.sso} />;
  }

  if (state.status === 'change') {
    return <SetPassword username={state.identity} onDone={refresh} onLogout={logout} />;
  }

  return (
    <AuthContext.Provider
      value={{
        enabled: state.enabled,
        authenticated: true,
        identity: state.identity,
        username: state.identity,
        role: state.role,
        roles: state.roles,
        isAdmin: !state.enabled || isAdminRole(state.role),
        canCreateNamespaces: state.canCreateNamespaces,
        mustChangePassword: state.mustChangePassword,
        hasPassword: state.source !== 'oidc',
        provider: state.sso?.name || '',
        refresh,
        logout,
      }}
    >
      {children}
      {health !== 'ok' && (
        <div className="authgate-notice" role="status">
          <WarningIcon className="app-icon" aria-hidden="true" />
          {health === 'down'
            ? 'KubeNDT is not answering. What is on screen may be out of date.'
            : 'The cluster is not answering. What is on screen may be out of date, and changes will fail until it does.'}
        </div>
      )}
    </AuthContext.Provider>
  );
}
