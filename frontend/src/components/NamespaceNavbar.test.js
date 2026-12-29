import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AuthContext } from '../auth/AuthContext';
import NamespaceNavbar from './NamespaceNavbar';
import { useNamespaceAccess } from './useNamespaceAccess';

jest.mock('react-router-dom', () => ({ useNavigate: () => () => {} }));

const Page = () => {
  const { access, readAccess, turnExternal } = useNamespaceAccess('lab');
  return (
    <NamespaceNavbar
      namespace="lab"
      level="owner"
      access={access}
      onReadAccess={readAccess}
      onExternal={turnExternal}
    />
  );
};

const show = async (isAdmin) => {
  render(
    <AuthContext.Provider value={{ isAdmin }}>
      <Page />
    </AuthContext.Provider>
  );
  fireEvent.click(screen.getByRole('button', { name: /Namespace/ }));
  await screen.findByText('ana');
};

describe('the external network in the namespace menu', () => {
  let state;
  beforeEach(() => {
    state = { external: true, refuse: '' };
    jest.spyOn(global, 'fetch').mockImplementation(async (url, opts) => {
      if (opts?.method === 'PUT') {
        if (state.refuse)
          return { ok: false, status: 500, json: async () => ({ error: state.refuse }) };
        state.external = JSON.parse(opts.body).external;
        return { ok: true, status: 200, json: async () => ({ external: state.external }) };
      }
      if (url.includes('/namespaces/access/')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({ owner: 'ana', guests: {}, external: state.external }),
        };
      }
      return { ok: false, status: 404, json: async () => ({}) };
    });
  });
  afterEach(() => jest.restoreAllMocks());

  test('an admin turns it off and on', async () => {
    await show(true);
    const item = screen.getByRole('menuitemcheckbox', { name: /External network/ });
    expect(item).toBeChecked();
    fireEvent.click(item);
    await waitFor(() => expect(item).not.toBeChecked());
    expect(state.external).toBe(false);
    expect(item).toHaveTextContent('off');
    fireEvent.click(item);
    await waitFor(() => expect(item).toBeChecked());
    expect(state.external).toBe(true);
  });

  test('nobody else is offered it, the owner of the namespace neither', async () => {
    await show(false);
    expect(screen.queryByRole('menuitemcheckbox')).toBeNull();
  });

  test('one that is not changed stays as it was and says why', async () => {
    state.refuse = 'the cluster does not answer';
    await show(true);
    const item = screen.getByRole('menuitemcheckbox');
    fireEvent.click(item);
    await screen.findByText('the cluster does not answer');
    expect(item).toBeChecked();
  });
});
