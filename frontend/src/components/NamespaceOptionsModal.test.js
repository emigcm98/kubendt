import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AuthContext } from '../auth/AuthContext';
import NamespaceOptionsModal from './NamespaceOptionsModal';

let state;
let sent;
beforeEach(() => {
  state = {
    owner: 'ana',
    guests: { bob: 'viewer' },
    external: true,
    configuration: true,
    registries: ['lab-images'],
    refuse: '',
  };
  sent = [];
  jest.spyOn(global, 'fetch').mockImplementation(async (url, opts) => {
    const what = url.match(/\/namespaces\/(\w+)\/lab$/)?.[1];
    if (opts?.method === 'PUT') {
      const body = JSON.parse(opts.body);
      sent.push([what, body]);
      if (state.refuse)
        return { ok: false, status: 403, json: async () => ({ error: state.refuse }) };
      Object.assign(state, body);
      return { ok: true, status: 200, json: async () => ({ namespace: 'lab', ...body }) };
    }
    const { refuse, ...access } = state;
    return { ok: true, status: 200, json: async () => ({ namespace: 'lab', ...access }) };
  });
});
afterEach(() => jest.restoreAllMocks());

const show = async (auth = {}, props = {}) => {
  const onChanged = jest.fn();
  render(
    <AuthContext.Provider value={{ enabled: true, isAdmin: false, ...auth }}>
      <NamespaceOptionsModal namespace="lab" onClose={() => {}} onChanged={onChanged} {...props} />
    </AuthContext.Provider>
  );
  await screen.findByText('lab-images', { exact: false });
  return onChanged;
};
const option = (name) => screen.getByRole('switch', { name });

test('its owner sees who is in, lets an account in and changes a level', async () => {
  const onChanged = await show();
  expect(screen.getByText('ana')).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText('Account to invite'), { target: { value: ' carol ' } });
  fireEvent.change(screen.getByLabelText('Level'), { target: { value: 'editor' } });
  fireEvent.click(screen.getByRole('button', { name: 'Invite' }));
  await screen.findByText('carol');
  expect(sent[0]).toEqual(['access', { owner: 'ana', guests: { bob: 'viewer', carol: 'editor' } }]);
  expect(screen.getByLabelText('Account to invite')).toHaveValue('');
  fireEvent.change(screen.getByLabelText('Level of bob'), { target: { value: 'operator' } });
  await waitFor(() => expect(state.guests.bob).toBe('operator'));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Remove bob' })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: 'Remove bob' }));
  await waitFor(() => expect(screen.queryByText('bob')).toBeNull());
  expect(onChanged).toHaveBeenCalledTimes(3);
  expect(screen.getByText('Saved.')).toBeInTheDocument();
});

test('its owner turns configuring off and on, the external network is an admin’s', async () => {
  await show();
  const configuration = option('Configuration through KubeNDT');
  expect(configuration).toBeChecked();
  fireEvent.click(configuration);
  await waitFor(() => expect(configuration).not.toBeChecked());
  expect(sent).toEqual([['configuration', { configuration: false }]]);
  fireEvent.click(configuration);
  await waitFor(() => expect(configuration).toBeChecked());
  expect(state.configuration).toBe(true);

  const external = option('External network');
  expect(external).toBeChecked();
  expect(external).toBeDisabled();
  expect(screen.getByText(/An admin changes it\./)).toBeInTheDocument();
});

test('an admin turns the external network of any namespace', async () => {
  state.external = false;
  await show({ isAdmin: true });
  const external = option('External network');
  expect(external).not.toBeChecked();
  expect(external).toBeEnabled();
  fireEvent.click(external);
  await waitFor(() => expect(external).toBeChecked());
  expect(sent).toEqual([['external', { external: true }]]);
});

test('a guest reads how things are and changes nothing', async () => {
  state.configuration = false;
  await show({}, { readOnly: true });
  expect(screen.getByText('bob')).toBeInTheDocument();
  expect(screen.getByText('viewer')).toBeInTheDocument();
  expect(screen.queryByLabelText('Account to invite')).toBeNull();
  expect(screen.queryByLabelText('New owner')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Remove bob' })).toBeNull();
  const configuration = option('Configuration through KubeNDT');
  expect(configuration).not.toBeChecked();
  expect(configuration).toBeDisabled();
  expect(screen.getByText(/Its owner changes it\./)).toBeInTheDocument();
  expect(option('External network')).toBeDisabled();
});

test('a change that is refused says why and leaves the option as it was', async () => {
  state.refuse = 'Only its owner changes the options of a namespace.';
  await show();
  const configuration = option('Configuration through KubeNDT');
  fireEvent.click(configuration);
  await screen.findByText('Only its owner changes the options of a namespace.');
  expect(configuration).toBeChecked();
  expect(screen.queryByText('Saved.')).toBeNull();
});

test('handing it over asks first and keeps the owner as an editor', async () => {
  await show();
  fireEvent.change(screen.getByLabelText('New owner'), { target: { value: 'bob' } });
  fireEvent.click(screen.getByRole('button', { name: 'Hand over' }));
  expect(await screen.findByText(/stays as an editor/)).toBeInTheDocument();
  expect(sent).toEqual([]);
  const confirm = screen.getAllByRole('button', { name: 'Hand over' }).at(-1);
  fireEvent.click(confirm);
  await waitFor(() => expect(state.owner).toBe('bob'));
  expect(sent[0]).toEqual(['access', { owner: 'bob', guests: { ana: 'editor' } }]);
});

test('with no accounts there is nobody to let in, and the options of the lab are there', async () => {
  state.registries = [];
  render(
    <AuthContext.Provider value={{ enabled: false, isAdmin: true }}>
      <NamespaceOptionsModal namespace="lab" onClose={() => {}} />
    </AuthContext.Provider>
  );
  await screen.findByText(/None\. An admin gives them in Settings\./);
  expect(screen.queryByText('Guests')).toBeNull();
  expect(screen.queryByLabelText('Account to invite')).toBeNull();
  expect(option('Configuration through KubeNDT')).toBeEnabled();
  expect(option('External network')).toBeEnabled();
});
