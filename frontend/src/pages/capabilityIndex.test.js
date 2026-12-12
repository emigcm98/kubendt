import { capabilityIndex, groupCapabilities, groupDrivers, sampleText } from './capabilityIndex';

const setIP = (commands) => ({
  name: 'set_ip',
  label: 'Add IP address',
  params: [{ name: 'iface', type: 'iface', required: true }],
  ...(commands ? { example: { params: { iface: 'eth1', cidr: '10.0.0.1/24' }, commands } } : {}),
});

const l3 = (commands, inspections = []) => ({
  id: 'L3Capable',
  label: 'Level 3: IP addressing',
  description: 'Addresses and routes.',
  methods: [setIP(commands)],
  inspections,
});

const routes = { id: 'routes', label: 'Routing table', columns: [{ name: 'dst', label: 'To' }] };
const custom = { id: 'custom', label: 'Custom command', methods: [], universal: true };
const bgp = { id: 'BGPCapable', label: 'BGP Routing', methods: [], inspections: [] };
const vlan = { id: 'VLANCapable', label: 'VLANs', methods: [], inspections: [] };

const drivers = [
  { name: 'VyOSRouterDriver', type: 'router', capabilities: [l3(['set address']), bgp, custom] },
  { name: 'LinuxSwitchDriver', type: 'switch', isDefault: true, capabilities: [l3(null), vlan] },
  { name: 'HostDriver', type: 'host', isDefault: true, capabilities: [l3(['ip addr']), custom] },
  {
    name: 'LinuxRouterDriver',
    type: 'router',
    isDefault: true,
    capabilities: [l3(['ip addr'], [routes]), custom],
  },
  { name: 'FRRRouterDriver', type: 'router', capabilities: [l3(['ip addr'], [routes]), bgp] },
];

describe('groupDrivers', () => {
  test('by type as a lab is read, the default of each type first', () => {
    expect(groupDrivers(drivers).map((g) => [g.type, g.drivers.map((d) => d.name)])).toEqual([
      ['router', ['LinuxRouterDriver', 'FRRRouterDriver', 'VyOSRouterDriver']],
      ['switch', ['LinuxSwitchDriver']],
      ['host', ['HostDriver']],
    ]);
    expect(groupDrivers(null)).toEqual([]);
  });
});

describe('capabilityIndex', () => {
  const caps = capabilityIndex(drivers);
  const byId = (id) => caps.find((c) => c.id === id);

  test('one entry per capability, with its drivers in the order of the list', () => {
    expect(caps.map((c) => c.id).sort()).toEqual([
      'BGPCapable',
      'L3Capable',
      'VLANCapable',
      'custom',
    ]);
    expect(byId('L3Capable').drivers.map((d) => d.name)).toEqual([
      'LinuxRouterDriver',
      'FRRRouterDriver',
      'VyOSRouterDriver',
      'LinuxSwitchDriver',
      'HostDriver',
    ]);
    expect(byId('custom').universal).toBe(true);
  });

  test('drivers that run the same commands share a block, one without a sample is set apart', () => {
    const [action] = byId('L3Capable').actions;
    expect(action.name).toBe('set_ip');
    expect(action.sample).toEqual({ iface: 'eth1', cidr: '10.0.0.1/24' });
    expect(action.blocks.map((b) => [b.drivers, b.commands])).toEqual([
      [['LinuxRouterDriver', 'FRRRouterDriver', 'HostDriver'], ['ip addr']],
      [['VyOSRouterDriver'], ['set address']],
    ]);
    expect(action.bare).toEqual(['LinuxSwitchDriver']);
    expect(action.drivers).toHaveLength(5);
  });

  test('a read names the drivers that offer it', () => {
    expect(byId('L3Capable').reads).toEqual([
      {
        id: 'routes',
        label: 'Routing table',
        columns: routes.columns,
        drivers: ['LinuxRouterDriver', 'FRRRouterDriver'],
      },
    ]);
  });
});

describe('groupCapabilities', () => {
  test('by the node types that implement them, the widest first, the platform last', () => {
    const groups = groupCapabilities(capabilityIndex(drivers));
    expect(groups.map((g) => [g.title, g.capabilities.map((c) => c.id)])).toEqual([
      ['Routers, switches and hosts', ['L3Capable']],
      ['Routers', ['BGPCapable']],
      ['Switches', ['VLANCapable']],
      ['On every node', ['custom']],
    ]);
  });

  test('a group of two types reads as a pair, and its capabilities go by label', () => {
    const pair = (id, label) => ({
      id,
      label,
      universal: false,
      drivers: [{ type: 'switch' }, { type: 'router' }],
    });
    const [group] = groupCapabilities([pair('b', 'VLANs'), pair('a', 'Spanning tree')]);
    expect(group.title).toBe('Routers and switches');
    expect(group.capabilities.map((c) => c.id)).toEqual(['a', 'b']);
  });
});

test('sampleText writes the parameters as a request carries them', () => {
  expect(sampleText({ iface: 'eth1', permit: ['10.0.0.0/8'], tc: { delay: '5ms' } })).toBe(
    'iface=eth1  permit=["10.0.0.0/8"]  tc={"delay":"5ms"}'
  );
  expect(sampleText(undefined)).toBe('');
});
