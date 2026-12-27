import {
  addressList,
  addressProblem,
  ifaceProblem,
  linkSpec,
  nextInterface,
  pairCheck,
  sameSubnet,
  shapingProblems,
  usedInterfaces,
  validCidr,
} from './addLink';

const edges = [
  { source: 'r1-0', target: 'r2-0', data: { localIntf: 'eth1', peerIntf: 'eth1' } },
  { source: 'h-0', target: 'r1-0', data: { localIntf: 'eth1', peerIntf: 'eth3' } },
];

test("a pod's interfaces in use come from its links and its own report", () => {
  const used = usedInterfaces('r1-0', edges, { 'r1-0': { interfaces: { eth0: {}, eth5: {} } } });
  expect([...used].sort()).toEqual(['eth0', 'eth1', 'eth3', 'eth5']);
  expect(nextInterface(used)).toBe('eth2');
  expect(nextInterface(new Set())).toBe('eth1');
});

test('a node whose driver names its interfaces its own way is proposed and checked that way', () => {
  const xrd = {
    pattern: '^Gi0-0-0-(0|[1-9]\\d{0,2})$',
    patternHuman: 'Gi0-0-0-N',
    template: 'Gi0-0-0-%d',
  };
  expect(nextInterface(new Set(['eth0']), xrd)).toBe('Gi0-0-0-0');
  expect(nextInterface(new Set(['eth0', 'Gi0-0-0-0', 'Gi0-0-0-1']), xrd)).toBe('Gi0-0-0-2');
  expect(ifaceProblem('Gi0-0-0-7', new Set(), xrd)).toBe('');
  expect(ifaceProblem('eth1', new Set(), xrd)).toMatch(/Gi0-0-0-N/);
  // A name typed the router's own way is told the driver's form.
  expect(ifaceProblem('Gi0/0/0/3', new Set(), xrd)).toMatch(/Gi0-0-0-N/);
  // A driver that only narrows ethN keeps the platform's proposal.
  const vyos = { pattern: '^eth\\d+$', patternHuman: 'ethN', reserved: ['eth0'] };
  expect(nextInterface(new Set(['eth1']), vyos)).toBe('eth2');
  expect(ifaceProblem('eth0.5', new Set(), vyos)).toMatch(/ethN/);
});

test('a node with a last interface is proposed none past it', () => {
  const exos = {
    pattern: '^port([1-9]|1[0-2])$',
    patternHuman: 'port1 to port12',
    template: 'port%d',
    first: 1,
  };
  expect(nextInterface(new Set(['port1']), exos)).toBe('port2');
  expect(ifaceProblem('port13', new Set(), exos)).toMatch(/port1 to port12/);
  expect(ifaceProblem('port3', new Set(), exos)).toBe('');
  const full = new Set(Array.from({ length: 12 }, (_, i) => `port${i + 1}`));
  expect(nextInterface(full, exos)).toBe('');
  expect(ifaceProblem('', full, exos)).toMatch(/in use/);
  expect(ifaceProblem('', new Set(), exos)).toMatch(/Name its interface/);
});

test('each end is checked as the backend would', () => {
  const used = new Set(['eth1']);
  expect(ifaceProblem('eth2', used)).toBe('');
  expect(ifaceProblem('', used)).toMatch(/interface/);
  expect(ifaceProblem('eth0', used)).toMatch(/pod's own/);
  expect(ifaceProblem('dum0', used)).toMatch(/loopback/);
  expect(ifaceProblem('dummy0', used)).toBe('');
  expect(ifaceProblem('eth1', used)).toMatch(/in use/);
  expect(ifaceProblem('a-very-long-interface', used)).toMatch(/15/);
  expect(addressProblem('')).toBe('');
  expect(addressProblem('10.0.0.1/30')).toBe('');
  expect(addressProblem('10.0.0.1/30, fd00::1/64')).toBe('');
  expect(addressProblem('10.0.0.1/30, 10.0.1.1')).toMatch(/10\.0\.1\.1 needs its prefix/);
  expect(addressProblem('10.0.0.1/30 10.0.0.1/30')).toMatch(/twice/);
});

test('addresses and their subnets', () => {
  expect(addressList(' 10.0.0.1/30,fd00::1/64  10.1.0.1/24 ')).toEqual([
    '10.0.0.1/30',
    'fd00::1/64',
    '10.1.0.1/24',
  ]);
  expect(validCidr('10.0.0.1/30')).toBe(true);
  expect(validCidr('10.0.0.300/30')).toBe(false);
  expect(validCidr('fd00:1::2/64')).toBe(true);
  expect(validCidr('fd00:1::2')).toBe(false);
  expect(sameSubnet('10.0.0.1/30', '10.0.0.2/30')).toBe(true);
  expect(sameSubnet('10.0.0.1/30', '10.0.0.5/30')).toBe(false);
  expect(sameSubnet('fd00::1/64', '10.0.0.2/30')).toBeNull();
});

test('the two ends together', () => {
  expect(pairCheck('10.0.0.1/30', '')).toEqual({ problem: '', apart: false });
  expect(pairCheck('10.0.0.1/30', '10.0.0.2/30')).toEqual({ problem: '', apart: false });
  expect(pairCheck('10.0.0.1/30', '10.0.0.5/30')).toEqual({ problem: '', apart: true });
  expect(pairCheck('10.0.0.1/30, fd00::1/64', 'fd00::2/64').apart).toBe(false);
  expect(pairCheck('10.0.0.1/30', 'fd00::2/64').problem).toMatch(/no address family/);
  expect(pairCheck('10.0.0.1/30', '10.0.0.1/30').problem).toMatch(/on both ends/);
});

test("the link's shaping and MTU, with the backend's ranges", () => {
  expect(shapingProblems({}, [])).toEqual({});
  expect(
    shapingProblems(
      { delay: '10ms', jitter: '2ms', loss: '0.5%', bandwidth: '50mbit', mtu: '1400' },
      []
    )
  ).toEqual({});
  expect(shapingProblems({ delay: '2s', jitter: '500us', loss: '1' }, [])).toEqual({});
  expect(
    Object.keys(shapingProblems({ delay: '61s', loss: '120%', bandwidth: 'fast' }, []))
  ).toEqual(['delay', 'loss', 'bandwidth']);
  expect(shapingProblems({ jitter: '2ms' }, []).jitter).toMatch(/with a delay/);
  expect(shapingProblems({ mtu: '60' }, []).mtu).toMatch(/whole number/);
  expect(shapingProblems({ mtu: '1200' }, ['10.0.0.1/30']).mtu).toBeUndefined();
  expect(shapingProblems({ mtu: '1200' }, ['10.0.0.1/30', 'fd00::1/64']).mtu).toMatch(/1280/);
});

test('the link a modify adds', () => {
  const a = { pod: 'r1-0', iface: 'eth2', address: '10.9.0.1/30' };
  const b = { pod: 'h-0', iface: 'eth2', address: '' };
  expect(linkSpec(a, b, {})).toEqual({
    node: 'r1-0',
    localIntf: 'eth2',
    peerNode: 'h-0',
    peerIntf: 'eth2',
    localIp: '10.9.0.1/30',
    peerIp: '',
  });
  expect(linkSpec(a, b, { kind: 'serial', name: 'WAN' })).toMatchObject({
    kind: 'serial',
    name: 'WAN',
  });
  const dual = linkSpec({ ...a, address: '10.9.0.1/30, fd00:9::1/64' }, b, {});
  expect(dual.localIp).toEqual(['10.9.0.1/30', 'fd00:9::1/64']);
  const shaped = linkSpec(a, b, { shaping: { delay: ' 10ms', loss: '', mtu: '1400' } });
  expect(shaped).toMatchObject({ delay: '10ms', mtu: 1400 });
  expect(shaped).not.toHaveProperty('loss');
});
