import { actionLabel, groupsOf, namesOf, removedOf, standingOf, textOf } from './rows';

const driver = {
  name: 'FRRRouterDriver',
  capabilities: [
    {
      id: 'L3Capable',
      label: 'Level 3: IP addressing',
      methods: [
        { name: 'set_ip', label: 'Add IP address' },
        { name: 'remove_ip', label: 'Remove IP address' },
      ],
    },
    {
      id: 'ISISCapable',
      label: 'IS-IS Routing',
      methods: [
        { name: 'isis_set_router', label: 'Run IS-IS' },
        { name: 'isis_add_interface', label: 'Add interface' },
        { name: 'isis_set_metric' },
      ],
    },
  ],
};
const row = (id, type, action = {}, more = {}) => ({
  id,
  pod_name: 'r1-0',
  action_type: type,
  action: { type, ...action },
  ...more,
});
const rows = [
  row(1, 'set_ip', { iface: 'eth2', cidr: '10.0.2.1/24' }, { undo: { type: 'remove_ip' } }),
  row(2, 'isis_set_router', { net: '49.0001.0000.00' }, { undo: { type: 'x' }, takes: [3, 4] }),
  row(3, 'isis_add_interface', { iface: 'eth2' }, { undo: { type: 'x' }, takes: [4] }),
  row(4, 'isis_set_metric', { iface: 'eth2', cost: 20 }, { undo: { type: 'x' } }),
  row(5, 'set_mac', { iface: 'eth1', mac: '02:00:00:00:00:01' }),
];

test('an action is said by what it names, a number with what it is', () => {
  expect(namesOf(rows[0].action)).toBe('eth2 · 10.0.2.1/24');
  expect(namesOf(rows[3].action)).toBe('eth2 · cost 20');
  expect(namesOf({ type: 'ospf_add_network', cidr: '10.0.1.0/24', ospf_area: '0' })).toBe(
    '10.0.1.0/24 · ospf area 0'
  );
  expect(
    namesOf({ type: 'add_qdisc', iface: 'eth1', tcparams: { qdisc: 'netem', delay: '10ms' } })
  ).toBe('eth1 · qdisc netem, delay 10ms');
  expect(
    namesOf({
      type: 'x',
      passive: true,
      bfd: false,
      peers: ['a', 'b'],
      empty: '',
      none: null,
      options: {},
    })
  ).toBe('passive · no bfd · peers a b');
  expect(namesOf({ type: 'remove_default_route' })).toBe('');
  expect(namesOf()).toBe('');
});

test('it is called as its driver calls it, by its type where the driver has no name', () => {
  expect(actionLabel(rows[0], driver)).toBe('Add IP address');
  expect(actionLabel(rows[3], driver)).toBe('isis_set_metric');
  expect(actionLabel(rows[4], driver)).toBe('set_mac');
  expect(actionLabel(rows[0], null)).toBe('set_ip');
  expect(actionLabel({ action: { type: 'set_ip' } }, driver)).toBe('Add IP address');
  expect(textOf(rows[1], driver)).toBe('Run IS-IS 49.0001.0000.00');
  expect(textOf(row(9, 'isis_set_router'), driver)).toBe('Run IS-IS');
  expect(groupsOf(rows, driver).map((g) => [g.label, g.entries.length])).toEqual([
    ['Level 3: IP addressing', 1],
    ['IS-IS Routing', 3],
    ['Other', 1],
  ]);
});

const standing = (marks, plan) => Object.fromEntries(standingOf('r1-0', rows, marks, plan));

test('until the plan comes a row says by itself what goes with it', () => {
  expect(standing([], null)).toEqual({});
  expect(standing([{ pod: 'h1-0', id: 1 }], null)).toEqual({});
  expect(standing([{ pod: 'r1-0', id: 2 }], null)).toEqual({
    2: { asked: true, restart: false, reason: '' },
    3: { asked: false, by: 2 },
    4: { asked: false, by: 2 },
  });
  // What nothing undoes starts its pod again, and so does a row asked that way.
  expect(standing([{ pod: 'r1-0', id: 5 }], null)[5].restart).toBe(true);
  expect(standing([{ pod: 'r1-0', id: 1, restart: true }], null)[1].restart).toBe(true);
  // One asked that another takes stays as asked.
  expect(
    standing(
      [
        { pod: 'r1-0', id: 2 },
        { pod: 'r1-0', id: 3 },
      ],
      null
    )
  ).toMatchObject({ 2: { asked: true }, 3: { asked: true }, 4: { asked: false, by: 2 } });
});

test('the plan is the last word, while it is the plan of what is marked', () => {
  const marks = [
    { pod: 'r1-0', id: 2 },
    { pod: 'r1-0', id: 3 },
    { pod: 'r1-0', id: 1 },
  ];
  const plan = {
    rows: [
      { id: 3, pod: 'r1-0', action: 'isis_add_interface', undo: {} },
      { id: 2, pod: 'r1-0', action: 'isis_set_router', undo: {} },
      { id: 1, pod: 'r1-0', action: 'set_ip', restart: true, reason: 'its undo is refused' },
      { id: 1, pod: 'h1-0', action: 'set_ip', undo: {} },
    ],
    takes: [
      { id: 4, pod: 'r1-0', action: 'isis_set_metric', by: 3 },
      { id: 4, pod: 'h1-0', action: 'x', by: 1 },
    ],
  };
  expect(standing(marks, plan)).toEqual({
    1: { asked: true, restart: true, reason: 'its undo is refused' },
    2: { asked: true, restart: false, reason: '' },
    3: { asked: true, restart: false, reason: '' },
    4: { asked: false, by: 3 },
  });
  // A row asked that goes with another says which.
  const withIt = {
    rows: [
      { id: 2, pod: 'r1-0' },
      { id: 3, pod: 'r1-0', with: 2 },
    ],
    takes: [],
  };
  expect(standing(marks.slice(0, 2), withIt)[3]).toMatchObject({ asked: true, by: 2 });

  // A plan of other marks is not it yet: one more row asked, or one fewer.
  expect(standing([...marks, { pod: 'r1-0', id: 5 }], plan)[5]).toMatchObject({ restart: true });
  expect(standing([...marks, { pod: 'r1-0', id: 5 }], plan)[1].restart).toBe(false);
  const fewer = standing([marks[2]], plan);
  expect(fewer).toEqual({ 1: { asked: true, restart: true, reason: 'its undo is refused' } });
});

test('what a plan takes away is told pod by pod, the rows asked before what goes with them', () => {
  const all = [...rows, { ...row(7, 'set_mac', { iface: 'eth1' }), pod_name: 'h2-0' }];
  const plan = {
    rows: [
      { id: 7, pod: 'h2-0', action: 'set_mac', restart: true },
      { id: 2, pod: 'r1-0', action: 'isis_set_router' },
      { id: 99, pod: 'r1-0', action: 'gone_since' },
    ],
    takes: [
      { id: 3, pod: 'r1-0', action: 'isis_add_interface', by: 2 },
      { id: 4, pod: 'r1-0', action: 'isis_set_metric', by: 98 },
    ],
  };
  const called = (pod) => pod.replace(/-0$/, '');
  expect(removedOf(plan, all, (pod) => (pod === 'r1-0' ? driver : null), called)).toEqual([
    'h2: set_mac eth1, with a restart',
    'r1: Run IS-IS 49.0001.0000.00',
    'r1: gone_since',
    'r1: Add interface eth2, with Run IS-IS',
    'r1: isis_set_metric eth2 · cost 20, with another',
  ]);
  expect(removedOf(null, all, () => driver, called)).toEqual([]);
});
