import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import UsersPage from './UsersPage';
import { AuthContext } from '../auth/AuthContext';

// CRA's jest cannot resolve react-router 7's package exports, so the hooks
// are stubbed.
const mockNavigate = jest.fn();
jest.mock('react-router-dom', () => ({
  useNavigate: () => mockNavigate,
}));

const users = [
  { username: 'admin', role: 'owner', disabled: false, created_at: 1700000000 },
  {
    username: 'alice',
    role: 'user',
    disabled: false,
    must_change_password: true,
    can_create_namespaces: true,
    quota_namespaces: 2,
    quota_pods: 0,
    quota_pods_per_namespace: 5,
    created_at: 1700000000,
  },
];

const asOwner = (ui) =>
  render(
    <AuthContext.Provider
      value={{ enabled: true, identity: 'admin', role: 'owner', isAdmin: true }}
    >
      {ui}
    </AuthContext.Provider>
  );

describe('UsersPage', () => {
  beforeEach(() => {
    jest.spyOn(global, 'fetch').mockImplementation(async (url, init = {}) => {
      if (String(url).endsWith('/users') && (!init.method || init.method === 'GET')) {
        return { ok: true, json: async () => ({ users }) };
      }
      if (String(url).endsWith('/users/alice/namespaces')) {
        return {
          ok: true,
          json: async () => ({
            username: 'alice',
            namespaces: [
              { namespace: 'lab', owner: 'alice', level: 'owner' },
              { namespace: 'shared', owner: 'bob', level: 'editor' },
            ],
          }),
        };
      }
      if (String(url).endsWith('/namespaces/')) {
        return {
          ok: true,
          json: async () => ({
            namespaces: [{ name: 'lab' }, { name: 'shared' }, { name: 'other' }],
          }),
        };
      }
      if (String(url).endsWith('/users') && init.method === 'POST') {
        return {
          ok: true,
          status: 201,
          json: async () => ({
            user: { username: 'bob', role: 'user' },
            password: 'generated-one',
          }),
        };
      }
      return { ok: true, json: async () => ({}) };
    });
    Object.assign(navigator, { clipboard: { writeText: jest.fn().mockResolvedValue() } });
  });

  afterEach(() => {
    global.fetch.mockRestore();
  });

  test('lists the accounts with their role, standing and quota', async () => {
    asOwner(<UsersPage />);
    expect(await screen.findByText('alice')).toBeInTheDocument();
    expect(screen.getByText('owner')).toBeInTheDocument();
    expect(screen.getByText('password to change')).toBeInTheDocument();
    expect(screen.getByText('may create')).toBeInTheDocument();
    expect(screen.getByText('2 / default / 5')).toBeInTheDocument();
  });

  test('creates an account and shows the generated password once', async () => {
    asOwner(<UsersPage />);
    await screen.findByText('alice');
    fireEvent.change(screen.getByLabelText('Account'), { target: { value: 'bob' } });
    fireEvent.click(screen.getByRole('button', { name: 'Create account' }));
    expect(await screen.findByText('generated-one')).toBeInTheDocument();
    const post = global.fetch.mock.calls.find(([, init]) => init?.method === 'POST');
    expect(JSON.parse(post[1].body)).toMatchObject({ username: 'bob', role: 'user' });
  });

  test('says so when the generated password could not be copied', async () => {
    // Plain HTTP: no clipboard API, and here the fallback fails too.
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    document.execCommand = jest.fn(() => false);
    asOwner(<UsersPage />);
    await screen.findByText('alice');
    fireEvent.change(screen.getByLabelText('Account'), { target: { value: 'bob' } });
    fireEvent.click(screen.getByRole('button', { name: 'Create account' }));
    expect(await screen.findByText('generated-one')).toBeInTheDocument();
    expect(
      await screen.findByRole('button', { name: 'Not copied, select it' })
    ).toBeInTheDocument();
    delete document.execCommand;
  });

  test('a picked account opens with its namespaces and settings', async () => {
    asOwner(<UsersPage />);
    fireEvent.click(await screen.findByText('alice'));
    expect(screen.getAllByLabelText('Role')[1]).toHaveValue('user');
    expect(screen.getByRole('button', { name: 'Delete account' })).toBeInTheDocument();
    expect(await screen.findByText('shared')).toBeInTheDocument();
    expect(screen.getByLabelText('Level in shared')).toHaveValue('editor');
    expect(screen.getByLabelText('Namespace to add')).toBeInTheDocument();
  });

  describe('with a provider set up', () => {
    const withProvider = (sso, more = []) => {
      const list = [
        ...users,
        { username: 'bob', role: 'user', source: 'oidc', created_at: 1700000000 },
        ...more,
      ];
      const inner = global.fetch.getMockImplementation();
      global.fetch.mockImplementation(async (url, init = {}) => {
        if (String(url).endsWith('/users') && (!init.method || init.method === 'GET')) {
          return { ok: true, json: async () => ({ users: list, sso }) };
        }
        if (String(url).endsWith('/users/alice/password')) {
          return { ok: true, json: async () => ({ password: 'a-new-one' }) };
        }
        return inner(url, init);
      });
    };
    const sent = (method, tail) =>
      global.fetch.mock.calls.find(
        ([url, init]) => init?.method === method && String(url).endsWith(tail)
      );

    test('the table says how each account signs in', async () => {
      withProvider({ name: 'authentik', roles_from_provider: false });
      asOwner(<UsersPage />);
      await screen.findByText('bob');
      expect(screen.getByRole('button', { name: /^Sign-in/ })).toBeInTheDocument();
      expect(screen.getByText('provider')).toBeInTheDocument();
      expect(screen.getAllByText('password')).toHaveLength(2);
    });

    test('an account is made for the provider with no password', async () => {
      withProvider({ name: 'authentik', roles_from_provider: false });
      asOwner(<UsersPage />);
      await screen.findByText('bob');
      fireEvent.change(screen.getByLabelText('Signs in with'), { target: { value: 'oidc' } });
      expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();
      fireEvent.change(screen.getByLabelText('Account'), { target: { value: 'carol' } });
      fireEvent.click(screen.getByRole('button', { name: 'Create account' }));
      await waitFor(() => expect(sent('POST', '/users')).toBeTruthy());
      expect(JSON.parse(sent('POST', '/users')[1].body)).toMatchObject({
        username: 'carol',
        source: 'oidc',
        password: '',
      });
    });

    test('the role of its accounts is not changed here when its groups decide', async () => {
      withProvider({ name: 'authentik', roles_from_provider: true });
      asOwner(<UsersPage />);
      fireEvent.click(await screen.findByText('bob'));
      await screen.findByText('No namespaces yet.');
      expect(screen.getAllByLabelText('Role')[1]).toBeDisabled();
      expect(screen.getByText('Its groups in authentik decide the role.')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Reset password' })).not.toBeInTheDocument();
    });

    test('an account moves to the provider and back to a password', async () => {
      withProvider({ name: 'authentik', roles_from_provider: false });
      asOwner(<UsersPage />);
      fireEvent.click(await screen.findByText('alice'));
      await screen.findByText('shared');
      fireEvent.click(screen.getByRole('button', { name: 'Move to authentik' }));
      fireEvent.click(screen.getByRole('button', { name: 'Move account' }));
      await waitFor(() => expect(sent('PUT', '/users/alice')).toBeTruthy());
      expect(JSON.parse(sent('PUT', '/users/alice')[1].body)).toEqual({ source: 'oidc' });

      fireEvent.click(screen.getByRole('cell', { name: 'bob' }));
      await screen.findByText('No namespaces yet.');
      fireEvent.click(screen.getByRole('button', { name: 'Give it a password instead' }));
      expect(screen.getByText(/Its sessions and API tokens end/)).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Move account' }));
      await waitFor(() => expect(sent('PUT', '/users/bob')).toBeTruthy());
      expect(JSON.parse(sent('PUT', '/users/bob')[1].body)).toEqual({ source: 'local' });
      await waitFor(() => expect(sent('POST', '/users/bob/password')).toBeTruthy());
      await screen.findByText('No namespaces yet.');
    });
  });

  test('without a provider the page is as it was', async () => {
    asOwner(<UsersPage />);
    fireEvent.click(await screen.findByText('alice'));
    await screen.findByText('shared');
    expect(screen.queryByRole('button', { name: /^Sign-in/ })).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Signs in with')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Move to/ })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reset password' })).toBeInTheDocument();
  });

  test('the table filters and sorts', async () => {
    asOwner(<UsersPage />);
    await screen.findByText('alice');
    fireEvent.change(screen.getByLabelText('Filter the accounts'), { target: { value: 'owner' } });
    expect(screen.getByText('1 of 2')).toBeInTheDocument();
    expect(screen.queryByText('alice')).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Filter the accounts'), { target: { value: '' } });
    // Sorted by account already, so one click turns it around.
    fireEvent.click(screen.getByRole('button', { name: /^Account/ }));
    const names = screen
      .getAllByRole('row')
      .slice(1)
      .map((r) => r.querySelector('.users-name').textContent);
    expect(names[0]).toMatch(/^alice/);
  });
});
