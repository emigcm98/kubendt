import { render, screen, waitFor } from '@testing-library/react';
import K8sNodeInfoPanel from './K8sNodeInfoPanel';

const node = {
  name: 'k8s-worker1',
  roles: ['worker'],
  status: 'Ready',
  pod_cidr: '10.244.1.0/24',
  pod_cidrs: ['10.244.1.0/24', 'fd00:10:244:1::/64'],
  capacity: { pods: 110 },
  allocatable: { pods: 110 },
  cpu_percentage: 0,
  memory_percentage: 0,
  pods: 11,
  pod_ranges: [
    { cidr: '10.244.1.0/24', addresses: 254, used: 8 },
    { cidr: 'fd00:10:244:1::/64', used: 8 },
  ],
};

const show = async (data) => {
  jest.spyOn(global, 'fetch').mockResolvedValue({ ok: true, json: async () => data });
  render(<K8sNodeInfoPanel nodeName={data.name} onClose={() => {}} />);
  await waitFor(() => expect(screen.getByText('Usage')).toBeInTheDocument());
};

afterEach(() => {
  global.fetch.mockRestore();
});

test("the usage says the node's pods and its pod addresses against their limits", async () => {
  await show(node);
  const pods = screen.getByText('Pods', { selector: '.kni-usage > span' }).closest('.kni-usage');
  expect(pods).toHaveTextContent('11 / 110');
  expect(pods).toHaveTextContent('10.0%');
  // one row for the IPv4 range, none for the IPv6 one, which never runs out
  const ips = screen.getAllByText('IPs');
  expect(ips).toHaveLength(1);
  expect(ips[0].closest('.kni-usage')).toHaveTextContent('8 / 254');
  expect(ips[0].closest('.kni-usage')).toHaveAttribute(
    'title',
    "Addresses of 10.244.1.0/24 held by this node's pods"
  );
});

test('a node whose pods could not be counted shows neither row', async () => {
  await show({ ...node, pods: undefined, pod_ranges: undefined });
  expect(screen.queryByText('IPs')).not.toBeInTheDocument();
  expect(screen.queryByText('Pods', { selector: '.kni-usage > span' })).not.toBeInTheDocument();
});
