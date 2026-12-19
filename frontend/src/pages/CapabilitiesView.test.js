import { render, screen, fireEvent, within } from '@testing-library/react';
import DriversPage from './DriversPage';

// CRA's jest cannot resolve react-router 7's package exports, so the hooks
// are stubbed: the route param and the navigation the page asks for.
const mockNavigate = jest.fn();
let mockParams = {};
jest.mock('react-router-dom', () => ({
  useNavigate: () => mockNavigate,
  useParams: () => mockParams,
}));

const families = [
  { id: 'interfaces', label: 'Interfaces and addressing' },
  { id: 'routing', label: 'Routing protocols' },
  { id: 'platform', label: 'On every node' },
];
const [interfaces, routing, platform] = families;

const setIP = (commands) => ({
  name: 'set_ip',
  label: 'Add IP address',
  params: [
    { name: 'iface', type: 'iface', required: true },
    { name: 'cidr', type: 'cidr', required: true },
  ],
  ...(commands ? { example: { params: { iface: 'eth1', cidr: '10.0.0.1/24' }, commands } } : {}),
});

const routes = { id: 'routes', label: 'Routing table', columns: [{ name: 'dst', label: 'To' }] };
const ifaces = { id: 'interfaces', label: 'Interfaces', columns: [{ name: 'if', label: 'Name' }] };

const l3 = (commands, inspections) => ({
  id: 'L3Capable',
  family: interfaces,
  label: 'Level 3: IP addressing',
  description: 'Addresses and routes.',
  methods: [setIP(commands)],
  inspections,
});

const bgp = (commands) => ({
  id: 'BGPCapable',
  family: routing,
  label: 'BGP Routing',
  description: 'One BGP process per router.',
  methods: [
    {
      name: 'bgp_set_router',
      label: 'Run BGP in an AS',
      params: [],
      example: { params: { as: 65001 }, commands },
    },
  ],
  inspections: [],
});

const custom = {
  id: 'custom',
  family: platform,
  label: 'Custom command',
  description: 'A command run as given.',
  methods: [
    {
      name: 'custom',
      label: 'Run a command',
      params: [{ name: 'command', type: 'text', required: true }],
      example: { params: { command: 'uptime' }, commands: ['uptime'] },
    },
  ],
  inspections: [],
  universal: true,
};

const drivers = [
  {
    name: 'LinuxRouterDriver',
    type: 'router',
    isDefault: true,
    capabilities: [l3(['ip addr replace 10.0.0.1/24 dev eth1'], [routes, ifaces]), custom],
  },
  {
    name: 'FRRRouterDriver',
    type: 'router',
    capabilities: [
      l3(['ip addr replace 10.0.0.1/24 dev eth1'], [routes, ifaces]),
      bgp(['vtysh -c "router bgp 65001"']),
      custom,
    ],
  },
  {
    name: 'VyOSRouterDriver',
    type: 'router',
    capabilities: [
      l3(['set interfaces ethernet eth1 address 10.0.0.1/24'], [ifaces]),
      bgp(['set protocols bgp system-as 65001']),
      custom,
    ],
  },
  {
    name: 'LinuxSwitchDriver',
    type: 'switch',
    isDefault: true,
    capabilities: [l3(null, [ifaces]), custom],
  },
];

const open = async (capability) => {
  mockParams = capability ? { capability } : {};
  render(<DriversPage view="capabilities" />);
  await screen.findByRole('button', { name: 'All capabilities' });
};

describe('the catalog by capability', () => {
  beforeEach(() => {
    mockNavigate.mockReset();
    jest
      .spyOn(global, 'fetch')
      .mockResolvedValue({ ok: true, json: async () => ({ drivers, families }) });
  });
  afterEach(() => jest.restoreAllMocks());

  test('opens on the matrix: who implements what, each mark a way to the driver', async () => {
    await open();
    expect(screen.getByRole('heading', { name: 'Capabilities' })).toBeInTheDocument();
    const table = screen.getByRole('table');
    expect(within(table).getAllByRole('columnheader', { name: /Driver$/ })).toHaveLength(4);
    const mark = within(table).getByRole('link', { name: 'BGP Routing on FRRRouterDriver' });
    expect(mark).toHaveAttribute('href', '/drivers/FRRRouterDriver#BGPCapable');
    expect(
      within(table).queryByRole('link', { name: 'BGP Routing on LinuxRouterDriver' })
    ).toBeNull();
    expect(within(table).getByText('every node')).toBeInTheDocument();
    fireEvent.click(within(table).getByRole('link', { name: 'BGP Routing' }));
    expect(mockNavigate).toHaveBeenCalledWith('/drivers/capabilities/BGPCapable');
  });

  test('a mark names its driver on hover, lights its column and still navigates', async () => {
    await open();
    const table = screen.getByRole('table');
    const mark = within(table).getByRole('link', { name: 'BGP Routing on VyOSRouterDriver' });
    const head = within(table).getByRole('columnheader', { name: 'VyOSRouterDriver' });
    expect(mark).not.toHaveAttribute('title');
    // jsdom measures nothing, and the tooltip places itself from what it measures.
    jest
      .spyOn(Element.prototype, 'getBoundingClientRect')
      .mockReturnValue({ top: 200, bottom: 220, left: 300, right: 360, width: 60, height: 20 });

    fireEvent.mouseOver(mark);
    fireEvent.mouseEnter(mark);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('BGP Routing on VyOSRouterDriver');
    expect(head).toHaveClass('caps-matrix-over');
    expect(mark.closest('td')).toHaveClass('caps-matrix-over');
    expect(within(table).getByRole('columnheader', { name: 'FRRRouterDriver' })).not.toHaveClass(
      'caps-matrix-over'
    );

    fireEvent.click(mark);
    expect(mockNavigate).toHaveBeenCalledWith('/drivers/VyOSRouterDriver#BGPCapable');
    expect(screen.queryByRole('tooltip')).toBeNull();

    fireEvent.mouseOver(within(table).getByRole('link', { name: 'BGP Routing' }));
    expect(head).not.toHaveClass('caps-matrix-over');
  });

  test('the list and the matrix group capabilities by family, and a click navigates', async () => {
    await open();
    expect(screen.getAllByText('Interfaces and addressing')).toHaveLength(2);
    expect(screen.getAllByText('Routing protocols')).toHaveLength(2);
    expect(screen.getAllByText('On every node')).toHaveLength(2);
    fireEvent.click(screen.getByRole('button', { name: 'Level 3: IP addressing' }));
    expect(mockNavigate).toHaveBeenCalledWith('/drivers/capabilities/L3Capable');
    fireEvent.click(screen.getByRole('tab', { name: 'Drivers' }));
    expect(mockNavigate).toHaveBeenCalledWith('/drivers');
  });

  test('a capability compares its drivers: one block for the same commands', async () => {
    await open('L3Capable');
    expect(screen.getByRole('heading', { name: 'Level 3: IP addressing' })).toBeInTheDocument();
    expect(screen.getByText('Addresses and routes.')).toBeInTheDocument();
    expect(screen.getByText(/with iface=eth1/)).toBeInTheDocument();

    const shared = screen.getByText('ip addr replace 10.0.0.1/24 dev eth1').closest('.caps-block');
    expect(within(shared).getByRole('link', { name: 'LinuxRouterDriver' })).toBeInTheDocument();
    expect(within(shared).getByRole('link', { name: 'FRRRouterDriver' })).toHaveAttribute(
      'href',
      '/drivers/FRRRouterDriver#L3Capable'
    );
    expect(within(shared).queryByRole('link', { name: 'VyOSRouterDriver' })).toBeNull();
    expect(screen.getAllByText('ip addr replace 10.0.0.1/24 dev eth1')).toHaveLength(1);
    expect(
      screen.getByText('set interfaces ethernet eth1 address 10.0.0.1/24')
    ).toBeInTheDocument();

    const bare = screen.getByText(/No sample commands for/);
    expect(within(bare).getByRole('link', { name: 'LinuxSwitchDriver' })).toBeInTheDocument();
  });

  test('a read says which drivers offer it when not all do', async () => {
    await open('L3Capable');
    const row = (label) => screen.getByRole('cell', { name: label }).closest('tr');
    expect(within(row('Interfaces')).getByText('all of them')).toBeInTheDocument();
    const partial = within(row('Routing table'));
    expect(partial.getByRole('link', { name: 'FRRRouterDriver' })).toBeInTheDocument();
    expect(partial.queryByRole('link', { name: 'VyOSRouterDriver' })).toBeNull();
  });

  test('the commands fold away', async () => {
    await open('BGPCapable');
    expect(screen.getByText('set protocols bgp system-as 65001')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Hide commands' }));
    expect(screen.queryByText('set protocols bgp system-as 65001')).not.toBeInTheDocument();
    expect(screen.getByText('bgp_set_router')).toBeInTheDocument();
  });

  test('what the platform runs on any node names no driver', async () => {
    await open('custom');
    expect(screen.getByText('on every node')).toBeInTheDocument();
    expect(screen.getByText('uptime')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'FRRRouterDriver' })).toBeNull();
  });

  test('an action only some drivers have says which', async () => {
    const extra = { name: 'bgp_set_timers', label: 'Set timers', params: [] };
    const more = drivers.map((d) =>
      d.name === 'FRRRouterDriver'
        ? {
            ...d,
            capabilities: d.capabilities.map((c) =>
              c.id === 'BGPCapable' ? { ...c, methods: [...c.methods, extra] } : c
            ),
          }
        : d
    );
    global.fetch.mockResolvedValue({ ok: true, json: async () => ({ drivers: more }) });
    await open('BGPCapable');
    const only = screen.getByText(/only on/);
    expect(within(only).getByRole('link', { name: 'FRRRouterDriver' })).toBeInTheDocument();
    expect(screen.getAllByText(/only on/)).toHaveLength(1);
  });

  test('says when the route names no capability', async () => {
    await open('NoSuchCapable');
    expect(screen.getByText(/No capability named/)).toBeInTheDocument();
  });
});
