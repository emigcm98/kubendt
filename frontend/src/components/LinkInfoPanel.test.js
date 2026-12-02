import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import LinkInfoPanel from './LinkInfoPanel';

jest.mock('./counters', () => ({
  useCounters: () => null,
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

beforeEach(() => {
  global.fetch = jest.fn(() => Promise.resolve({ ok: true, json: () => Promise.resolve({}) }));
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
  // an uplink takes none, and a link without one has no line
  await showAgain(view, { link: link(null, 'External Network'), onSetKind: jest.fn() });
  expect(screen.queryByText('Kind:')).toBeNull();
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
    'None',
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
