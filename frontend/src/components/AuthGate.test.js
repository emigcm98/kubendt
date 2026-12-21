import { render, screen, waitFor, act } from '@testing-library/react';
import AuthGate from './AuthGate';
import { useAuth } from '../auth/AuthContext';

// Answers per path, each a function so a test can change them as it goes.
const answering = (routes) =>
  jest.spyOn(global, 'fetch').mockImplementation(async (url) => {
    const path = Object.keys(routes).find((p) => String(url).endsWith(p));
    return routes[path]();
  });

const json = (body) => async () => ({ ok: true, status: 200, json: async () => body });
// What the proxy answers for a backend that is not there: an HTML page.
const notJSON = async () => ({
  ok: false,
  status: 502,
  json: async () => {
    throw new SyntaxError('Unexpected token <');
  },
});
const owner = { enabled: true, authenticated: true, identity: 'admin', role: 'owner' };

describe('AuthGate', () => {
  afterEach(() => {
    jest.restoreAllMocks();
    jest.useRealTimers();
  });

  test('shows the login screen when not authenticated', async () => {
    jest
      .spyOn(global, 'fetch')
      .mockResolvedValue({ ok: true, json: async () => ({ enabled: true, authenticated: false }) });

    render(
      <AuthGate>
        <div>secret app</div>
      </AuthGate>
    );

    expect(await screen.findByRole('button', { name: /sign in/i })).toBeInTheDocument();
    expect(screen.queryByText('secret app')).not.toBeInTheDocument();
  });

  test('renders the app when authenticated', async () => {
    jest.spyOn(global, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({
        enabled: true,
        authenticated: true,
        identity: 'admin',
        roles: ['admin'],
      }),
    });

    render(
      <AuthGate>
        <div>secret app</div>
      </AuthGate>
    );

    expect(await screen.findByText('secret app')).toBeInTheDocument();
  });

  test('signing out asks again, so the login page offers the provider', async () => {
    let me = owner;
    answering({
      '/auth/me': () => json(me)(),
      '/auth/logout': json({}),
      '/readyz': json({ status: 'ok', checks: {} }),
    });
    const SignOut = () => {
      const auth = useAuth();
      return (
        <button type="button" onClick={auth.logout}>
          out
        </button>
      );
    };
    render(
      <AuthGate>
        <SignOut />
      </AuthGate>
    );
    const out = await screen.findByRole('button', { name: 'out' });
    // The owner's own answer names no provider: only who is not in is told.
    me = { enabled: true, authenticated: false, sso: { name: 'authentik' } };
    await act(async () => out.click());
    expect(
      await screen.findByRole('button', { name: 'Sign in with authentik' })
    ).toBeInTheDocument();
  });

  test('a backend that does not answer gets its own page, not a login', async () => {
    jest.spyOn(global, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'));
    render(<AuthGate>the app</AuthGate>);
    expect(await screen.findByText('KubeNDT is not answering')).toBeInTheDocument();
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();
  });

  test('Try now shows it is trying and says when the answer is still none', async () => {
    jest.useFakeTimers();
    jest.spyOn(global, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'));
    render(<AuthGate>the app</AuthGate>);
    const button = await screen.findByRole('button', { name: 'Try now' });
    const asked = global.fetch.mock.calls.length;

    await act(async () => {
      button.click();
    });
    expect(screen.getByRole('button', { name: 'Trying…' })).toBeDisabled();
    expect(global.fetch.mock.calls.length).toBe(asked + 1);

    await act(async () => {
      jest.advanceTimersByTime(700);
    });
    expect(await screen.findByRole('button', { name: 'Try now' })).toBeEnabled();
    expect(screen.getByRole('status')).toHaveTextContent(/Still no answer at/);
  });

  test("the proxy's error page counts as no answer", async () => {
    answering({ '/auth/me': notJSON });
    render(<AuthGate>the app</AuthGate>);
    expect(await screen.findByText('KubeNDT is not answering')).toBeInTheDocument();
  });

  test('a backend waiting for its cluster says so and goes on by itself', async () => {
    jest.useFakeTimers();
    const routes = {
      '/auth/me': json({ enabled: true, authenticated: false, cluster_waiting: true }),
      '/readyz': json({ checks: { kubernetes: 'ok' } }),
    };
    answering(routes);
    render(<AuthGate>the app</AuthGate>);
    expect(await screen.findByText('The cluster is not answering')).toBeInTheDocument();
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();

    routes['/auth/me'] = json({ enabled: true, authenticated: false });
    await act(async () => {
      jest.advanceTimersByTime(5000);
    });
    expect(await screen.findByLabelText('Password')).toBeInTheDocument();
  });

  test('a backend back before its cluster does not send someone signed in to the login', async () => {
    const routes = {
      '/auth/me': json(owner),
      '/readyz': json({ status: 'degraded', checks: { kubernetes: 'unreachable' } }),
    };
    answering(routes);
    render(<AuthGate>the app</AuthGate>);
    expect(await screen.findByText('the app')).toBeInTheDocument();

    // The restarted backend cannot check the cookie and says so.
    routes['/auth/me'] = json({ enabled: true, authenticated: false, cluster_waiting: true });
    await act(async () => {
      window.dispatchEvent(new CustomEvent('kubendt:unauthorized'));
    });
    await waitFor(() => expect(global.fetch.mock.calls.length).toBeGreaterThan(2));
    expect(screen.getByText('the app')).toBeInTheDocument();
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();

    // A session that is really gone still ends at the login.
    routes['/auth/me'] = json({ enabled: true, authenticated: false });
    await act(async () => {
      window.dispatchEvent(new CustomEvent('kubendt:unauthorized'));
    });
    expect(await screen.findByLabelText('Password')).toBeInTheDocument();
  });

  test('someone signed in keeps the page and gets a notice while the cluster is silent', async () => {
    jest.useFakeTimers();
    const routes = {
      '/auth/me': json(owner),
      '/readyz': json({ status: 'degraded', checks: { kubernetes: 'unreachable' } }),
    };
    answering(routes);
    render(<AuthGate>the app</AuthGate>);
    expect(await screen.findByText('the app')).toBeInTheDocument();
    expect(await screen.findByRole('status')).toHaveTextContent('The cluster is not answering');

    routes['/readyz'] = notJSON;
    await act(async () => {
      jest.advanceTimersByTime(5000);
    });
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('KubeNDT is not answering')
    );
    expect(screen.getByText('the app')).toBeInTheDocument();

    routes['/readyz'] = json({ status: 'ready', checks: { kubernetes: 'ok' } });
    await act(async () => {
      jest.advanceTimersByTime(5000);
    });
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument());
  });
});
