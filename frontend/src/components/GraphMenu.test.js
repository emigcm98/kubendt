import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import ContextMenu from './ContextMenu';
import EdgeContextMenu from './EdgeContextMenu';

const noop = () => {};

const nodeMenu = (fullInfo, extra = {}) =>
  render(
    <ContextMenu
      x={10}
      y={10}
      node={{ label: 'router1-0', type: 'router', fullInfo }}
      onClose={noop}
      onOpenInfoPanel={noop}
      onOpenShell={noop}
      onOpenLogs={noop}
      onRestartPod={noop}
      onStartTrace={noop}
      onStartIperf={noop}
      onStartTC={noop}
      {...extra}
    />
  );

const labels = () =>
  Array.from(document.querySelectorAll('.graph-context-menu-item')).map((el) =>
    el.textContent.trim()
  );

const ALL_TOOLS = ['trace', 'iperf'];
const SH = { mode: 'sh', label: 'pod shell (sh)' };
const VTYSH = { mode: 'vtysh', label: 'vtysh console' };
const SERIAL = { mode: 'serial', label: 'serial console (attach)' };
const TOOLBOX = { mode: 'toolbox', label: 'network tools (toolbox)' };

test('an FRR router groups its shells and tools', () => {
  nodeMenu({ driver: 'FRRRouterDriver', l3capable: true, tools: ALL_TOOLS, shells: [SH, VTYSH] });
  expect(labels()).toEqual(['Open info panel', 'View logs', 'Shell', 'Tools', 'Restart pod']);
  fireEvent.mouseEnter(screen.getByText('Shell'));
  expect(labels()).toContain('vtysh console');
  expect(labels()).toContain('pod shell (sh)');
  expect(labels()).not.toContain('serial console (attach)');
  fireEvent.mouseEnter(screen.getByText('Tools'));
  expect(labels()).toContain('Traceroute from here');
  expect(labels()).toContain('Throughput test from here');
  expect(labels()).toContain('Traffic control');
  expect(labels()).not.toContain('vtysh console');
});

test('a node, an external network and a link open the editor, or say why not now', () => {
  const onEdit = jest.fn();
  const note = 'Close the open windows to edit the lab';
  const press = () => fireEvent.click(screen.getByText('Edit'));

  const node = nodeMenu({ shells: [SH] }, { onEdit });
  expect(labels().slice(-2)).toEqual(['Restart pod', 'Edit']);
  press();
  node.unmount();

  const external = render(
    <ContextMenu
      x={10}
      y={10}
      node={{ label: 'internet', type: 'external' }}
      onClose={noop}
      onOpenInfoPanel={noop}
      onEdit={onEdit}
    />
  );
  expect(labels()).toEqual(['Open info panel', 'Edit']);
  press();
  external.unmount();

  const edge = { source: 'a-0', target: 'b-0', data: { localIntf: 'eth1', peerIntf: 'eth1' } };
  const link = render(
    <EdgeContextMenu
      x={10}
      y={10}
      edge={edge}
      onClose={noop}
      onOpenInfoPanel={noop}
      onEdit={onEdit}
    />
  );
  expect(labels()).toEqual(['Open info panel', 'Edit']);
  press();
  link.unmount();
  expect(onEdit).toHaveBeenCalledTimes(3);

  nodeMenu({ shells: [SH] }, { onEdit, editNote: note });
  press();
  expect(onEdit).toHaveBeenCalledTimes(3);
  expect(screen.getByTitle(note)).toBeInTheDocument();
});

test('a node whose driver lacks a tool shows it dimmed with the reason', () => {
  const onStartIperf = jest.fn();
  nodeMenu(
    {
      driver: 'VyOSRouterDriver',
      l3capable: true,
      runtime: 'qemu',
      tools: ['trace'],
      shells: [SH, SERIAL],
    },
    { onStartIperf }
  );
  fireEvent.mouseEnter(screen.getByText('Shell'));
  expect(labels()).toContain('serial console (attach)');
  fireEvent.mouseEnter(screen.getByText('Tools'));
  const trace = screen.getByText('Traceroute from here').closest('.graph-context-menu-item');
  expect(trace.className).not.toContain('graph-context-menu-item-disabled');
  const entry = screen.getByText('Throughput test from here').closest('.graph-context-menu-item');
  expect(entry.className).toContain('graph-context-menu-item-disabled');
  expect(entry.title).toBe('VyOSRouterDriver does not provide it on this node');
  expect(entry.querySelector('.graph-context-menu-warn')).not.toBeNull();
  fireEvent.click(entry);
  expect(onStartIperf).not.toHaveBeenCalled();
});

test('a group with one entry collapses into it', () => {
  nodeMenu({ driver: 'HostDriver', l3capable: false, shells: [SH] });
  expect(labels()).toEqual([
    'Open info panel',
    'View logs',
    'Open pod shell (sh)',
    'Traffic control',
    'Restart pod',
  ]);
});

test('the toolbox shell goes with the tools and the node keeps its own shells', () => {
  const onOpenShell = jest.fn();
  nodeMenu(
    { driver: 'HostDriver', l3capable: true, tools: ALL_TOOLS, shells: [SH, TOOLBOX] },
    { onOpenShell }
  );
  expect(labels()).toContain('Open pod shell (sh)');
  expect(labels()).not.toContain('Shell');
  fireEvent.mouseEnter(screen.getByText('Tools'));
  fireEvent.click(screen.getByText('Network tools shell'));
  expect(onOpenShell).toHaveBeenCalledWith('toolbox');
});

test('a node without a toolbox shell has no entry for it', () => {
  nodeMenu({ driver: 'VyOSRouterDriver', l3capable: true, tools: ALL_TOOLS, shells: [SH, SERIAL] });
  fireEvent.mouseEnter(screen.getByText('Tools'));
  expect(labels()).not.toContain('Network tools shell');
});

test('a submenu entry runs its action and closes the menu', () => {
  const onOpenShell = jest.fn();
  const onClose = jest.fn();
  nodeMenu(
    { driver: 'FRRRouterDriver', l3capable: true, tools: ALL_TOOLS, shells: [SH, VTYSH] },
    { onOpenShell, onClose }
  );
  fireEvent.mouseEnter(screen.getByText('Shell'));
  fireEvent.click(screen.getByText('vtysh console'));
  expect(onOpenShell).toHaveBeenCalledWith('vtysh');
  expect(onClose).toHaveBeenCalled();
});

test('a node offers the capture per interface, in link order', () => {
  const onStartCapture = jest.fn();
  nodeMenu(
    { driver: 'FRRRouterDriver', l3capable: true, tools: ALL_TOOLS, shells: [SH] },
    { onStartCapture, interfaces: ['eth2', 'eth1'] }
  );
  expect(labels()).toEqual([
    'Open info panel',
    'View logs',
    'Open pod shell (sh)',
    'Tools',
    'Capture',
    'Restart pod',
  ]);
  fireEvent.mouseEnter(screen.getByText('Capture'));
  expect(labels().slice(-2)).toEqual(['on eth2', 'on eth1']);
  fireEvent.click(screen.getByText('on eth1'));
  expect(onStartCapture).toHaveBeenCalledWith('eth1');
});

test('a node with one link collapses the capture into it, one without none', () => {
  nodeMenu(
    { driver: 'HostDriver', l3capable: false, shells: [SH] },
    {
      onStartCapture: noop,
      interfaces: ['eth1'],
    }
  );
  expect(labels()).toContain('Capture on eth1');
  document.body.innerHTML = '';
  nodeMenu(
    { driver: 'HostDriver', l3capable: false, shells: [SH] },
    {
      onStartCapture: noop,
      interfaces: [],
    }
  );
  expect(labels()).not.toContain('Capture');
});

test('an external node keeps only the panel and the delete entries', () => {
  render(
    <ContextMenu
      x={0}
      y={0}
      node={{ label: 'external', type: 'external', fullInfo: {} }}
      onClose={noop}
      onOpenInfoPanel={noop}
      onOpenShell={noop}
      onOpenLogs={noop}
      onRestartPod={noop}
      onStartTC={noop}
    />
  );
  expect(labels()).toEqual(['Open info panel']);
});

test('a link groups capture and traffic control per end', () => {
  render(
    <EdgeContextMenu
      x={0}
      y={0}
      edge={{
        source: 'router1-0',
        target: 'host-0',
        data: { localIntf: 'eth1', peerIntf: 'eth1' },
      }}
      sourceLabel="router1-0"
      targetLabel="host-0"
      onClose={noop}
      onOpenInfoPanel={noop}
      onCaptureSource={noop}
      onCaptureTarget={noop}
      onTCSource={noop}
      onTCTarget={noop}
      onTCLink={noop}
      onIperfSourceToTarget={noop}
      onIperfTargetToSource={noop}
    />
  );
  expect(labels()).toEqual(['Open info panel', 'Capture', 'Traffic control', 'Throughput test']);
  fireEvent.mouseEnter(screen.getByText('Traffic control'));
  expect(labels()).toContain('on router1-0:eth1');
  expect(labels()).toContain('on host-0:eth1');
  expect(labels()).toContain('on both ends');
  fireEvent.mouseEnter(screen.getByText('Throughput test'));
  expect(labels()).toContain('router1-0 to host-0');
  expect(labels()).toContain('host-0 to router1-0');
});

test('a link to the external network collapses capture into its one end', () => {
  render(
    <EdgeContextMenu
      x={0}
      y={0}
      edge={{ source: 'router1-0', target: 'external', data: { localIntf: 'eth2', peerIntf: '?' } }}
      sourceLabel="router1-0"
      targetLabel="external"
      onClose={noop}
      onOpenInfoPanel={noop}
      onCaptureSource={noop}
      onTCSource={noop}
    />
  );
  expect(labels()).toEqual([
    'Open info panel',
    'Capture on router1-0:eth2',
    'Traffic control on router1-0:eth2',
  ]);
});
