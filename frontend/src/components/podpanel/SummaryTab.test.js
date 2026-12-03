import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import SummaryTab from './SummaryTab';

const pod = {
  name: 'r1-1',
  baseName: 'r1',
  type: 'router',
  replicaIndex: 1,
  replicaCount: 2,
  status: 'Running',
  image: 'frr:10',
  node: 'worker1',
};
const catalogue = {
  icons: [
    { name: 'router', label: 'Router' },
    { name: 'firewall', label: 'Firewall' },
    { name: 'server', label: 'Server' },
  ],
  by_type: { host: 'server', router: 'router', switch: 'switch' },
};

beforeEach(() => {
  global.fetch = jest.fn(() =>
    Promise.resolve({ ok: true, json: () => Promise.resolve(catalogue) })
  );
});

const tab = (props) =>
  render(
    <SummaryTab pod={pod} driverCaps={[]} driverDisplay="FRR" podMetrics={false} {...props} />
  );

// First in the file: the catalogue is kept by the module once it is read.
test('a catalogue that could not be read is asked for again by the next panel', async () => {
  global.fetch = jest.fn(() => Promise.resolve({ ok: false, json: () => Promise.resolve({}) }));
  const onSetIcon = jest.fn();
  const { unmount } = tab({ onSetIcon });
  await waitFor(() => expect(global.fetch).toHaveBeenCalledTimes(1));
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  unmount();
  global.fetch = jest.fn(() =>
    Promise.resolve({ ok: true, json: () => Promise.resolve(catalogue) })
  );
  tab({ onSetIcon });
  expect(await screen.findByRole('combobox')).toHaveValue('');
});

test('the icon is picked from the catalogue and set on the node, not on the replica', async () => {
  const onSetIcon = jest.fn(() => Promise.resolve({}));
  tab({ onSetIcon });
  const select = await screen.findByTitle(/Every replica of the node takes it/);
  expect(select).toHaveValue('');
  expect(screen.getByRole('option', { name: 'Default (Router)' })).toBeInTheDocument();
  fireEvent.change(select, { target: { value: 'firewall' } });
  await waitFor(() => expect(onSetIcon).toHaveBeenCalledWith('r1', 'firewall'));
});

test('a node that names its icon shows it, and what the backend refuses is said', async () => {
  const onSetIcon = jest.fn(() => Promise.resolve({ error: 'no such node' }));
  tab({ onSetIcon, pod: { ...pod, icon: 'firewall' } });
  const select = await screen.findByTitle(/Every replica of the node takes it/);
  expect(select).toHaveValue('firewall');
  fireEvent.change(select, { target: { value: '' } });
  expect(await screen.findByText('no such node')).toBeInTheDocument();
  expect(onSetIcon).toHaveBeenCalledWith('r1', '');
});

test('an account that may not change the lab reads the icon as text', async () => {
  tab({ pod: { ...pod, icon: 'firewall' } });
  expect(await screen.findByText('Firewall')).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
});
