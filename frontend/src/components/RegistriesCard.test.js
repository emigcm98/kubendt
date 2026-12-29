import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import RegistriesCard, { firstTags, shortImage, whoUses } from './RegistriesCard';
import { coverage } from './podpanel/images';
import { AuthContext } from '../auth/AuthContext';

const campus = {
  name: 'campus',
  address: 'reg.example.org/net',
  username: 'puller',
  everyone: false,
  users: ['alice'],
  namespaces: ['lab'],
  used_by: ['lab'],
  images: ['reg.example.org/net/mystery', 'reg.example.org/net/probe:1'],
};

const own = {
  image: 'reg.example.org/net/xrd-router:24.4.2-4',
  drivers: ['XRDRouterDriver'],
  tried: [],
  state: 'found',
};
const old = (tag) => ({
  image: `reg.example.org/net/xrd-router:${tag}`,
  drivers: [],
  tried: [{ driver: 'XRDRouterDriver', image: 'localhost/xrd-router:24.4.2-4' }],
  state: 'found',
});
const mystery = {
  image: 'reg.example.org/net/mystery:1',
  drivers: [],
  tried: [],
  state: 'found',
};
const gone = { ...mystery, image: 'reg.example.org/net/probe:1', state: 'missing' };
const found = { state: 'ok', images: [own, old(9), old(8), old(7), old(6), mystery, gone] };

const answers = (more = {}) => {
  const routes = {
    'GET /registries': { registries: [campus] },
    'GET /registries/campus/images': found,
    'GET /users': {
      users: [
        { username: 'admin', role: 'owner' },
        { username: 'alice', role: 'user' },
      ],
    },
    'GET /namespaces/': {
      namespaces: [
        { name: 'lab', owner: 'alice' },
        { name: 'mine', owner: 'admin' },
      ],
    },
    ...more,
  };
  jest.spyOn(global, 'fetch').mockImplementation(async (url, init = {}) => {
    const key = `${init.method || 'GET'} ${String(url)
      .replace(/^https?:\/\/[^/]+/, '')
      .replace(/^\/api/, '')}`;
    const answer = await routes[key];
    if (!answer) return { ok: false, status: 404, json: async () => ({ error: `no ${key}` }) };
    return answer.error
      ? { ok: false, status: 400, json: async () => answer }
      : { ok: true, json: async () => answer };
  });
};

const show = (enabled = true) =>
  render(
    <AuthContext.Provider value={{ enabled, isAdmin: true }}>
      <RegistriesCard />
    </AuthContext.Provider>
  );

afterEach(() => jest.restoreAllMocks());

it('tells the images a driver was tried with from the ones none was', () => {
  expect(coverage(own)).toEqual({ known: true, text: 'XRDRouterDriver' });
  expect(coverage(old(9)).text).toBe('XRDRouterDriver was tried with 24.4.2-4');
  const both = ['LinuxRouterDriver', 'LinuxSwitchDriver'].map((driver) => ({
    driver,
    image: 'alpine:3.24.2',
  }));
  expect(coverage({ image: 'reg:5000/alpine:1', drivers: [], tried: both }).text).toBe(
    'LinuxRouterDriver, LinuxSwitchDriver were tried with 3.24.2'
  );
  // The same version under another name is not the driver's.
  expect(coverage({ image: 'reg:5000/alpine:3.24.2', drivers: [], tried: both }).text).toBe(
    'LinuxRouterDriver, LinuxSwitchDriver were tried with alpine:3.24.2'
  );
  expect(coverage(mystery)).toEqual({ known: false, text: 'No driver was tried with it' });
  expect(firstTags(found.images)).toEqual([own, old(9), old(8), mystery, gone]);
  expect(shortImage('reg.example.org/net/a/b:1', 'reg.example.org/net')).toBe('a/b:1');
});

it('says who may use a registry', () => {
  expect(whoUses(campus)).toBe('the admins, alice, namespace lab');
  expect(whoUses({ everyone: false, users: [], namespaces: [] })).toBe('the admins');
  expect(whoUses({ everyone: true, users: ['alice'], namespaces: [] })).toBe('everyone');
});

it('lists them with their images, and checks one', async () => {
  answers({ 'GET /registries/campus/images?fresh=true': { ...found, images: [own] } });
  show();
  expect(await screen.findByText('mystery:1')).toBeInTheDocument();
  expect(screen.getAllByText('not in the registry')).toHaveLength(1);
  expect(screen.queryByText('xrd-router:7')).toBeNull();
  fireEvent.click(screen.getByText('Show 2 more'));
  expect(screen.getByText('xrd-router:6')).toBeInTheDocument();
  // An answer nobody asked for says something only when it is bad.
  expect(screen.queryByText('It takes the credential.')).toBeNull();
  expect(screen.getByText('Running in lab')).toBeInTheDocument();
  fireEvent.click(screen.getByTitle('Delete campus'));
  expect(screen.getByRole('alertdialog')).toHaveTextContent('What runs in lab stays');
  fireEvent.click(screen.getByText('Cancel'));
  fireEvent.click(screen.getByText('Check'));
  expect(await screen.findByText('It takes the credential.')).toBeInTheDocument();
  expect(screen.queryByText('mystery:1')).toBeNull();
});

it('says that it is reading them', async () => {
  answers({ 'GET /registries/campus/images': new Promise(() => {}) });
  show();
  expect(await screen.findByText('Reading its images…')).toBeInTheDocument();
});

it('says a registry refuses its credential without being asked', async () => {
  answers({ 'GET /registries/campus/images': { state: 'refused', images: [] } });
  show();
  expect(await screen.findByText('It refuses the credential.')).toBeInTheDocument();
});

it('says when nothing was found', async () => {
  answers({ 'GET /registries/campus/images': { state: 'ok', images: [] } });
  show();
  expect(await screen.findByText(/none of the images the drivers know/)).toBeInTheDocument();
});

it('edits one without sending a password that was not typed', async () => {
  answers({ 'PUT /registries/campus': { registry: campus } });
  show();
  fireEvent.click(await screen.findByTitle('Edit campus'));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByLabelText('Address')).toBeDisabled();
  await within(dialog).findByRole('checkbox', { name: 'lab' });
  // An admin's namespace uses every registry, so it is no choice.
  expect(within(dialog).queryByRole('checkbox', { name: 'mine' })).toBeNull();
  fireEvent.click(within(dialog).getByRole('checkbox', { name: 'alice' }));
  fireEvent.click(within(dialog).getByText('Save'));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  const put = global.fetch.mock.calls.find(([, init]) => init?.method === 'PUT');
  const body = JSON.parse(put[1].body);
  expect(body.password).toBeUndefined();
  expect(body.users).toEqual([]);
  expect(body.images).toEqual(['mystery', 'probe:1']);
});

it('keeps the dialog open with what the registry said', async () => {
  answers({ 'POST /registries': { error: 'reg does not take this username and password.' } });
  show(false);
  fireEvent.click(await screen.findByText('Add'));
  const dialog = screen.getByRole('dialog');
  // With no accounts there is nobody to choose.
  expect(within(dialog).queryByText('Who may use it')).toBeNull();
  fireEvent.click(within(dialog).getByText('Save'));
  expect(await within(dialog).findByText(/does not take/)).toBeInTheDocument();
});
