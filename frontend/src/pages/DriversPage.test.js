import { render, screen, fireEvent } from '@testing-library/react';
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

const drivers = [
  {
    name: 'LinuxRouterDriver',
    type: 'router',
    executor: 'kubectl',
    isDefault: true,
    tools: ['trace'],
    knownImages: [],
    shells: [{ mode: 'sh', label: 'pod shell (sh)' }],
    aliases: [],
    capabilities: [
      {
        id: 'L3Capable',
        family: interfaces,
        label: 'Level 3: IP addressing',
        description: 'Addresses and routes.',
        methods: [
          {
            name: 'set_ip',
            label: 'Set an address',
            params: [{ name: 'iface', type: 'iface', required: true }],
            undo: 'remove_ip',
          },
          {
            name: 'remove_ip',
            label: 'Remove an address',
            params: [{ name: 'iface', type: 'iface', required: true }],
            is_undo: true,
          },
        ],
        inspections: [
          {
            id: 'routes',
            label: 'Routing table',
            columns: [{ name: 'dst', label: 'Destination' }],
          },
        ],
      },
    ],
  },
  {
    name: 'FRRRouterDriver',
    type: 'router',
    executor: 'kubectl',
    isDefault: false,
    tools: [],
    knownImages: ['quay.io/frrouting/frr:10.7.1'],
    imageSource: { built: 'deploy/custom_images/frr', terms: 'Somebody’s software.' },
    shells: [{ mode: 'vtysh', label: 'vtysh console' }],
    aliases: ['OldFRRDriver'],
    capabilities: [
      {
        id: 'BGPCapable',
        family: routing,
        label: 'BGP Routing',
        description: '',
        methods: [
          {
            name: 'bgp_set_router',
            label: 'Run BGP in an AS',
            params: [],
            example: { params: { as: 65001 }, commands: ['vtysh -c "router bgp 65001"'] },
          },
        ],
        inspections: [],
      },
      {
        id: 'custom',
        family: platform,
        label: 'Custom',
        description: '',
        methods: [],
        inspections: [],
        universal: true,
      },
    ],
  },
];

describe('DriversPage', () => {
  beforeEach(() => {
    mockNavigate.mockReset();
    jest
      .spyOn(global, 'fetch')
      .mockResolvedValue({ ok: true, json: async () => ({ drivers, families }) });
  });
  afterEach(() => jest.restoreAllMocks());

  test('opens on the driver of the route and lists what it offers', async () => {
    mockParams = { driver: 'FRRRouterDriver' };
    render(<DriversPage />);
    expect(await screen.findByRole('heading', { name: 'FRRRouterDriver' })).toBeInTheDocument();
    expect(screen.getByText('bgp_set_router')).toBeInTheDocument();
    expect(screen.getByText('vtysh console')).toBeInTheDocument();
    expect(screen.getByText(/also answers to OldFRRDriver/)).toBeInTheDocument();
    // A driver whose image each site builds says from where, and whose it is.
    expect(screen.getByText('Built on site').nextSibling).toHaveTextContent(
      'From deploy/custom_images/frr, no registry carries it. Somebody’s software.'
    );
    expect(screen.getByRole('heading', { name: 'Routing protocols 1' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'On every node' })).toBeInTheDocument();
  });

  test('an action says which one takes it back, and an undo says nothing', async () => {
    mockParams = { driver: 'LinuxRouterDriver' };
    render(<DriversPage />);
    const row = (await screen.findByText('Set an address')).closest('tr');
    expect(row).toHaveTextContent('undone by remove_ip');
    expect(screen.getByText('Remove an address').closest('tr')).not.toHaveTextContent('undone by');
  });

  test('the commands of an action unfold on demand', async () => {
    mockParams = { driver: 'FRRRouterDriver' };
    render(<DriversPage />);
    await screen.findByRole('heading', { name: 'FRRRouterDriver' });
    expect(screen.queryByText(/router bgp 65001/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Show commands' }));
    expect(screen.getByText(/router bgp 65001/)).toBeInTheDocument();
    expect(screen.getByText(/with as=65001/)).toBeInTheDocument();
  });

  test('without a driver in the route it opens the first one, and a click navigates', async () => {
    mockParams = {};
    render(<DriversPage />);
    expect(await screen.findByRole('heading', { name: 'LinuxRouterDriver' })).toBeInTheDocument();
    expect(screen.getByText('Routing table')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /FRRRouterDriver/ }));
    expect(mockNavigate).toHaveBeenCalledWith('/drivers/FRRRouterDriver');
  });

  test('a capability card leads to its page, and the switch to the capabilities', async () => {
    mockParams = { driver: 'FRRRouterDriver' };
    render(<DriversPage />);
    await screen.findByRole('heading', { name: 'FRRRouterDriver' });
    expect(screen.getByRole('link', { name: 'BGP Routing' })).toHaveAttribute(
      'href',
      '/drivers/capabilities/BGPCapable'
    );
    expect(screen.getByRole('tab', { name: 'Drivers' })).toHaveAttribute('aria-selected', 'true');
    fireEvent.click(screen.getByRole('tab', { name: 'Capabilities' }));
    expect(mockNavigate).toHaveBeenCalledWith('/drivers/capabilities');
  });

  test('says when the route names no driver', async () => {
    mockParams = { driver: 'NoSuchDriver' };
    render(<DriversPage />);
    expect(await screen.findByText(/No driver named/)).toBeInTheDocument();
  });
});
