import { changesLine, changesOf, effectsOf } from './changes';
import { startOf } from './draft';

const start = startOf(
  {
    nodes: [
      { name: 'r1', image: 'x' },
      { name: 'h', image: 'x', replicas: 2 },
    ],
    links: [],
    layout: { positions: { 'r1-0': { x: 0, y: 0 } } },
  },
  []
);
const link = (node, localIntf, peerNode, peerIntf, more) => ({
  node,
  localIntf,
  peerNode,
  peerIntf,
  ...more,
});

test('each kind of change is named, a node once with all that changes in it', () => {
  const changes = changesOf(
    {
      add: {
        nodes: [{ name: 'r3', image: 'x' }],
        links: [
          link('r3', 'eth1', 'external', 'ens18', { peerLabel: 'campus' }),
          link('h-0', 'eth1', 'r1', 'eth1', { localIp: '10.0.0.9/24' }),
        ],
        annotations: [{ id: 'a' }],
      },
      delete: {
        nodes: ['r2'],
        links: [link('r1-0', 'eth1', 'h', 'eth1'), link('r1', 'eth2', 'h-1', 'eth1')],
        annotations: ['b'],
      },
      update: {
        nodes: [{ name: 'h', image: 'y', env: {} }],
        links: [link('r1', 'eth3', 'h-1', 'eth3', { mtu: 1400, name: 'wan' })],
      },
      scale: [{ name: 'h', replicas: 3 }],
      positions: { 'r1-0': { x: 1, y: 1 }, 'h-2': { x: 2, y: 2 } },
    },
    start
  );
  expect(Object.fromEntries(changes.map((c) => [c.what, c.items]))).toEqual({
    'New nodes': ['r3'],
    'Deleted nodes': ['r2'],
    'Changed nodes': ['h (image, variables, 2 to 3 replicas)'],
    'New links': ['r3:eth1 - campus:ens18'],
    'Deleted links': ['r1:eth2 - h-1:eth1'],
    // Another address on the same two interfaces, whichever end each starts at.
    'Links made again': ['h-0:eth1 - r1:eth1'],
    'Changed links': ['r1:eth3 - h-1:eth3 (name, MTU)'],
    Drawing: ['1 moved node and 2 annotations'],
  });
  expect(changesLine(changes)).toBe('3 nodes and 4 links change.');
});

test('one change is told as one, and a drawing touches nothing', () => {
  expect(changesLine(changesOf({ delete: { nodes: ['r1'] } }, start))).toBe('1 node changes.');
  const moved = changesOf({ positions: { 'r1-0': { x: 5, y: 5 } } }, start);
  expect(moved).toEqual([{ what: 'Drawing', items: ['1 moved node'] }]);
  expect(changesLine(moved)).toBe('Only the drawing changes.');
  // A place saved for the first time is no move.
  expect(changesOf({ positions: { 'h-0': { x: 5, y: 5 } } }, start)).toEqual([]);
});

test('the pods that start again go by why, and the ones that lose something are told', () => {
  const pods = [
    { pod: 'a-0', change: 'recreated', why: 'the node changes: image, env' },
    {
      pod: 'a-1',
      change: 'recreated',
      why: 'the node changes: image, env',
      forgets: ['x on eth1'],
    },
    { pod: 'b-0', change: 'recreated', why: 'a link of it goes' },
    { pod: 'c-0', change: 'kept', forgets: ['y on eth2'] },
    { pod: 'd-0', change: 'deleted', forgets: ['z'] },
    { pod: 'e-0', change: 'created' },
  ];
  expect(effectsOf(pods)).toEqual({
    again: [
      { why: 'the node changes: image, variables', pods: ['a-0', 'a-1'] },
      { why: 'a link of it goes', pods: ['b-0'] },
    ],
    lost: [pods[1], pods[3]],
  });
});
