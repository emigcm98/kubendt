import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AuthContext } from '../auth/AuthContext';
import NamespaceNavbar from './NamespaceNavbar';
import { useNamespaceAccess } from './useNamespaceAccess';

jest.mock('react-router-dom', () => ({ useNavigate: () => () => {} }));

const Page = ({ level }) => {
  const { access, readAccess } = useNamespaceAccess('lab');
  return (
    <NamespaceNavbar namespace="lab" level={level} access={access} onReadAccess={readAccess} />
  );
};

const show = async (level = 'owner', isAdmin = false) => {
  render(
    <AuthContext.Provider value={{ enabled: true, isAdmin }}>
      <Page level={level} />
    </AuthContext.Provider>
  );
  fireEvent.click(screen.getByRole('button', { name: /Namespace/ }));
  await screen.findByText('ana');
};

describe('the options of a namespace from its menu', () => {
  let state;
  beforeEach(() => {
    state = { external: true, configuration: true };
    jest.spyOn(global, 'fetch').mockImplementation(async (url, opts) => {
      if (opts?.method === 'PUT') {
        Object.assign(state, JSON.parse(opts.body));
        return { ok: true, status: 200, json: async () => JSON.parse(opts.body) };
      }
      if (url.includes('/namespaces/access/')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({ owner: 'ana', guests: {}, registries: [], ...state }),
        };
      }
      return { ok: false, status: 404, json: async () => ({}) };
    });
  });
  afterEach(() => jest.restoreAllMocks());

  test('one entry opens them, where sharing and the external network were', async () => {
    await show();
    expect(screen.queryByRole('menuitemcheckbox')).toBeNull();
    expect(screen.queryByText(/Share or hand over|Who is in/)).toBeNull();
    fireEvent.click(screen.getByRole('menuitem', { name: /Options/ }));
    const dialog = await screen.findByRole('dialog', { name: 'Namespace options' });
    expect(dialog).toHaveTextContent('Options of lab');
    expect(screen.queryByRole('menu')).toBeNull();
    await waitFor(() =>
      expect(screen.getByRole('switch', { name: 'Configuration through KubeNDT' })).toBeEnabled()
    );
  });

  test('configuring turned off there is told in the menu once it is read again', async () => {
    await show();
    expect(screen.getByRole('menuitem', { name: /Options/ })).not.toHaveTextContent('off');
    fireEvent.click(screen.getByRole('menuitem', { name: /Options/ }));
    const option = await screen.findByRole('switch', { name: 'Configuration through KubeNDT' });
    await waitFor(() => expect(option).toBeEnabled());
    fireEvent.click(option);
    await waitFor(() => expect(state.configuration).toBe(false));
    fireEvent.click(screen.getAllByRole('button', { name: 'Close' }).at(-1));
    fireEvent.click(screen.getByRole('button', { name: /Namespace/ }));
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Options/ })).toHaveTextContent(
        'configuration off'
      )
    );
  });

  test('a guest opens them too, to read', async () => {
    await show('viewer');
    fireEvent.click(screen.getByRole('menuitem', { name: /Options/ }));
    const option = await screen.findByRole('switch', { name: 'Configuration through KubeNDT' });
    await waitFor(() => expect(option).toBeChecked());
    expect(option).toBeDisabled();
    expect(screen.queryByLabelText('Account to invite')).toBeNull();
  });
});
