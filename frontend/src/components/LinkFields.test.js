import { useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import LinkFields from './LinkFields';
import { linkForm, linkProblems, linkSpec } from './linkForm';

const ends = [
  { pod: 'r1-0', label: 'r1', used: new Set(['eth0', 'eth1']) },
  { pod: 'r2-0', label: 'r2', used: new Set(['eth0']) },
];
const kinds = [
  { name: 'serial', label: 'Serial', rate: '1544kbit', stroke: 'serial' },
  { name: 'radio', label: 'Radio', stroke: 'wireless' },
];

// The form with its problems, and the link it says as a topology takes it.
let link;
const Form = ({ kinds }) => {
  const [form, setForm] = useState(linkForm('eth2', 'eth1'));
  const problems = linkProblems(form, ends);
  link = problems.any
    ? null
    : linkSpec({ pod: 'r1-0', ...form.ends[0] }, { pod: 'r2-0', ...form.ends[1] }, form);
  return (
    <LinkFields ends={ends} form={form} problems={problems} onChange={setForm} kinds={kinds} />
  );
};
const write = (label, value, i = 0) =>
  fireEvent.change(screen.getAllByLabelText(label)[i], { target: { value } });

test('what is written is the link', () => {
  render(<Form kinds={kinds} />);
  write('Addresses', '10.9.0.1/30, fd00:9::1/64');
  write('Addresses', '10.9.0.2/30', 1);
  write('Kind', 'serial');
  write('Name', 'WAN');
  expect(link).toEqual({
    node: 'r1-0',
    localIntf: 'eth2',
    peerNode: 'r2-0',
    peerIntf: 'eth1',
    localIp: ['10.9.0.1/30', 'fd00:9::1/64'],
    peerIp: '10.9.0.2/30',
    kind: 'serial',
    name: 'WAN',
  });
});

test('an interface in use and a bad address are said by their field', () => {
  render(<Form kinds={kinds} />);
  write('Interface', 'eth1');
  expect(screen.getByText('eth1 is already in use on this node.')).toBeInTheDocument();
  write('Interface', 'eth3');
  write('Addresses', '10.9.0.2', 1);
  expect(screen.getByText('10.9.0.2 needs its prefix, as 10.0.0.1/30.')).toBeInTheDocument();
  expect(link).toBeNull();
  write('Addresses', '10.9.0.2/30', 1);
  expect(link).not.toBeNull();
});

test('ends with no family in common are said', () => {
  render(<Form kinds={kinds} />);
  write('Addresses', '10.9.0.1/30');
  write('Addresses', 'fd00:9::2/64', 1);
  expect(screen.getByText('The two ends share no address family.')).toBeInTheDocument();
});

test('the shaping and MTU stay folded, with what is set in the fold', () => {
  render(<Form kinds={kinds} />);
  expect(screen.getByText('Shaping and MTU').closest('details')).not.toHaveAttribute('open');
  expect(link).not.toHaveProperty('delay');
  write('Jitter', '2ms');
  expect(screen.getByText('Jitter: Only with a delay.')).toBeInTheDocument();
  write('Delay', '10ms');
  write('MTU', '1400');
  expect(screen.getByText(/10ms, 2ms, MTU 1400/)).toBeInTheDocument();
  expect(link).toMatchObject({ delay: '10ms', jitter: '2ms', mtu: 1400 });
});

test('a cluster without kinds has no Kind', () => {
  render(<Form kinds={null} />);
  expect(screen.queryByLabelText('Kind')).not.toBeInTheDocument();
});
