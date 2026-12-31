import {
  capabilityIndex,
  groupCapabilities,
  groupDrivers,
  paramTakes,
  sampleText,
} from './capabilityIndex';

const families = [
  { id: 'interfaces', label: 'Interfaces and addressing' },
  { id: 'switching', label: 'Switching' },
  { id: 'routing', label: 'Routing protocols' },
  { id: 'platform', label: 'On every node' },
];
const [interfaces, switching, routing, platform] = families;

const setIP = (commands) => ({
  name: 'set_ip',
  label: 'Add IP address',
  params: [{ name: 'iface', type: 'iface', required: true }],
  ...(commands ? { example: { params: { iface: 'eth1', cidr: '10.0.0.1/24' }, commands } } : {}),
});

const l3 = (commands, inspections = []) => ({
  id: 'L3Capable',
  family: interfaces,
  label: 'Level 3: IP addressing',
  description: 'Addresses and routes.',
  methods: [setIP(commands)],
  inspections,
});

const routes = { id: 'routes', label: 'Routing table', columns: [{ name: 'dst', label: 'To' }] };
const custom = {
  id: 'custom',
  family: platform,
  label: 'Custom command',
  methods: [],
  universal: true,
};
const bgp = {
  id: 'BGPCapable',
  family: routing,
  label: 'BGP Routing',
  methods: [],
  inspections: [],
};
const vlan = { id: 'VLANCapable', family: switching, label: 'VLANs', methods: [], inspections: [] };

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

  test('a driver with names of its own says its sample in its block', () => {
    const own = {
      ...setIP(['interface ethernet1']),
      example: { params: { iface: 'ethernet1', cidr: '10.0.0.1/24' }, commands: ['ethernet1'] },
    };
    const freertr = {
      name: 'FreeRtrRouterDriver',
      type: 'router',
      capabilities: [{ ...l3(null), methods: [own] }],
    };
    // It sorts before FRR, and still the sample most drivers share heads the action.
    const [action] = capabilityIndex([...drivers, freertr]).find(
      (c) => c.id === 'L3Capable'
    ).actions;
    expect(action.sample).toEqual({ iface: 'eth1', cidr: '10.0.0.1/24' });
    expect(action.blocks.map((b) => [b.drivers, b.ownSample])).toEqual([
      [['LinuxRouterDriver', 'FRRRouterDriver', 'HostDriver'], false],
      [['FreeRtrRouterDriver'], true],
      [['VyOSRouterDriver'], false],
    ]);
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
  test('by family in the order the API lists them, the empty ones left out', () => {
    const groups = groupCapabilities(capabilityIndex(drivers), [
      ...families,
      { id: 'tunnels', label: 'VPN and tunnels' },
    ]);
    expect(groups.map((g) => [g.title, g.capabilities.map((c) => c.id)])).toEqual([
      ['Interfaces and addressing', ['L3Capable']],
      ['Switching', ['VLANCapable']],
      ['Routing protocols', ['BGPCapable']],
      ['On every node', ['custom']],
    ]);
  });

  test('inside a family by label, and what names no family goes last', () => {
    const cap = (id, label, family) => ({ id, label, family });
    const [group, other] = groupCapabilities(
      [cap('b', 'VLANs', switching), cap('x', 'Unfiled'), cap('a', 'Spanning tree', switching)],
      families
    );
    expect(group.title).toBe('Switching');
    expect(group.capabilities.map((c) => c.id)).toEqual(['a', 'b']);
    expect([other.title, other.capabilities.map((c) => c.id)]).toEqual(['Other', ['x']]);
  });

  test('a family the list does not name still gets its group', () => {
    const groups = groupCapabilities(
      [{ id: 'w', label: 'WireGuard', family: { id: 'tunnels', label: 'VPN and tunnels' } }],
      []
    );
    expect(groups.map((g) => g.title)).toEqual(['VPN and tunnels']);
  });
});

test('sampleText writes the parameters as a request carries them', () => {
  expect(sampleText({ iface: 'eth1', permit: ['10.0.0.0/8'], tc: { delay: '5ms' } })).toBe(
    'iface=eth1  permit=["10.0.0.0/8"]  tc={"delay":"5ms"}'
  );
  expect(sampleText(undefined)).toBe('');
});

describe('paramTakes', () => {
  test('a kind alone, and whether it may be left out', () => {
    expect(paramTakes({ name: 'iface', type: 'iface', required: true })).toBe('iface');
    expect(paramTakes({ name: 'family', type: 'family', required: false })).toBe(
      'family, optional'
    );
  });

  test('a closed set, a range and the hint with it', () => {
    expect(
      paramTakes({ name: 'network_type', type: 'text', choices: ['broadcast', 'point-to-point'] })
    ).toBe('text, broadcast | point-to-point');
    expect(paramTakes({ name: 'priority', type: 'number', min: 0, max: 255 })).toBe(
      'number, 0 to 255'
    );
    expect(
      paramTakes({
        name: 'interval',
        type: 'number',
        required: false,
        min: 4,
        max: 1800,
        hint: 'seconds',
      })
    ).toBe('number, optional, 4 to 1800 (seconds)');
  });
});

test("a set only one driver gives is not told as every driver's", () => {
  const stp = (name, modes) => ({
    name,
    type: 'switch',
    capabilities: [
      {
        id: 'STPCapable',
        methods: [
          {
            name: 'stp_enable',
            params: [
              { name: 'bridge', type: 'text', required: true },
              { name: 'mode', type: 'text', choices: modes },
            ],
          },
          {
            name: 'stp_set_bridge_priority',
            params: [{ name: 'priority', type: 'number', min: 0, max: 65535 }],
          },
        ],
      },
    ],
  });
  const [cap] = capabilityIndex([stp('A', ['stp', 'rstp']), stp('B', ['rstp'])]);
  const params = Object.fromEntries(cap.actions.flatMap((a) => a.params.map((p) => [p.name, p])));
  expect(params.mode.choices).toBeUndefined();
  expect(params.priority).toMatchObject({ min: 0, max: 65535 });
});
