import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import StatePage, { formatAge, formatSize } from './StatePage';
import { AuthContext } from '../auth/AuthContext';

// CRA's jest cannot resolve react-router 7's package exports, so the hooks
// are stubbed: the route param and the navigation the page asks for.
const mockNavigate = jest.fn();
let mockParams = {};
jest.mock('react-router-dom', () => ({
  useNavigate: () => mockNavigate,
  useParams: () => mockParams,
}));

const cluster = {
  namespaces: [
    {
      name: 'lab',
      role: 'lab',
      objects: [
        {
          kind: 'Namespace',
          name: 'lab',
          role: 'namespace',
          detail: 'lab',
          size: 400,
          resource_version: '1',
        },
        {
          kind: 'StatefulSet',
          name: 'r1',
          namespace: 'lab',
          role: 'node',
          node: 'r1',
          detail: 'router FRRRouterDriver, 1 replica',
          size: 2100,
          created_at: '2026-11-20T07:00:00Z',
          resource_version: '2',
          labels: { 'kubendt/type': 'router' },
        },
        {
          kind: 'ConfigMap',
          name: 'kubendt-internal-history-r1-0',
          namespace: 'lab',
          role: 'history',
          node: 'r1',
          detail: 'r1-0, 2 operations',
          size: 900,
          resource_version: '3',
        },
      ],
    },
    {
      name: 'kubendt-system',
      role: 'system',
      objects: [
        {
          kind: 'Namespace',
          name: 'kubendt-system',
          role: 'namespace',
          detail: "the platform's own",
          size: 300,
          resource_version: '4',
        },
        {
          kind: 'Secret',
          name: 'kubendt-user-admin',
          namespace: 'kubendt-system',
          role: 'user',
          detail: 'admin, password hash',
          size: 500,
          resource_version: '5',
        },
      ],
    },
  ],
};

const objectDoc = {
  namespace: 'lab',
  kind: 'statefulset',
  name: 'r1',
  object: { kind: 'StatefulSet' },
  yaml: 'apiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: r1\n',
};

describe('StatePage', () => {
  beforeEach(() => {
    mockNavigate.mockReset();
    jest.spyOn(global, 'fetch').mockImplementation(async (url) => {
      if (String(url).endsWith('/state')) return { ok: true, json: async () => cluster };
      if (String(url).endsWith('/state/lab')) {
        return {
          ok: true,
          json: async () => ({
            namespace: 'lab',
            role: 'lab',
            objects: cluster.namespaces[0].objects,
          }),
        };
      }
      return { ok: true, json: async () => objectDoc };
    });
  });

  afterEach(() => {
    global.fetch.mockRestore();
  });

  test('the cluster view lists every namespace and what each object is', async () => {
    mockParams = {};
    render(<StatePage />);
    expect(await screen.findByText('kubendt-internal-history-r1-0')).toBeInTheDocument();
    expect(screen.getByText('5 objects')).toBeInTheDocument();
    expect(screen.getByText('router FRRRouterDriver, 1 replica')).toBeInTheDocument();
    expect(screen.getAllByText('History').length).toBeGreaterThan(0);
    expect(screen.getByText('system')).toBeInTheDocument();

    // Picking the system namespace narrows the table.
    fireEvent.click(screen.getByRole('button', { name: /kubendt-system/ }));
    expect(screen.getByText('2 objects')).toBeInTheDocument();
    expect(screen.queryByText('r1')).not.toBeInTheDocument();
    expect(screen.getByText('admin, password hash')).toBeInTheDocument();
  });

  test('the toolbar says what the objects on show weigh together', async () => {
    mockParams = {};
    render(<StatePage />);
    await screen.findByText('5 objects');
    expect(screen.getByText('4.2 kB')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /kubendt-system/ }));
    expect(screen.getByText('800 B')).toBeInTheDocument();
  });

  test("a namespace picked in the cluster's view does not filter another namespace's", async () => {
    mockParams = {};
    const { rerender } = render(<StatePage />);
    await screen.findByText('5 objects');
    fireEvent.click(screen.getByRole('button', { name: /kubendt-system/ }));
    expect(screen.getByText('2 objects')).toBeInTheDocument();
    // The browser's Back, to the view of the lab: the same component under another address.
    mockParams = { namespace: 'lab' };
    rerender(<StatePage />);
    expect(await screen.findByText('3 objects')).toBeInTheDocument();
    expect(screen.getByText('router FRRRouterDriver, 1 replica')).toBeInTheDocument();
  });

  test("the cluster's listing answering late does not land on a namespace's view", async () => {
    let answerCluster;
    global.fetch.mockImplementation((url) => {
      if (String(url).endsWith('/state')) {
        return new Promise((resolve) => {
          answerCluster = () => resolve({ ok: true, json: async () => cluster });
        });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({
          namespace: 'lab',
          role: 'lab',
          objects: cluster.namespaces[0].objects,
        }),
      });
    });
    mockParams = {};
    const { rerender } = render(<StatePage />);
    await waitFor(() => expect(answerCluster).toBeDefined());
    mockParams = { namespace: 'lab' };
    rerender(<StatePage />);
    expect(await screen.findByText('3 objects')).toBeInTheDocument();
    answerCluster();
    await new Promise((r) => setTimeout(r, 30));
    expect(screen.getByText('3 objects')).toBeInTheDocument();
    expect(screen.queryByText('admin, password hash')).not.toBeInTheDocument();
  });

  test('a row opens the object as YAML', async () => {
    mockParams = {};
    render(<StatePage />);
    fireEvent.click(await screen.findByText('router FRRRouterDriver, 1 replica'));
    expect(await screen.findByText(/kind: StatefulSet/)).toBeInTheDocument();
    expect(global.fetch).toHaveBeenCalledWith(
      expect.stringMatching(/\/state\/lab\/statefulset\/r1$/)
    );
    expect(screen.getByText('kubendt/type=router')).toBeInTheDocument();
  });

  test('the namespace view reads one namespace and filters by search', async () => {
    mockParams = { namespace: 'lab' };
    render(<StatePage />);
    expect(await screen.findByText('State of lab')).toBeInTheDocument();
    expect(global.fetch).toHaveBeenCalledWith(expect.stringMatching(/\/state\/lab$/));
    expect(await screen.findByText('3 objects')).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Filter the objects'), { target: { value: 'history' } });
    expect(screen.getByText('1 object')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Topology' }));
    expect(mockNavigate).toHaveBeenCalledWith('/lab');
  });

  const withOrphan = () => {
    const objects = [
      ...cluster.namespaces[0].objects,
      {
        kind: 'Topology',
        name: 'old-0',
        namespace: 'lab',
        role: 'topology',
        node: 'old',
        detail: '1 link',
        size: 300,
        resource_version: '9',
        orphan: 'no node of the lab has the pod old-0',
      },
    ];
    const calls = [];
    global.fetch.mockImplementation(async (url, opts) => {
      calls.push(`${opts?.method || 'GET'} ${String(url).replace(/^.*\/state/, '/state')}`);
      if (opts?.method === 'DELETE') {
        objects.pop();
        return { ok: true, json: async () => ({ deleted: {} }) };
      }
      if (String(url).endsWith('/state/lab')) {
        return { ok: true, json: async () => ({ namespace: 'lab', role: 'lab', objects }) };
      }
      return { ok: true, json: async () => objectDoc };
    });
    return calls;
  };

  test('an orphan is marked, filtered and deleted by name', async () => {
    mockParams = { namespace: 'lab' };
    const calls = withOrphan();
    render(<StatePage />);
    expect(await screen.findByText('4 objects')).toBeInTheDocument();
    expect(screen.getByText('orphan')).toHaveAttribute(
      'title',
      'no node of the lab has the pod old-0'
    );
    fireEvent.click(screen.getByRole('button', { name: /Orphans/ }));
    expect(screen.getByText('1 object')).toBeInTheDocument();

    // An object that belongs has nothing to delete.
    fireEvent.click(screen.getByRole('button', { name: /Orphans/ }));
    fireEvent.click(screen.getByText('router FRRRouterDriver, 1 replica'));
    await screen.findByText(/kind: StatefulSet/);
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('old-0'));
    await screen.findByText(/kind: StatefulSet/);
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(screen.getByText("'old-0'")).toBeInTheDocument();
    expect(
      screen.getByText(/It is an orphan: no node of the lab has the pod old-0/)
    ).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: 'Delete' }).pop());
    expect(await screen.findByText('3 objects')).toBeInTheDocument();
    expect(calls).toContain('DELETE /state/lab/topology/old-0');
    // With the last orphan gone the filter goes too.
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /Orphans/ })).not.toBeInTheDocument()
    );
  });

  test('a delete the backend refuses says why and the object stops being an orphan', async () => {
    mockParams = { namespace: 'lab' };
    withOrphan();
    render(<StatePage />);
    fireEvent.click(await screen.findByText('old-0'));
    await screen.findByText(/kind: StatefulSet/);
    // Meanwhile a node took the pod: the row is no orphan any more.
    const mock = global.fetch.getMockImplementation();
    global.fetch.mockImplementation(async (url, opts) => {
      if (opts?.method === 'DELETE') {
        return {
          ok: false,
          status: 409,
          json: async () => ({ error: 'This object is not left over.' }),
        };
      }
      if (String(url).endsWith('/state/lab')) {
        const res = await mock(url, opts);
        const data = await res.json();
        const objects = data.objects.map((o) => ({ ...o, orphan: undefined }));
        return { ok: true, json: async () => ({ ...data, objects }) };
      }
      return mock(url, opts);
    });
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    fireEvent.click(screen.getAllByRole('button', { name: 'Delete' }).pop());
    expect(await screen.findByText('This object is not left over.')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    );
    expect(screen.queryByText(/^Orphan:/)).not.toBeInTheDocument();
    // the object stays open, in the table and in its panel
    expect(screen.getAllByText('old-0')).toHaveLength(2);
    await screen.findByText(/kind: StatefulSet/);
  });

  test("deleting an orphan is the owner account's alone", async () => {
    mockParams = { namespace: 'lab' };
    withOrphan();
    render(
      <AuthContext.Provider value={{ enabled: true, role: 'admin', isAdmin: true }}>
        <StatePage />
      </AuthContext.Provider>
    );
    fireEvent.click(await screen.findByText('old-0'));
    await screen.findByText(/kind: StatefulSet/);
    expect(screen.getByText(/The owner account can delete it/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
  });

  test('sizes and ages read as people do', () => {
    expect(formatSize(0)).toBe('0 B');
    expect(formatSize(900)).toBe('900 B');
    expect(formatSize(2100)).toBe('2.1 kB');
    expect(formatSize(1500000)).toBe('1.5 MB');
    const now = Date.parse('2026-11-20T10:00:00Z');
    expect(formatAge('2026-11-20T09:59:30Z', now)).toBe('30s');
    expect(formatAge('2026-11-20T08:00:00Z', now)).toBe('2h');
    expect(formatAge('2026-11-17T10:00:00Z', now)).toBe('3d');
    expect(formatAge('', now)).toBe('');
  });
});
