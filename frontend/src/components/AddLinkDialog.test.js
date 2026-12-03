import { render, screen, fireEvent } from '@testing-library/react';
import AddLinkDialog from './AddLinkDialog';

const ends = [
  { pod: 'r1-0', label: 'r1', liveLinks: true, used: new Set(['eth0', 'eth1']) },
  { pod: 'vy-0', label: 'vy', liveLinks: false, used: new Set(['eth0']) },
];
const kinds = [
  { name: 'serial', label: 'Serial', rate: '1544kbit', stroke: 'serial' },
  { name: 'radio', label: 'Radio', stroke: 'wireless' },
];

test('the ends start on their next free interface and the link goes out as a modify would take it', () => {
  const onSubmit = jest.fn();
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={() => {}} onSubmit={onSubmit} />);
  const [ifaceA, ifaceB] = screen.getAllByLabelText('Interface');
  expect(ifaceA).toHaveValue('eth2');
  expect(ifaceB).toHaveValue('eth1');
  fireEvent.change(screen.getAllByLabelText('Addresses')[0], { target: { value: '10.9.0.1/30' } });
  fireEvent.change(screen.getAllByLabelText('Addresses')[1], { target: { value: '10.9.0.2/30' } });
  fireEvent.change(screen.getByLabelText('Kind'), { target: { value: 'serial' } });
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'WAN' } });
  fireEvent.click(screen.getByRole('button', { name: 'Add link' }));
  expect(onSubmit).toHaveBeenCalledWith({
    node: 'r1-0',
    localIntf: 'eth2',
    peerNode: 'vy-0',
    peerIntf: 'eth1',
    localIp: '10.9.0.1/30',
    peerIp: '10.9.0.2/30',
    kind: 'serial',
    name: 'WAN',
  });
});

test('an end takes several addresses, sent as a list', () => {
  const onSubmit = jest.fn();
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={() => {}} onSubmit={onSubmit} />);
  const [a, b] = screen.getAllByLabelText('Addresses');
  fireEvent.change(a, { target: { value: '10.9.0.1/30, fd00:9::1/64' } });
  fireEvent.change(b, { target: { value: 'fd00:9::2/64' } });
  fireEvent.click(screen.getByRole('button', { name: 'Add link' }));
  expect(onSubmit.mock.calls[0][0]).toMatchObject({
    localIp: ['10.9.0.1/30', 'fd00:9::1/64'],
    peerIp: 'fd00:9::2/64',
  });
});

test('ends with no family in common keep the button off', () => {
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={() => {}} onSubmit={() => {}} />);
  const [a, b] = screen.getAllByLabelText('Addresses');
  fireEvent.change(a, { target: { value: '10.9.0.1/30' } });
  fireEvent.change(b, { target: { value: 'fd00:9::2/64' } });
  expect(screen.getByText('The two ends share no address family.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Add link' })).toBeDisabled();
});

test('the shaping and MTU stay folded and empty unless given', () => {
  const onSubmit = jest.fn();
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={() => {}} onSubmit={onSubmit} />);
  expect(screen.getByText('Shaping and MTU').closest('details')).not.toHaveAttribute('open');
  fireEvent.click(screen.getByRole('button', { name: 'Add link' }));
  expect(Object.keys(onSubmit.mock.calls[0][0])).not.toContain('delay');
  fireEvent.change(screen.getByLabelText('Jitter'), { target: { value: '2ms' } });
  expect(screen.getByText('Jitter: Only with a delay.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Add link' })).toBeDisabled();
  fireEvent.change(screen.getByLabelText('Delay'), { target: { value: '10ms' } });
  fireEvent.change(screen.getByLabelText('MTU'), { target: { value: '1400' } });
  expect(screen.getByText(/10ms, 2ms, MTU 1400/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Add link' }));
  expect(onSubmit.mock.calls[1][0]).toMatchObject({ delay: '10ms', jitter: '2ms', mtu: 1400 });
});

test('a node that wires its links only at start is said to be recreated', () => {
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={() => {}} onSubmit={() => {}} />);
  expect(screen.getByText(/vy wires its links only when it starts/)).toBeInTheDocument();
  expect(screen.queryByText(/r1 wires its links/)).not.toBeInTheDocument();
});

test('an interface in use or a bad address keeps the button off, and a cluster without kinds has no Kind', () => {
  render(<AddLinkDialog ends={ends} kinds={null} onCancel={() => {}} onSubmit={() => {}} />);
  expect(screen.queryByLabelText('Kind')).not.toBeInTheDocument();
  fireEvent.change(screen.getAllByLabelText('Interface')[0], { target: { value: 'eth1' } });
  expect(screen.getByText('eth1 is already in use on this node.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Add link' })).toBeDisabled();
  fireEvent.change(screen.getAllByLabelText('Interface')[0], { target: { value: 'eth3' } });
  fireEvent.change(screen.getAllByLabelText('Addresses')[1], { target: { value: '10.9.0.2' } });
  expect(screen.getByRole('button', { name: 'Add link' })).toBeDisabled();
  fireEvent.change(screen.getAllByLabelText('Addresses')[1], { target: { value: '10.9.0.2/30' } });
  expect(screen.getByRole('button', { name: 'Add link' })).toBeEnabled();
});

test('Esc and Cancel close it', () => {
  const onCancel = jest.fn();
  render(<AddLinkDialog ends={ends} kinds={kinds} onCancel={onCancel} onSubmit={() => {}} />);
  fireEvent.keyDown(window, { key: 'Escape' });
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(onCancel).toHaveBeenCalledTimes(2);
});
