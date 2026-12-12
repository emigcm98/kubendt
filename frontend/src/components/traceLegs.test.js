import { edgeOfLeg, edgeShift, putHop } from './traceLegs';

// r1 and r2 joined by two cables, as generateEdges leaves them: the offsets
// of a pair are opposite, in the direction of each edge.
const edges = [
  { id: 'h1-r1-0', source: 'h1', target: 'r1', data: { localIntf: 'eth1', peerIntf: 'eth1' } },
  {
    id: 'r1-r2-1',
    source: 'r1',
    target: 'r2',
    data: { localIntf: 'eth2', peerIntf: 'eth1', offset: -8 },
  },
  {
    id: 'r2-r1-2',
    source: 'r2',
    target: 'r1',
    data: { localIntf: 'eth2', peerIntf: 'eth3', offset: -8 },
  },
];

describe('edgeOfLeg', () => {
  it('finds a cable by the interfaces at its ends, whichever way the leg goes', () => {
    expect(edgeOfLeg(edges, { from: 'r1', to: 'r2', fromIface: 'eth2', toIface: 'eth1' }).id).toBe(
      'r1-r2-1'
    );
    expect(edgeOfLeg(edges, { from: 'r2', to: 'r1', fromIface: 'eth1', toIface: 'eth2' }).id).toBe(
      'r1-r2-1'
    );
    expect(edgeOfLeg(edges, { from: 'r1', to: 'r2', fromIface: 'eth3', toIface: 'eth2' }).id).toBe(
      'r2-r1-2'
    );
  });

  it('falls back to the first cable between the nodes, and to none', () => {
    expect(edgeOfLeg(edges, { from: 'r2', to: 'r1' }).id).toBe('r1-r2-1');
    expect(edgeOfLeg(edges, { from: 'h1', to: 'r2' })).toBeNull();
    expect(edgeOfLeg(edges, null)).toBeNull();
  });
});

describe('edgeShift', () => {
  const r1 = { x: 0, y: 0 };
  const r2 = { x: 100, y: 0 };

  it('moves a leg sideways by the offset of its edge, in the edge direction', () => {
    // r1 to r2 runs along x, so the normal is y.
    expect(edgeShift(edges[1], r1, r2)).toEqual({ x: 0, y: -8 });
    // The sibling runs r2 to r1: the same offset lands on the other side.
    expect(edgeShift(edges[2], r2, r1)).toEqual({ x: 0, y: 8 });
  });

  it('leaves a lone cable on the line between the nodes', () => {
    expect(edgeShift(edges[0], r1, r2)).toEqual({ x: 0, y: 0 });
    expect(edgeShift(null, r1, r2)).toEqual({ x: 0, y: 0 });
    expect(edgeShift(edges[1], null, r2)).toEqual({ x: 0, y: 0 });
  });
});

describe('putHop', () => {
  it('appends a new hop and replaces one sent again', () => {
    const first = [{ ttl: 1, legs: [{ fromIface: 'eth5' }] }];
    const two = putHop(first, { ttl: 2 });
    expect(two.map((h) => h.ttl)).toEqual([1, 2]);
    const amended = putHop(two, { ttl: 1, legs: [{ fromIface: 'eth6' }] });
    expect(amended.map((h) => h.ttl)).toEqual([1, 2]);
    expect(amended[0].legs[0].fromIface).toBe('eth6');
  });
});
