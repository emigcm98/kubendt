import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import LinkInfoPanel from './LinkInfoPanel';
import { useCounters } from './counters';
import { endFaults } from './linkpanel/ends';

jest.mock('./counters', () => ({
  useCounters: jest.fn(() => null),
  CountersRows: () => null,
}));

const KINDS = {
  supported: true,
  kinds: [
    { name: 'ethernet', label: 'Ethernet', rate: '10mbit', stroke: 'solid' },
    { name: 'serial', label: 'Serial', rate: '1544kbit', stroke: 'serial' },
    { name: 'radio', label: 'Radio', stroke: 'wireless' },
  ],
};
const nodes = [
  { id: 'a-0', data: { type: 'host', label: 'a' } },
  { id: 'b-0', data: { type: 'host', label: 'b' } },
  { id: 'External Network', data: { type: 'external', label: 'External Network' } },
];
const link = (kind, target = 'b-0') => ({
  id: 'a-0-b-0-0',
  source: 'a-0',
  target,
  data: { localIntf: 'eth1', peerIntf: 'eth1', uid: 7, kind },
});
const panel = (props) => (
  <LinkInfoPanel
    namespace="lab"
    nodes={nodes}
    onClosePanel={() => {}}
    linkKinds={KINDS}
    {...props}
  />
);

// The panel reads its link when it shows and when the link changes: both are
// let to finish.
const show = async (props) => {
  let view;
  await act(async () => {
    view = render(panel(props));
  });
  return view;
};
const showAgain = (view, props) =>
  act(async () => {
    view.rerender(panel(props));
  });

// What the backend answers for the link: each end's interface, and the
// daemon's report of the link when a test gives one.
const serve = (links = []) => {
  global.fetch = jest.fn((url) => {
    const pod = /\/pods\/ips\/lab\/([^?]+)/.exec(String(url))?.[1];
    const body = pod
      ? {
          interfaces: [
            {
              interface: 'eth1',
              state: 'up',
              mac: '02:00:00:00:00:01',
              mtu: 1450,
              addresses: pod === 'a-0' ? '10.0.0.1/24' : '10.0.0.2/24',
            },
          ],
        }
      : { links };
    return Promise.resolve({ ok: true, json: () => Promise.resolve(body) });
  });
};

beforeEach(() => {
  sessionStorage.clear();
  useCounters.mockClear();
  serve();
});

test('the kind is plain text where it cannot be changed', async () => {
  // no handler: the account may not edit the lab
  const view = await show({ link: link('serial') });
  expect(screen.getByText('Serial, 1.544 Mbit/s')).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).toBeNull();
  // the cluster takes no kinds
  await showAgain(view, {
    link: link('radio'),
    onSetKind: jest.fn(),
    linkKinds: { ...KINDS, supported: false },
  });
  expect(screen.getByText('Radio')).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).toBeNull();
  // an uplink takes none: a link without a kind says what it carries
  await showAgain(view, { link: link(null, 'External Network'), onSetKind: jest.fn() });
  expect(screen.getByText('Default, cluster speed')).toBeInTheDocument();
  expect(screen.queryByRole('combobox')).toBeNull();
});

test('a kind picked shows while it is on its way and stays once the link has it', async () => {
  let settle;
  const onSetKind = jest.fn(
    () =>
      new Promise((resolve) => {
        settle = resolve;
      })
  );
  const view = await show({ link: link('serial'), onSetKind });
  const select = screen.getByRole('combobox');
  expect(select.value).toBe('serial');
  expect([...select.options].map((o) => o.textContent)).toEqual([
    'Default, cluster speed',
    'Ethernet, 10 Mbit/s',
    'Serial, 1.544 Mbit/s',
    'Radio',
  ]);

  fireEvent.change(select, { target: { value: 'ethernet' } });
  expect(onSetKind).toHaveBeenCalledWith(expect.objectContaining({ id: 'a-0-b-0-0' }), 'ethernet');
  expect(select.value).toBe('ethernet');
  // Busy, not disabled: a select disabled from its own change can hold the next click.
  expect(select.disabled).toBe(false);
  expect(select.getAttribute('aria-busy')).toBe('true');
  // A second pick meanwhile is ignored.
  fireEvent.change(select, { target: { value: 'radio' } });
  expect(onSetKind).toHaveBeenCalledTimes(1);
  expect(select.value).toBe('ethernet');

  await act(async () => settle({ warnings: ['a-0:eth1 asks 500mbit, the link carries 10mbit'] }));
  expect(select.getAttribute('aria-busy')).toBe('false');
  expect(select.value).toBe('ethernet');
  expect(screen.getByText(/asks 500mbit/)).toBeInTheDocument();

  // A refresh that predates the change brings the old kind: the pick stays.
  await showAgain(view, { link: link('serial'), onSetKind });
  expect(screen.getByRole('combobox').value).toBe('ethernet');
  // The graph's refresh brings the link with its new kind.
  await showAgain(view, { link: link('ethernet'), onSetKind });
  expect(screen.getByRole('combobox').value).toBe('ethernet');
  // And a later change made elsewhere shows.
  await showAgain(view, { link: link('radio'), onSetKind });
  expect(screen.getByRole('combobox').value).toBe('radio');
});

test('a change the backend refuses goes back and says why', async () => {
  const onSetKind = jest.fn(() => Promise.resolve({ error: 'link kinds need KubeNDT Meshnet' }));
  await show({ link: link('serial'), onSetKind });
  const select = screen.getByRole('combobox');
  await act(async () => {
    fireEvent.change(select, { target: { value: 'radio' } });
  });
  expect(select.value).toBe('serial');
  expect(screen.getByText('link kinds need KubeNDT Meshnet')).toBeInTheDocument();
});

test('the summary has a row per end with its state, its address and its two actions', async () => {
  const onStartCapture = jest.fn();
  const onStartTC = jest.fn();
  await show({ link: link('serial'), onStartCapture, onStartTC });
  expect(screen.getByText('10.0.0.1/24')).toBeInTheDocument();
  expect(screen.getByText('10.0.0.2/24')).toBeInTheDocument();
  expect(screen.getAllByText('UP')).toHaveLength(2);
  expect(screen.getByText('shared ✓')).toBeInTheDocument();
  // the blocks of the ends, with the MAC, are the other tab's
  expect(screen.queryByText('MAC')).toBeNull();
  fireEvent.click(screen.getByLabelText('Capture packets on a-0:eth1'));
  fireEvent.click(screen.getByLabelText('Traffic control on b-0:eth1'));
  expect(onStartCapture).toHaveBeenCalledWith('a-0', 'eth1');
  expect(onStartTC).toHaveBeenCalledWith('b-0', 'eth1');
});

test('an uplink end has no actions', async () => {
  await show({
    link: link(null, 'External Network'),
    onStartCapture: jest.fn(),
    onStartTC: jest.fn(),
  });
  expect(screen.getByText('External uplink')).toBeInTheDocument();
  expect(screen.getAllByRole('button', { name: /Capture packets on/ })).toHaveLength(1);
});

test('the interfaces tab shows both ends, and counters are read only there', async () => {
  const active = () => useCounters.mock.calls.at(-1)[2];
  const view = await show({ link: link('serial') });
  expect(active()).toBe(false);
  await act(async () => {
    fireEvent.click(screen.getByText('Interfaces'));
  });
  expect(active()).toBe(true);
  expect(screen.getAllByText('MAC')).toHaveLength(2);
  expect(screen.getAllByText('02:00:00:00:00:01')).toHaveLength(2);
  expect(screen.queryByText('Path:')).toBeNull();
  // The tab is remembered for the next link opened in the namespace.
  view.unmount();
  await show({ link: link('serial') });
  expect(screen.getAllByText('MAC')).toHaveLength(2);
  await act(async () => {
    fireEvent.click(screen.getByText('Summary'));
  });
  expect(active()).toBe(false);
  expect(screen.getByText('Path:')).toBeInTheDocument();
});

test('what is wrong with an end shows on the summary and in its block', async () => {
  serve([
    {
      uid: 7,
      node: 'a-0',
      peerNode: 'b-0',
      nodeState: 'up',
      peerState: 'failed',
      nodeKindRate: '1544kbit',
      peerError: 'the interface is not in the pod',
      nodeShaping: { qdisc: 'netem', delay: '20ms' },
    },
  ]);
  await show({ link: link('serial') });
  // b-0 failed, with the daemon's reason and without the speed of the kind
  // the link's state is said plainly, as in its block, and what is wrong in red
  expect(screen.getByText('link failed')).not.toHaveClass('link-end-fault-bad');
  expect(screen.getByText('speed not applied')).toHaveClass('link-end-fault-bad');
  expect(screen.getByText('the interface is not in the pod')).toHaveClass('link-end-fault-bad');
  // a-0 carries the speed and a shaping, said in a word here
  expect(screen.getByText('10.0.0.1/24 · shaped')).toBeInTheDocument();
  await act(async () => {
    fireEvent.click(screen.getByText('Interfaces'));
  });
  expect(screen.getByText('delay 20ms')).toBeInTheDocument();
  expect(screen.getByText('failed')).toBeInTheDocument();
  expect(screen.getByText('not applied')).toBeInTheDocument();
  expect(screen.getByText('the interface is not in the pod')).toBeInTheDocument();
});

test('the faults of an end, from what the daemon reports', () => {
  expect(endFaults(undefined, '1544kbit')).toEqual([]);
  expect(endFaults({}, '1544kbit')).toEqual([]);
  expect(endFaults({ state: 'up', kindRate: '1544kbit' }, '1544kbit')).toEqual([]);
  // no kind, no speed to hold
  expect(endFaults({ state: 'up' }, '')).toEqual([]);
  expect(endFaults({ state: 'up', kindRate: '10mbit' }, '1544kbit').map((f) => f.text)).toEqual([
    '10 Mbit/s',
  ]);
  expect(
    endFaults({ state: 'off', error: 'no netns' }, '').map(
      (f) => `${f.key} ${f.text}${f.bad ? ' (bad)' : ''}`
    )
  ).toEqual(['link off', 'error no netns (bad)']);
});

test('the summary has the same lines on every link, a dash where one has nothing', async () => {
  const labels = () =>
    [...document.querySelectorAll('.pod-line .pod-label')].map((l) => l.textContent).join(' ');
  const all = 'Path: Type: Realization: Kind: Declared: UID: Subnet:';
  // a link with everything to say
  const full = link('serial');
  full.data = { ...full.data, realization: 'vxlan', attributes: { mtu: 1400 } };
  const view = await show({ link: full });
  expect(labels()).toBe(all);
  expect(screen.getByText('VXLAN tunnel')).toBeInTheDocument();
  expect(screen.getByText('mtu 1400')).toBeInTheDocument();
  // an uplink without a uid, a kind, a realization or a subnet to compare
  const bare = link(null, 'External Network');
  bare.data = { localIntf: 'eth1', peerIntf: 'ens18' };
  await showAgain(view, { link: bare });
  expect(labels()).toBe(all);
  expect(screen.getAllByText('—')).toHaveLength(4);
  expect(document.querySelectorAll('.link-end-row')).toHaveLength(2);
});
