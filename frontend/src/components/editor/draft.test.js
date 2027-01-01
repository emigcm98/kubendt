import {
  addAnnotation,
  addExternal,
  addLink,
  addNode,
  deletable,
  driverNamed,
  duplicateNode,
  emptyDraft,
  fromTopology,
  gapsOf,
  imageFor,
  isEmpty,
  keepsRows,
  linksPast,
  lossOf,
  markRows,
  moveTo,
  nameOfPicked,
  nameProblem,
  nextName,
  orderAnnotation,
  pickedOn,
  placeMissing,
  remove,
  rowsOf,
  sameDraft,
  startOf,
  takenOf,
  toTopology,
  unplacedOf,
  updateAnnotation,
  updateExternal,
  updateLink,
  updateNode,
  wantedOf,
  withPlaces,
  withRowsOf,
} from './draft';

const drivers = [
  { name: 'HostDriver', type: 'host', isDefault: true, knownImages: [] },
  { name: 'LinuxSwitchDriver', type: 'switch', isDefault: true, knownImages: ['alpine:3.24.2'] },
  { name: 'LinuxRouterDriver', type: 'router', isDefault: true, knownImages: ['alpine:3.24.2'] },
  { name: 'FRRRouterDriver', type: 'router', knownImages: ['quay.io/frrouting/frr:10.7.1'] },
  {
    name: 'XRDRouterDriver',
    type: 'router',
    knownImages: ['localhost/xrd-router:24.4.2-4'],
    interfaceNameConstraints: { pattern: '^Gi0-0-0-\\d+$', template: 'Gi0-0-0-%d' },
  },
  {
    name: 'EXOSSwitchDriver',
    type: 'switch',
    knownImages: ['localhost/exos-switch:dev'],
    interfaceNameConstraints: { pattern: '^port[12]$', template: 'port%d', first: 1 },
  },
];
const at = { x: 0, y: 0 };
const add = (draft, driver, opts = {}) =>
  addNode(draft, driverNamed(drivers, driver), at, { drivers, ...opts }).draft;
const link = (draft, a, b) => addLink(draft, a, b, drivers).draft;

test('a node starts with a free name, its driver and an image that driver was tried with', () => {
  let d = add(emptyDraft(), 'FRRRouterDriver');
  d = add(d, 'XRDRouterDriver');
  d = add(d, 'LinuxSwitchDriver');
  d = add(d, 'HostDriver');
  expect(d.nodes).toEqual([
    { name: 'r1', image: 'quay.io/frrouting/frr:10.7.1', driver: 'FRRRouterDriver' },
    { name: 'r2', image: 'localhost/xrd-router:24.4.2-4', driver: 'XRDRouterDriver' },
    { name: 'sw1', image: 'alpine:3.24.2', driver: 'LinuxSwitchDriver' },
    { name: 'h1', image: 'alpine:3.24.2', driver: 'HostDriver' },
  ]);
});

test('an image built on site comes from the private registry that has it', () => {
  const images = [
    { image: 'reg.example/xrd-router:24.4.2-4', state: 'found', drivers: ['XRDRouterDriver'] },
    { image: 'reg.example/exos-switch:dev', state: 'unreachable', drivers: ['EXOSSwitchDriver'] },
  ];
  const image = (name) => imageFor(drivers, driverNamed(drivers, name), images);
  expect(image('XRDRouterDriver')).toBe('reg.example/xrd-router:24.4.2-4');
  expect(image('EXOSSwitchDriver')).toBe('localhost/exos-switch:dev');
});

test('a link takes the next free interface of each end, as its driver names them', () => {
  let d = add(add(add(emptyDraft(), 'FRRRouterDriver'), 'XRDRouterDriver'), 'EXOSSwitchDriver');
  d = link(link(d, 'r1-0', 'r2-0'), 'r1-0', 'r2-0');
  expect(d.links.map((l) => [l.localIntf, l.peerIntf])).toEqual([
    ['eth1', 'Gi0-0-0-0'],
    ['eth2', 'Gi0-0-0-1'],
  ]);
  d = link(link(d, 'sw1-0', 'r1-0'), 'sw1-0', 'r1-0');
  const full = addLink(d, 'sw1-0', 'r1-0', drivers);
  expect(full.problem).toMatch(/Every interface of sw1-0/);
  expect(full.draft).toBe(d);
});

test('a new name goes with the links and the positions', () => {
  let d = link(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'r1-0', 'h1-0');
  d = updateNode(d, 'r1', { name: 'edge' }, { drivers });
  expect(d.links[0]).toMatchObject({ node: 'edge-0', peerNode: 'h1-0' });
  expect(Object.keys(d.positions).sort()).toEqual(['edge-0', 'h1-0']);
  expect(toTopology(d).links[0]).toMatchObject({ node: 'edge', peerNode: 'h1' });
});

test('more replicas wait in order to be put on the map, or get a place each', () => {
  let d = add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver');
  d = updateNode(d, 'h1', { replicas: 4 }, { drivers });
  expect(unplacedOf(d, d.nodes[1])).toEqual(['h1-1', 'h1-2', 'h1-3']);
  expect(gapsOf(d).unplaced).toEqual([{ node: d.nodes[1], pods: ['h1-1', 'h1-2', 'h1-3'] }]);
  expect(Object.keys(toTopology(d).layout.positions)).toEqual(['r1-0', 'h1-0']);
  d = moveTo(d, { 'h1-1': { x: 200, y: 0 } });
  expect(unplacedOf(d, d.nodes[1])).toEqual(['h1-2', 'h1-3']);
  d = placeMissing(d, drivers);
  expect(d.positions['h1-1']).toEqual({ x: 200, y: 0 });
  expect(d.positions['h1-3']).toBeDefined();
  expect(gapsOf(d).unplaced).toEqual([]);
});

test('fewer replicas lose their links', () => {
  let d = add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver');
  d = placeMissing(updateNode(d, 'h1', { replicas: 3 }, { drivers }), drivers);
  d = link(link(d, 'r1-0', 'h1-0'), 'r1-0', 'h1-2');
  expect(linksPast(d, d.nodes[1], 2)).toBe(1);
  expect(linksPast(d, d.nodes[1], 3)).toBe(0);
  expect(toTopology(d).links.map((l) => l.peerNode)).toEqual(['h1-0', 'h1-2']);
  d = updateNode(d, 'h1', { replicas: 1 }, { drivers });
  expect(d.nodes[1]).not.toHaveProperty('replicas');
  expect(toTopology(d).links.map((l) => l.peerNode)).toEqual(['h1']);
  expect(d.positions['h1-2']).toBeUndefined();
});

test('another driver renames the interfaces and brings its image, unless the image was chosen', () => {
  let d = link(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'r1-0', 'h1-0');
  d = updateNode(d, 'r1', { driver: 'XRDRouterDriver' }, { drivers });
  expect(d.nodes[0].image).toBe('localhost/xrd-router:24.4.2-4');
  expect(d.links[0]).toMatchObject({ localIntf: 'Gi0-0-0-0', peerIntf: 'eth1' });
  d = updateNode(d, 'r1', { driver: 'FRRRouterDriver' }, { drivers });
  expect(d.links[0].localIntf).toBe('eth1');
  d = updateNode(d, 'r1', { image: 'my/frr:1' }, { drivers });
  d = updateNode(d, 'r1', { driver: 'LinuxRouterDriver' }, { drivers });
  expect(d.nodes[0].image).toBe('my/frr:1');
});

test('an interface named by hand stays when the new driver takes it', () => {
  let d = link(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'r1-0', 'h1-0');
  d = updateLink(d, d.links[0].key, { localIntf: 'wan0' });
  d = updateNode(d, 'r1', { driver: 'LinuxRouterDriver' }, { drivers });
  expect(d.links[0].localIntf).toBe('wan0');
});

test('a field left empty is not written', () => {
  let d = add(emptyDraft(), 'HostDriver');
  d = updateNode(d, 'h1', { env: { A: '1' }, privileged: true, icon: 'laptop' }, { drivers });
  expect(d.nodes[0]).toMatchObject({ env: { A: '1' }, privileged: true, icon: 'laptop' });
  d = updateNode(d, 'h1', { env: {}, privileged: false, icon: '' }, { drivers });
  expect(Object.keys(d.nodes[0])).toEqual(['name', 'image', 'driver']);
});

test('the external network is a link to a worker interface, with one label', () => {
  let d = add(emptyDraft(), 'FRRRouterDriver');
  const out = addExternal(d, { x: 5.4, y: 6 });
  d = link(out.draft, 'r1-0', out.id);
  expect(addLink(d, out.id, out.id, drivers).problem).toMatch(/external/i);
  d = updateExternal(d, out.id, { name: 'campus', intf: 'ens18' });
  const topology = toTopology(d);
  expect(topology.links).toEqual([
    {
      node: 'r1',
      localIntf: 'eth1',
      peerNode: 'external',
      peerIntf: 'ens18',
      peerLabel: 'campus',
      localIp: '',
      peerIp: '',
    },
  ]);
  expect(topology.layout.positions.campus).toEqual({ x: 5, y: 6 });
  expect(fromTopology(topology, drivers).externals).toEqual([{ name: 'campus', intf: 'ens18' }]);
});

test('a topology comes back as it went, with what the editor does not show', () => {
  const topology = {
    nodes: [
      { name: 'r1', image: 'x:1', type: 'router', nodeSelector: { kvm: 'yes' } },
      { name: 'h', image: 'alpine', driver: 'HostDriver', replicas: 2 },
    ],
    links: [
      { node: 'r1', localIntf: 'eth1', peerNode: 'h-1', peerIntf: 'eth1', delay: '5ms' },
      { node: 'h-0', localIntf: 'eth2', peerNode: 'external', peerIntf: 'ens18' },
    ],
    placement: 'spread',
    layout: {
      positions: {
        'r1-0': { x: 1, y: 2 },
        'h-0': { x: 3, y: 4 },
        'h-1': { x: 5, y: 6 },
        'uplink (ens18)': { x: 7, y: 8 },
      },
      annotations: [{ id: 'a', type: 'note' }],
    },
  };
  expect(toTopology(fromTopology(topology, drivers))).toEqual(topology);
});

test('an external network with no label gets one only when it is named', () => {
  let d = fromTopology(
    {
      nodes: [{ name: 'r1', image: 'x' }],
      links: [{ node: 'r1', localIntf: 'eth1', peerNode: 'external', peerIntf: 'ens18' }],
    },
    drivers
  );
  expect(d.externals[0].name).toBe('uplink (ens18)');
  // Its name goes with its interface until then.
  d = updateExternal(d, 'uplink (ens18)', { intf: 'ens19' });
  expect(d.externals[0].name).toBe('uplink (ens19)');
  expect(toTopology(d).links[0]).toMatchObject({ peerNode: 'external', peerIntf: 'ens19' });
  expect(toTopology(d).links[0].peerLabel).toBeUndefined();
  d = updateExternal(d, 'uplink (ens19)', { name: 'campus' });
  expect(toTopology(d).links[0].peerLabel).toBe('campus');
});

const running = () => ({
  nodes: [
    { name: 'r1', image: 'x:1', driver: 'FRRRouterDriver', type: 'router' },
    { name: 'r2', image: 'x:1', driver: 'FRRRouterDriver', type: 'router' },
    { name: 'h', image: 'alpine', driver: 'HostDriver', type: 'host' },
  ],
  links: [{ node: 'r1', localIntf: 'eth1', peerNode: 'r2', peerIntf: 'eth1', uid: 7, localIp: '' }],
  layout: {
    positions: { 'r1-0': { x: 0.4, y: 0 }, 'r2-0': { x: 200.6, y: 0 } },
    annotations: [{ id: 'a', type: 'note', text: 'core' }],
  },
});

test('the editor starts from the lab that runs, with what has no place where it was seen', () => {
  const start = startOf(running(), drivers, { 'r1-0': { x: 9, y: 9 }, 'h-0': { x: 50, y: 60 } });
  expect(start.runs).toBe(true);
  expect(start.draft.positions).toEqual({
    'r1-0': { x: 0.4, y: 0 },
    'r2-0': { x: 200.6, y: 0 },
    'h-0': { x: 50, y: 60 },
  });
  for (const nothing of [{ nodes: null, links: null }, { nodes: [] }, null]) {
    expect(startOf(nothing, drivers)).toMatchObject({ runs: false, base: '' });
  }
});

test('a lab is another when it changes, not when it is moved or a link has another uid', () => {
  const { base } = startOf(running(), drivers);
  const same = running();
  same.links[0].uid = 12;
  same.layout.positions['r1-0'].x = 40;
  expect(startOf(same, drivers).base).toBe(base);
  const other = running();
  other.nodes[0].image = 'x:2';
  expect(startOf(other, drivers).base).not.toBe(base);
  const noted = running();
  noted.layout.annotations = [];
  expect(startOf(noted, drivers).base).not.toBe(base);
});

test('the lab is compared with what is drawn, places only for what moved or had none', () => {
  const start = startOf(running(), drivers, { 'h-0': { x: 50, y: 60 } });
  expect(wantedOf(start.draft, start).layout).toBeUndefined();
  expect(sameDraft(start.draft, JSON.parse(JSON.stringify(start.draft)))).toBe(true);
  const moved = moveTo(start.draft, { 'r2-0': { x: 300, y: 10 } });
  expect(sameDraft(moved, start.draft)).toBe(false);
  expect(wantedOf(moved, start).layout).toEqual({
    positions: { 'r2-0': { x: 300, y: 10 }, 'h-0': { x: 50, y: 60 } },
    annotations: [{ id: 'a', type: 'note', text: 'core' }],
  });
  expect(wantedOf(moved, start).links[0].uid).toBe(7);
  // On an empty namespace it is no part of the question.
  expect(wantedOf(moved, startOf(null, drivers)).layout).toBeUndefined();
});

test('what the graph picked is found in the draft, a link by its uid', () => {
  const { draft } = startOf(running(), drivers);
  expect(pickedOn(draft, { node: 'r2-0' })).toEqual({ ids: ['r2-0'], links: [] });
  expect(pickedOn(draft, { link: 7 })).toEqual({ ids: [], links: [draft.links[0].key] });
  // One drawn by hand has no uid yet, nor has a link the graph is still making.
  const more = addLink(draft, 'r1-0', 'h-0', drivers).draft;
  for (const link of [8, undefined]) {
    expect(pickedOn(more, { link })).toEqual({ ids: [], links: [] });
  }
});

test('a modify gets a place for the replicas nobody put on the map', () => {
  const start = startOf(running(), drivers, { 'h-0': { x: 50, y: 60 } });
  const modify = { scale: [{ name: 'h', replicas: 3 }], positions: { 'r1-0': { x: 1, y: 1 } } };
  expect(withPlaces(modify, start.draft, drivers)).toBe(modify);
  const grown = updateNode(start.draft, 'h', { replicas: 3 }, { drivers });
  const { positions } = withPlaces(modify, grown, drivers);
  expect(Object.keys(positions).sort()).toEqual(['h-1', 'h-2', 'r1-0']);
  expect(positions['h-1']).toEqual({ x: expect.any(Number), y: expect.any(Number) });
});

test('a pod that has no link in the lab that runs lacks nothing', () => {
  const start = startOf(running(), drivers);
  const names = (d) => gapsOf(d, start.draft).alone.map((p) => p.name);
  expect(names(start.draft)).toEqual([]);
  expect(gapsOf(start.draft).alone.map((p) => p.name)).toEqual(['h-0']);
  const cut = remove(start.draft, { links: [start.draft.links[0].key] });
  expect(names(add(cut, 'FRRRouterDriver'))).toEqual(['r1-0', 'r2-0', 'r3-0']);
});

test('what is no topology is refused with a reason', () => {
  const node = { name: 'r1', image: 'x' };
  for (const [json, why] of [
    [[], /object/],
    [{ add: {} }, /'add'/],
    [{ nodes: {} }, /'nodes'/],
    [{ nodes: [{}] }, /needs a name/],
    [{ nodes: [node, node] }, /Two nodes/],
    [{ nodes: [node], links: [{ node: 'r1', peerNode: 'r2' }] }, /'r2'/],
    [{ nodes: [node], links: [{ node: 'external', peerNode: 'external' }] }, /both ends/],
  ]) {
    expect(() => fromTopology(json, drivers)).toThrow(why);
  }
});

test('what is selected goes, a pod with its node and their links', () => {
  let d = add(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'HostDriver');
  d = updateNode(d, 'h1', { replicas: 2 }, { drivers });
  d = link(link(link(d, 'r1-0', 'h1-0'), 'r1-0', 'h1-1'), 'r1-0', 'h2-0');
  expect(remove(d, { links: [d.links[0].key] }).links).toHaveLength(2);
  d = remove(d, { ids: ['h1-1'] });
  expect(d.nodes.map((n) => n.name)).toEqual(['r1', 'h2']);
  expect(d.links.map((l) => l.peerNode)).toEqual(['h2-0']);
  d = remove(d, { ids: ['r1-0', 'h2-0'] });
  expect(isEmpty(d)).toBe(true);
  expect(d.positions).toEqual({});
});

test('what has no link is told, and an external network apart', () => {
  let d = add(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'HostDriver');
  d = addExternal(d, at).draft;
  d = link(d, 'r1-0', 'h1-0');
  expect(gapsOf(d).alone.map((p) => p.name)).toEqual(['h2-0']);
  expect(gapsOf(d).outside.map((e) => e.name)).toEqual(['External Network']);
  d = link(d, 'h2-0', 'External Network');
  expect(gapsOf(d)).toEqual({ alone: [], unplaced: [], outside: [] });
});

test('a delete asks only about what goes along or somebody wrote', () => {
  const context = { drivers };
  let d = add(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'XRDRouterDriver');
  const loss = (picked) => lossOf(d, picked, context);
  expect(loss({ ids: ['r1-0', 'h1-0'] })).toEqual([]);
  d = link(link(d, 'r1-0', 'h1-0'), 'r1-0', 'r2-0');
  const [first, second] = d.links.map((l) => l.key);
  expect(loss({ links: [first] })).toEqual([]);
  expect(loss({ ids: ['h1-0'] })).toEqual(['1 link goes too.']);
  // Its link was picked with it, so it is no surprise.
  expect(loss({ ids: ['h1-0'], links: [first] })).toEqual([]);
  d = updateLink(d, second, { kind: 'serial' });
  expect(loss({ links: [second] })).toEqual([]);
  d = updateLink(d, second, { peerIp: '10.0.0.1/30' });
  expect(loss({ links: [second] })).toEqual(['What was written on it is lost.']);
  d = updateNode(d, 'h1', { replicas: 3 }, context);
  d = updateNode(d, 'r2', { image: 'my/xrd:1' }, context);
  expect(loss({ ids: ['h1-2'] })).toEqual(['All 3 replicas of h1 go.', '1 link goes too.']);
  expect(loss({ ids: ['r2-0'] }).at(-1)).toBe('What was set on r2 is lost.');
  expect(nameOfPicked(d, { ids: ['h1-2', 'h1-0'] })).toBe('h1');
  expect(nameOfPicked(d, { ids: ['h1-2', 'r1-0'], links: [first] })).toBe('2 nodes and 1 link');
});

test('what is dragged from the palette shows the name it will have', () => {
  let d = add(emptyDraft(), 'FRRRouterDriver');
  expect(nextName(d, driverNamed(drivers, 'XRDRouterDriver'))).toBe('r2');
  expect(nextName(d, null)).toBe('External Network');
  d = addExternal(d, at).draft;
  expect(nextName(d, null)).toBe('External Network 2');
});

test('a copy has the fields and none of the links', () => {
  let d = link(add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver'), 'r1-0', 'h1-0');
  d = updateNode(d, 'r1', { env: { A: '1' } }, { drivers });
  const copy = duplicateNode(d, 'r1');
  expect(copy.id).toBe('r2-0');
  expect(copy.draft.nodes[2]).toMatchObject({ name: 'r2', env: { A: '1' } });
  expect(copy.draft.links).toHaveLength(1);
});

test('names are held to what a pod takes', () => {
  const d = add(add(emptyDraft(), 'FRRRouterDriver'), 'HostDriver');
  expect(nameProblem(d, 'edge-1', 'r1')).toBe('');
  expect(nameProblem(d, 'r1', 'r1')).toBe('');
  expect(nameProblem(d, 'h1', 'r1')).toMatch(/already/);
  for (const bad of ['', 'Router', 'r_1', 'r.1', 'r-', 'external']) {
    expect(nameProblem(d, bad, 'r1')).not.toBe('');
  }
});

// ---------- annotations ----------

const zone = { x: 10, y: 20, width: 200, height: 100 };

test('an annotation is drawn, changed and moved, and goes with the topology', () => {
  const { draft: drawn, id } = addAnnotation(emptyDraft(), 'rect', zone);
  expect(isEmpty(drawn)).toBe(false);
  let d = updateAnnotation(drawn, id, { text: 'DMZ', textSize: 'lg', color: 'red' });
  d = updateAnnotation(d, id, { color: '' });
  d = moveTo(add(d, 'HostDriver'), { [id]: { x: 30.4, y: 40 }, 'h1-0': { x: 1, y: 2 } });
  const { positions, annotations } = toTopology(d).layout;
  expect(annotations).toEqual([
    { ...zone, id: id.slice(4), type: 'rect', text: 'DMZ', text_size: 'lg', x: 30, y: 40 },
  ]);
  expect(positions).toEqual({ 'h1-0': { x: 1, y: 2 } });
  expect(fromTopology(toTopology(d), drivers).annotations).toEqual(annotations);
});

test('what an annotation has already is no change', () => {
  const { draft, id } = addAnnotation(emptyDraft(), 'note', zone);
  const written = updateAnnotation(draft, id, { text: 'a' });
  expect(updateAnnotation(written, id, { text: 'a', width: 200, border: '' })).toBe(written);
  expect(updateAnnotation(draft, id, {})).toBe(draft);
  expect(updateAnnotation(draft, 'ann:gone', { text: 'a' })).toBe(draft);
});

test('annotations are ordered among them', () => {
  const a = addAnnotation(emptyDraft(), 'rect', zone);
  const b = addAnnotation(a.draft, 'rect', zone);
  const back = orderAnnotation(b.draft, b.id, 'back');
  expect(back.annotations.map((x) => x.z || 0)).toEqual([0, -1]);
  expect(orderAnnotation(back, b.id, 'front').annotations[1].z).toBe(1);
});

test('one with a text is asked about before it goes, and a locked one stays', () => {
  const context = { drivers, images: [] };
  const { draft, id } = addAnnotation(add(emptyDraft(), 'HostDriver'), 'note', zone);
  const picked = { ids: [id], links: [] };
  expect(lossOf(draft, picked, context)).toEqual([]);
  expect(nameOfPicked(draft, picked)).toBe('this note');
  expect(remove(draft, picked).annotations).toEqual([]);
  const written = updateAnnotation(draft, id, { text: 'hello' });
  expect(lossOf(written, picked, context)).toEqual(['What was written on it is lost.']);
  const both = { ids: ['h1-0', id], links: [] };
  expect(nameOfPicked(written, both)).toBe('1 node and 1 annotation');
  expect(lossOf(written, both, context)).toEqual(['What was written on 1 annotation is lost.']);
  const locked = updateAnnotation(written, id, { locked: true });
  expect(deletable(locked, both)).toEqual({ ids: ['h1-0'], links: [] });
});

test('annotations that are none are refused, and one with no id gets it', () => {
  const nodes = [{ name: 'a', image: 'x' }];
  for (const annotations of [{}, ['note'], [{ type: 'star' }]]) {
    expect(() => fromTopology({ nodes, layout: { annotations } }, drivers)).toThrow(/annotations/);
  }
  const d = fromTopology({ nodes, layout: { annotations: [{ type: 'note' }] } }, drivers);
  expect(d.annotations[0].id).toBeTruthy();
});

// A lab that runs with rows on its pods: two of r1's own, the shaping of its
// link on both ends, a shaping that is no link's, and one of a replica.
const row = (pod, id, type, action = {}) => ({
  id,
  pod_name: pod,
  action_type: type,
  action: { type, ...action },
});
const applied = [
  row('r1-0', 1, 'add_qdisc', { iface: 'eth1' }),
  row('h-0', 2, 'add_qdisc', { iface: 'eth1' }),
  row('r1-0', 3, 'set_ip', { iface: 'eth1', cidr: '10.0.0.1/24' }),
  row('r1-0', 4, 'ospf_add_network', { cidr: '10.0.0.0/24' }),
  row('r1-0', 5, 'add_qdisc', { iface: 'lo' }),
  row('h-1', 6, 'set_default_route', { gateway: '10.0.0.1' }),
];
const labWithRows = () =>
  startOf(
    {
      nodes: [
        { name: 'r1', image: 'quay.io/frrouting/frr:10.7.1', driver: 'FRRRouterDriver' },
        { name: 'h', image: 'alpine:3.24.2', replicas: 2 },
      ],
      links: [{ node: 'r1', localIntf: 'eth1', peerNode: 'h-0', peerIntf: 'eth1', delay: '5ms' }],
      layout: { positions: {} },
    },
    drivers,
    {},
    applied
  );

test('the rows of a pod are its configuration, without the shaping of its links', () => {
  const start = labWithRows();
  expect(rowsOf(start, 'r1-0')).toEqual({
    rows: [applied[2], applied[3], applied[4]],
    ofLinks: 1,
  });
  expect(rowsOf(start, 'h-0')).toEqual({ rows: [], ofLinks: 1 });
  expect(rowsOf(start, 'h-1')).toEqual({ rows: [applied[5]], ofLinks: 0 });
  expect(startOf({ nodes: [] }, drivers, {}, applied).rows).toEqual([]);
});

test('rows are marked and kept one step each, and a mark is part of the draft', () => {
  const { draft } = labWithRows();
  const one = markRows(draft, [{ pod: 'r1-0', id: 3 }], true);
  expect(one.removed).toEqual([{ pod: 'r1-0', id: 3 }]);
  expect(sameDraft(one, draft)).toBe(false);
  // Said again it is no change, and neither is keeping what was not marked.
  expect(markRows(one, [{ pod: 'r1-0', id: 3 }], true)).toBe(one);
  expect(markRows(draft, [{ pod: 'r1-0', id: 3 }], false)).toBe(draft);
  const two = markRows(
    one,
    [
      { pod: 'r1-0', id: 3 },
      { pod: 'h-1', id: 6 },
    ],
    true
  );
  expect(two.removed).toHaveLength(2);
  // The same id on another pod is another row.
  expect(markRows(two, [{ pod: 'h-0', id: 3 }], false)).toBe(two);
  expect(sameDraft(markRows(two, [{ pod: 'h-1', id: 6 }], false), one)).toBe(true);
  // By a restart it is another mark of the same row.
  const hard = markRows(one, [{ pod: 'r1-0', id: 3 }], true, true);
  expect(hard.removed).toEqual([{ pod: 'r1-0', id: 3, restart: true }]);
  expect(sameDraft(hard, one)).toBe(false);
  expect(markRows(hard, [{ pod: 'r1-0', id: 3 }], true, true)).toBe(hard);
  // In whichever order they were marked.
  const [a, b] = [
    { pod: 'r1-0', id: 3 },
    { pod: 'r1-0', id: 4 },
  ];
  expect(
    sameDraft(markRows(markRows(draft, [a], true), [b], true), markRows(draft, [b, a], true))
  ).toBe(true);
  expect(toTopology(two).removed).toBeUndefined();
  // And no change of the topology: it brings no place along to be saved.
  const start = labWithRows();
  expect(wantedOf(markRows(start.draft, [a], true), start)).toEqual(wantedOf(start.draft, start));
  expect(wantedOf(start.draft, start).layout).toBeUndefined();
});

test('a mark counts while its row is there and its pod keeps its configuration', () => {
  const start = labWithRows();
  const marks = [
    { pod: 'r1-0', id: 3 },
    { pod: 'r1-0', id: 1 },
    { pod: 'r1-0', id: 99 },
    { pod: 'h-1', id: 6 },
    { pod: 'h-0', id: 6 },
  ];
  const marked = markRows(start.draft, marks, true);
  // Not the shaping of a link, a row that is none, nor one of another pod.
  expect(takenOf(marked, start, drivers)).toEqual([marks[0], marks[3]]);
  expect(takenOf(start.draft, start, drivers)).toEqual([]);
  expect(takenOf(marked, null, drivers)).toEqual([]);
  // Nor where the namespace has configuring turned off.
  expect(takenOf(marked, { ...start, fixed: true }, drivers)).toEqual([]);
  expect(keepsRows(marked, start, 'r1-0', drivers)).toBe(true);

  // Another driver starts with none, and back to its own it keeps them again.
  const other = updateNode(marked, 'r1', { driver: 'LinuxRouterDriver' }, { drivers });
  expect(keepsRows(other, start, 'r1-0', drivers)).toBe(false);
  expect(takenOf(other, start, drivers)).toEqual([marks[3]]);
  const back = updateNode(other, 'r1', { driver: 'FRRRouterDriver' }, { drivers });
  expect(takenOf(back, start, drivers)).toEqual([marks[0], marks[3]]);
  // Another image is the same node.
  expect(keepsRows(updateNode(marked, 'r1', { image: 'x:2' }), start, 'r1-0', drivers)).toBe(true);

  // A replica that goes, a node renamed and one deleted take their marks along.
  expect(takenOf(updateNode(marked, 'h', { replicas: 1 }), start, drivers)).toEqual([marks[0]]);
  expect(takenOf(updateNode(marked, 'r1', { name: 'r9' }), start, drivers)).toEqual([marks[3]]);
  expect(takenOf(remove(marked, { ids: ['h-0'] }), start, drivers)).toEqual([marks[0]]);
  expect(keepsRows(marked, start, 'new-0', drivers)).toBe(false);
});

test('the marks of rows that went are dropped, and a draft with none is itself', () => {
  const { draft } = labWithRows();
  expect(withRowsOf(draft, applied)).toBe(draft);
  const marked = markRows(
    draft,
    [
      { pod: 'r1-0', id: 3 },
      { pod: 'r1-0', id: 4 },
    ],
    true
  );
  expect(withRowsOf(marked, applied)).toBe(marked);
  expect(withRowsOf(marked, [applied[3]]).removed).toEqual([{ pod: 'r1-0', id: 4 }]);
  expect(withRowsOf(marked, []).removed).toEqual([]);
  // One kept before there were marks gets none.
  const { removed, ...old } = draft;
  expect(withRowsOf(old, applied).removed).toEqual([]);
  expect(sameDraft(old, draft)).toBe(true);
});
