// The lab being drawn, and what each gesture of the editor does to it. A draft
// is never changed: every function answers another one, which is what undo
// keeps.
//
//   nodes      the topology's node specs, as the deploy takes them
//   links      its links, each with a `key` of its own, their ends being pods
//   externals  the external networks, {name, intf}, intf the worker's interface,
//              unnamed when its links have no label and the graph gives the name
//   positions  where each pod and external network is, a new replica has none
//              until it is put on the map
//   placement  how the pods are shared out, '' for the platform's default
//   annotations  the notes and shapes drawn on it, as the layout keeps them
//   removed    the rows of the pods' applied configuration to take away,
//              {pod, id}, with restart for one to go by a restart of its pod
import { fitsNaming, nextInterface } from '../linkForm';
import { generateNodePositionsForce, generateNodePositionsForceAnchored } from '../graphLayout';
import { specType } from '../nodeIcons';
import { ANNOTATION_PREFIX, isAnnotationId, newAnnotationId, orderPast } from '../useLayout';

export const EXTERNAL = 'external';

export const emptyDraft = () => ({
  nodes: [],
  links: [],
  externals: [],
  positions: {},
  placement: '',
  annotations: [],
  removed: [],
});

export const isEmpty = (draft) =>
  draft.nodes.length + draft.externals.length + draft.annotations.length === 0;

// The kinds of annotation and what each is called.
const SHAPES = { note: 'note', rect: 'rectangle', ellipse: 'ellipse' };

const isObject = (v) => !!v && typeof v === 'object' && !Array.isArray(v);

let lastKey = 0;
const newKey = () => {
  lastKey += 1;
  return `${Date.now().toString(36)}-${lastKey}`;
};

// ---------- pods ----------

export const replicasOf = (node) =>
  Number.isInteger(node?.replicas) && node.replicas > 0 ? node.replicas : 1;

export const podNames = (node) =>
  Array.from({ length: replicasOf(node) }, (_, i) => `${node.name}-${i}`);

// Every pod of the draft with the node it is of.
export const podsOf = (draft) =>
  draft.nodes.flatMap((node) => podNames(node).map((name, index) => ({ name, index, node })));

export const nodeOfPod = (draft, pod) => draft.nodes.find((n) => podNames(n).includes(pod)) || null;

// What a pod is called on the graph: its node's name while it is the only one.
export const labelOf = ({ name, node }) => (replicasOf(node) === 1 ? node.name : name);

export const externalNamed = (draft, name) => draft.externals.find((e) => e.name === name) || null;

// What the graph picked, {node} by its id or {link} by its uid, as the editor
// picks it. A draft kept from before may not have it any more.
export const pickedOn = (draft, { node, link }) => ({
  ids: node ? [node] : [],
  links: draft.links.filter((l) => link && l.uid === link).map((l) => l.key),
});

export const usedOn = (draft, pod, exceptKey) => {
  const used = new Set();
  for (const l of draft.links) {
    if (l.key === exceptKey) continue;
    if (l.node === pod && l.localIntf) used.add(l.localIntf);
    if (l.peerNode === pod && l.peerIntf) used.add(l.peerIntf);
  }
  return used;
};

// ---------- drivers ----------

export const driverNamed = (drivers, name) =>
  (drivers || []).find((d) => d.name === name || (d.aliases || []).includes(name)) || null;

// The driver of a node, its type's default for one that names none.
export const driverOf = (drivers, node) =>
  node?.driver
    ? driverNamed(drivers, node.driver)
    : (drivers || []).find((d) => d.isDefault && d.type === (node?.type || 'host')) || null;

export const typeOf = (drivers, node) =>
  specType(node, Object.fromEntries((drivers || []).map((d) => [d.name, d.type])));

const namingOf = (drivers, node) => driverOf(drivers, node)?.interfaceNameConstraints;

// The image a node starts with: the one its driver was tried with. One built
// on site is on no registry of the world, so where the lab has it in a private
// one that is what pulls. A driver with none, the plain host, takes the image
// of the plain router.
export const imageFor = (drivers, driver, images) => {
  const known = driver?.knownImages?.[0] || '';
  if (known.startsWith('localhost/')) {
    const own = (images || []).find(
      (i) => i.state === 'found' && (i.drivers || []).includes(driver.name)
    );
    if (own) return own.image;
  }
  if (known) return known;
  return (drivers || []).find((d) => d.isDefault && d.type === 'router')?.knownImages?.[0] || '';
};

// Whether a node's image is one its driver gives and not one somebody chose.
const givenImage = (node, { drivers, images }) => {
  const driver = driverOf(drivers, node);
  return (
    !node.image ||
    node.image === imageFor(drivers, driver, images) ||
    (driver?.knownImages || []).includes(node.image) ||
    (images || []).some((i) => i.image === node.image && (i.drivers || []).includes(driver?.name))
  );
};

// ---------- the topology and back ----------

const text = (v) => (typeof v === 'string' ? v.trim() : '');

// What the graph calls an external network whose links have no label.
const unnamedAs = (intf) => `uplink (${intf})`;

// A topology as the deploy takes it, or as get-network answers it, turned into
// a draft. What is no topology throws, what is wrong in it is the backend's to
// say.
export const fromTopology = (json, drivers) => {
  if (!isObject(json)) throw new Error('A topology is an object with nodes and links.');
  const known = ['nodes', 'links', 'layout', 'placement'];
  const odd = Object.keys(json).find((k) => !known.includes(k));
  if (odd) throw new Error(`'${odd}' is no part of a topology: ${known.join(', ')}.`);
  if (!Array.isArray(json.nodes)) throw new Error("'nodes' must be a list.");
  if (json.links != null && !Array.isArray(json.links)) throw new Error("'links' must be a list.");
  const seen = new Set();
  json.nodes.forEach((n, i) => {
    if (!isObject(n) || !text(n.name)) throw new Error(`nodes[${i}] needs a name.`);
    if (seen.has(n.name)) throw new Error(`Two nodes are named '${n.name}'.`);
    seen.add(n.name);
  });

  const drawn = json.layout?.annotations ?? [];
  if (!Array.isArray(drawn)) throw new Error("'layout.annotations' must be a list.");
  drawn.forEach((a, i) => {
    if (!isObject(a) || !SHAPES[a.type]) {
      throw new Error(`layout.annotations[${i}] must be a ${Object.keys(SHAPES).join(', ')}.`);
    }
  });

  const draft = {
    ...emptyDraft(),
    nodes: json.nodes.map((n) => ({ ...n })),
    placement: json.placement || '',
    annotations: drawn.map((a) => (a.id ? a : { ...a, id: newAnnotationId() })),
  };
  const pods = new Set(podsOf(draft).map((p) => p.name));
  const externals = new Map();
  const end = (name, i) => {
    if (seen.has(name)) return `${name}-0`;
    if (pods.has(name)) return name;
    throw new Error(`links[${i}] names '${name}', which is no node of the topology.`);
  };
  draft.links = (json.links || []).map((l, i) => {
    if (!isObject(l)) throw new Error(`links[${i}] must be an object.`);
    const { peerLabel, ...link } = l;
    const out = { ...link, key: newKey() };
    const outside = [
      ['node', 'localIntf'],
      ['peerNode', 'peerIntf'],
    ].filter(([side]) => l[side] === EXTERNAL);
    if (outside.length > 1) throw new Error(`links[${i}] is external on both ends.`);
    if (outside.length) {
      const intf = l[outside[0][1]] || '';
      const name = text(peerLabel) || unnamedAs(intf);
      if (!externals.has(name)) {
        externals.set(name, text(peerLabel) ? { name, intf } : { name, intf, unnamed: true });
      }
      out[outside[0][0]] = name;
    } else if (peerLabel) {
      out.peerLabel = peerLabel;
    }
    if (l.node !== EXTERNAL) out.node = end(l.node, i);
    if (l.peerNode !== EXTERNAL) out.peerNode = end(l.peerNode, i);
    return out;
  });
  draft.externals = [...externals.values()];
  const placed = isObject(json.layout?.positions) ? json.layout.positions : {};
  return placeMissing({ ...draft, positions: { ...placed } }, drivers);
};

// The topology a draft is, for the deploy. A pod alone in its node goes by the
// node's name, as get-network writes it.
export const toTopology = (draft) => {
  const alone = new Map(
    draft.nodes.filter((n) => replicasOf(n) === 1).map((n) => [`${n.name}-0`, n.name])
  );
  const links = draft.links.map(({ key, ...l }) => {
    const out = { ...l };
    for (const [side, intf] of [
      ['node', 'localIntf'],
      ['peerNode', 'peerIntf'],
    ]) {
      const external = externalNamed(draft, l[side]);
      if (external) {
        out[side] = EXTERNAL;
        out[intf] = external.intf;
        if (!external.unnamed) out.peerLabel = external.name;
      } else {
        out[side] = alone.get(l[side]) || l[side];
      }
    }
    return out;
  });
  const linked = new Set(draft.links.flatMap((l) => [l.node, l.peerNode]));
  const shown = [
    ...podsOf(draft).map((p) => p.name),
    ...draft.externals.map((e) => e.name).filter((name) => linked.has(name)),
  ];
  const positions = {};
  for (const id of shown) {
    const p = draft.positions[id];
    if (p) positions[id] = { x: Math.round(p.x), y: Math.round(p.y) };
  }
  const topology = { nodes: draft.nodes, links };
  if (draft.placement) topology.placement = draft.placement;
  topology.layout = { positions };
  if (draft.annotations.length) topology.layout.annotations = draft.annotations;
  return topology;
};

// ---------- a lab that runs ----------

// What tells a lab from another, or from itself once changed: all but where its
// nodes are drawn and the uids, which are the platform's.
const baseOf = ({ nodes, links, layout }) =>
  JSON.stringify([nodes, (links || []).map(({ uid, ...l }) => l), layout?.annotations || []]);

// What the editor starts from, the topology of the namespace as get-network
// answers it with its layout. runs says whether there is one, base which, placed
// where its layout has things. seen is where the graph shows what has no place
// saved, and rows the configuration applied on its pods, as the history gives it.
export const startOf = (topology, drivers, seen = {}, rows = []) => {
  if (!topology?.nodes?.length) {
    return { runs: false, base: '', placed: {}, rows: [], draft: emptyDraft() };
  }
  const placed = topology.layout?.positions || {};
  const layout = { ...topology.layout, positions: { ...seen, ...placed } };
  return {
    runs: true,
    base: baseOf(topology),
    placed,
    rows,
    draft: fromTopology({ ...topology, layout }, drivers),
  };
};

const plain = (draft) =>
  JSON.stringify([
    draft.nodes,
    draft.links.map(({ key, ...l }) => l),
    draft.externals,
    draft.positions,
    draft.placement,
    draft.annotations,
    (draft.removed || []).map((r) => `${rowKey(r)}${r.restart ? ' restart' : ''}`).sort(),
  ]);

export const sameDraft = (a, b) => a === b || plain(a) === plain(b);

const samePlace = (a, b) => a?.x === b?.x && a?.y === b?.y;

// The topology to compare the lab with. Where things are drawn is a change of a
// lab that runs, for what was moved or had no place saved. Configuration to take
// away is no change of the topology, and brings no place along.
export const wantedOf = (draft, start) => {
  const { layout, ...topology } = toTopology(draft);
  const drawn = { ...draft, removed: start.draft.removed };
  if (!start.runs || sameDraft(drawn, start.draft)) return topology;
  const positions = Object.fromEntries(
    Object.entries(layout.positions).filter(
      ([id]) => !start.placed[id] || !samePlace(draft.positions[id], start.draft.positions[id])
    )
  );
  return { ...topology, layout: { ...layout, positions } };
};

// The modify with a place for the replicas nobody put on the map.
export const withPlaces = (modify, draft, drivers) => {
  const left = draft.nodes.flatMap((n) => unplacedOf(draft, n));
  if (!left.length) return modify;
  const { positions } = toTopology(placeMissing(draft, drivers)).layout;
  return {
    ...modify,
    positions: { ...modify.positions, ...Object.fromEntries(left.map((p) => [p, positions[p]])) },
  };
};

// ---------- where things are ----------

// Gives a place to what has none, around what has one.
export const placeMissing = (draft, drivers) => {
  const all = [
    ...podsOf(draft).map((p) => ({
      name: p.name,
      type: typeOf(drivers, p.node),
      baseName: p.node.name,
    })),
    ...draft.externals.map((e) => ({ name: e.name, type: EXTERNAL, baseName: e.name })),
  ];
  const fixed = {};
  for (const p of all) {
    const at = draft.positions[p.name];
    if (at) fixed[p.name] = at;
  }
  if (all.length === Object.keys(fixed).length) return { ...draft, positions: fixed };
  const found = Object.keys(fixed).length
    ? generateNodePositionsForceAnchored(all, draft.links, draft.nodes, fixed)
    : generateNodePositionsForce(all, draft.links, draft.nodes);
  return { ...draft, positions: { ...found, ...fixed } };
};

// ---------- nodes ----------

const taken = (draft) =>
  new Set([
    ...draft.nodes.map((n) => n.name),
    ...draft.externals.map((e) => e.name),
    ...podsOf(draft).map((p) => p.name),
  ]);

const freeName = (draft, prefix) => {
  const names = taken(draft);
  for (let i = 1; ; i += 1) if (!names.has(`${prefix}${i}`)) return `${prefix}${i}`;
};

const PREFIX = { router: 'r', switch: 'sw', host: 'h' };
const GIVEN_NAME = /^(r|sw|h|n)\d+$/;
const OUTSIDE = 'External Network';

// The name what comes from the palette will have, null being the external
// network.
export const nextName = (draft, driver) => {
  if (driver) return freeName(draft, PREFIX[driver.type] || 'n');
  const names = taken(draft);
  let name = OUTSIDE;
  for (let i = 2; names.has(name); i += 1) name = `${OUTSIDE} ${i}`;
  return name;
};

// Adds a node of a driver at a point. Answers the draft and the pod to select.
export const addNode = (draft, driver, at, { drivers, images } = {}) => {
  const name = nextName(draft, driver);
  const node = { name, image: imageFor(drivers, driver, images), driver: driver.name };
  return {
    draft: {
      ...draft,
      nodes: [...draft.nodes, node],
      positions: { ...draft.positions, [`${name}-0`]: at },
    },
    id: `${name}-0`,
  };
};

export const addExternal = (draft, at) => {
  const name = nextName(draft, null);
  return {
    draft: {
      ...draft,
      externals: [...draft.externals, { name, intf: '' }],
      positions: { ...draft.positions, [name]: at },
    },
    id: name,
  };
};

const COPY_STEP = 80;

// The same node again beside it, with its replicas and none of its links.
export const duplicateNode = (draft, name) => {
  const node = draft.nodes.find((n) => n.name === name);
  if (!node) return { draft, id: null };
  const copy = { ...node, name: freeName(draft, name.replace(/\d+$/, '')) };
  const positions = { ...draft.positions };
  podNames(node).forEach((pod, i) => {
    const p = draft.positions[pod] || { x: 0, y: 0 };
    positions[`${copy.name}-${i}`] = { x: p.x + COPY_STEP, y: p.y + COPY_STEP };
  });
  return { draft: { ...draft, nodes: [...draft.nodes, copy], positions }, id: `${copy.name}-0` };
};

// The problem with a node's new name, '' when there is none.
export const nameProblem = (draft, name, old) => {
  if (!name) return 'A node needs a name.';
  if (!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name)) {
    return 'Lowercase letters, digits and dashes, with no dash at either end.';
  }
  if (name === EXTERNAL) return `'${EXTERNAL}' is kept for the external network.`;
  if (name !== old && draft.nodes.some((n) => n.name === name)) return `${name} is there already.`;
  return '';
};

const isBlank = (v) =>
  v === undefined ||
  v === null ||
  v === '' ||
  v === false ||
  (Array.isArray(v) && v.length === 0) ||
  (isObject(v) && Object.keys(v).length === 0);

// Renames ids in the links and the positions, a null taking them away.
const moveIds = (draft, ids) => {
  const now = (id) => (ids.has(id) ? ids.get(id) : id);
  return {
    ...draft,
    links: draft.links
      .filter((l) => now(l.node) !== null && now(l.peerNode) !== null)
      .map((l) => ({ ...l, node: now(l.node), peerNode: now(l.peerNode) })),
    positions: Object.fromEntries(
      Object.entries(draft.positions)
        .filter(([id]) => now(id) !== null)
        .map(([id, p]) => [now(id), p])
    ),
  };
};

// Changes fields of a node. A new name goes with its links, fewer replicas
// lose theirs, more wait to be put on the map, and another driver names the interfaces its own way and brings
// its image when the node had the old one's.
export const updateNode = (draft, name, patch, { drivers, images } = {}) => {
  const was = draft.nodes.find((n) => n.name === name);
  if (!was) return draft;
  const node = { ...was };
  for (const [field, value] of Object.entries(patch)) {
    if (isBlank(value) && field !== 'name' && field !== 'image') delete node[field];
    else node[field] = value;
  }
  if (replicasOf(node) === 1) delete node.replicas;
  if (patch.driver && patch.driver !== was.driver) {
    // The driver gives the type.
    delete node.type;
    if (patch.image === undefined && givenImage(was, { drivers, images })) {
      node.image = imageFor(drivers, driverNamed(drivers, patch.driver), images);
    }
  }
  const ids = new Map();
  const pods = podNames(node);
  podNames(was).forEach((pod, i) => ids.set(pod, pods[i] ?? null));
  let next = moveIds({ ...draft, nodes: draft.nodes.map((n) => (n === was ? node : n)) }, ids);
  if (node.driver !== was.driver) {
    next = renameInterfaces(next, node, namingOf(drivers, was), namingOf(drivers, node));
  }
  return next;
};

// Gives each interface of a node the name its new driver would.
const renameInterfaces = (draft, node, before, after) => {
  let links = draft.links;
  for (const pod of podNames(node)) {
    const kept = (name) =>
      fitsNaming(name, after) &&
      (before?.template === after?.template || !fitsNaming(name, before) || !before?.template);
    const used = new Set([...usedOn({ links }, pod)].filter(kept));
    const rename = (name) => {
      if (!name || kept(name)) return name;
      const free = nextInterface(used, after);
      if (free) used.add(free);
      return free || name;
    };
    links = links.map((l) => {
      const local = l.node === pod ? rename(l.localIntf) : l.localIntf;
      const peer = l.peerNode === pod ? rename(l.peerIntf) : l.peerIntf;
      return local === l.localIntf && peer === l.peerIntf
        ? l
        : { ...l, localIntf: local, peerIntf: peer };
    });
  }
  return { ...draft, links };
};

export const updateExternal = (draft, name, patch) => {
  const was = externalNamed(draft, name);
  if (!was) return draft;
  const now = { ...was, ...patch };
  if (patch.name) delete now.unnamed;
  else if (now.unnamed) now.name = unnamedAs(now.intf);
  const next = { ...draft, externals: draft.externals.map((e) => (e === was ? now : e)) };
  return now.name === name ? next : moveIds(next, new Map([[name, now.name]]));
};

// Moves what is on the graph, by its id there.
export const moveTo = (draft, positions) => {
  const own = Object.entries(positions).filter(([id]) => !isAnnotationId(id));
  const next = own.length
    ? { ...draft, positions: { ...draft.positions, ...Object.fromEntries(own) } }
    : draft;
  if (own.length === Object.keys(positions).length) return next;
  return {
    ...next,
    annotations: draft.annotations.map((a) => {
      const at = positions[ANNOTATION_PREFIX + a.id];
      return at ? { ...a, x: Math.round(at.x), y: Math.round(at.y) } : a;
    }),
  };
};

// Where something is on the graph, by its id there.
export const placeOf = (draft, id) =>
  isAnnotationId(id) ? annotationOf(draft, id) : draft.positions[id];

// Takes away what is selected: a pod takes its whole node, since its replicas
// are one, and each its links.
export const remove = (draft, { ids = [], links = [] }) => {
  const nodes = new Set(ids.map((id) => nodeOfPod(draft, id)?.name).filter(Boolean));
  const gone = new Map();
  for (const n of draft.nodes) if (nodes.has(n.name)) podNames(n).forEach((p) => gone.set(p, null));
  for (const e of draft.externals) if (ids.includes(e.name)) gone.set(e.name, null);
  return moveIds(
    {
      ...draft,
      nodes: draft.nodes.filter((n) => !nodes.has(n.name)),
      externals: draft.externals.filter((e) => !gone.has(e.name)),
      links: draft.links.filter((l) => !links.includes(l.key)),
      annotations: draft.annotations.filter((a) => !ids.includes(ANNOTATION_PREFIX + a.id)),
    },
    gone
  );
};

// ---------- annotations ----------

// The annotation of an id of the graph, null for anything else.
export const annotationOf = (draft, id) =>
  (isAnnotationId(id) && draft.annotations.find((a) => ANNOTATION_PREFIX + a.id === id)) || null;

export const shapeName = (annotation) => SHAPES[annotation.type];

// Draws one in a rectangle of the graph. Answers the draft and its id there.
export const addAnnotation = (draft, type, rect) => {
  const id = newAnnotationId();
  return {
    draft: { ...draft, annotations: [...draft.annotations, { id, type, ...rect }] },
    id: ANNOTATION_PREFIX + id,
  };
};

// How the graph names what the layout keeps with a dash.
const KEPT_AS = { textSize: 'text_size', textAnchor: 'text_anchor' };

// Changes one, as its bar and its resizer say it. What was there already is no
// change, a text is told twice when its field goes.
export const updateAnnotation = (draft, id, patch) => {
  const was = annotationOf(draft, id);
  if (!was) return draft;
  const now = { ...was };
  for (const [name, value] of Object.entries(patch)) {
    const field = KEPT_AS[name] || name;
    if (isBlank(value)) delete now[field];
    else now[field] = value;
  }
  const same = [...Object.keys(was), ...Object.keys(now)].every((f) => was[f] === now[f]);
  return same
    ? draft
    : { ...draft, annotations: draft.annotations.map((a) => (a === was ? now : a)) };
};

// Behind or in front of the other annotations.
export const orderAnnotation = (draft, id, where) =>
  updateAnnotation(draft, id, {
    z: orderPast(
      draft.annotations.map((a) => a.z || 0),
      where
    ),
  });

// What a delete may take of a selection, a locked annotation stays.
export const deletable = (draft, { ids, links }) => ({
  ids: ids.filter((id) => !annotationOf(draft, id)?.locked),
  links,
});

// ---------- what is missing and what would be lost ----------

const many = (n, one) => `${n} ${one}${n === 1 ? '' : 's'}`;

// The pods of a node that are not on the map yet, in order.
export const unplacedOf = (draft, node) => podNames(node).filter((pod) => !draft.positions[pod]);

// What a lab half drawn lacks, none of which keeps it from being deployed: the
// pods on the map with no link, the nodes with pods to put on it, and the
// external networks nothing is linked to. A pod that has none in the lab that
// runs, was, lacks nothing.
export const gapsOf = (draft, was = emptyDraft()) => {
  const linked = new Set(draft.links.flatMap((l) => [l.node, l.peerNode]));
  const joined = new Set(was.links.flatMap((l) => [l.node, l.peerNode]));
  const lone = new Set(
    podsOf(was)
      .map((p) => p.name)
      .filter((name) => !joined.has(name))
  );
  return {
    alone: podsOf(draft).filter(
      (p) => draft.positions[p.name] && !linked.has(p.name) && !lone.has(p.name)
    ),
    unplaced: draft.nodes
      .map((node) => ({ node, pods: unplacedOf(draft, node) }))
      .filter((u) => u.pods.length > 0),
    outside: draft.externals.filter((e) => !linked.has(e.name)),
  };
};

// The links a node loses with fewer replicas.
export const linksPast = (draft, node, replicas) => {
  const gone = new Set(podNames(node).slice(replicas));
  return draft.links.filter((l) => gone.has(l.node) || gone.has(l.peerNode)).length;
};

// Whether somebody wrote something in a node or a link past what it came with.
const isTouched = (node, context) =>
  Object.keys(node).some((f) => !['name', 'image', 'driver', 'replicas'].includes(f)) ||
  !GIVEN_NAME.test(node.name) ||
  !givenImage(node, context);
const TYPED = ['localIp', 'peerIp', 'name', 'delay', 'jitter', 'loss', 'bandwidth', 'mtu'];
const isWritten = (link) => TYPED.some((f) => !isBlank(link[f]));

// What deleting a selection takes besides itself, a line each, none when there
// is nothing to ask about.
export const lossOf = (draft, { ids = [], links = [] }, context) => {
  const nodes = draft.nodes.filter((n) => podNames(n).some((p) => ids.includes(p)));
  const kept = new Set(remove(draft, { ids, links }).links.map((l) => l.key));
  const along = draft.links.filter((l) => !kept.has(l.key) && !links.includes(l.key));
  const lines = nodes
    .filter((n) => replicasOf(n) > 1)
    .map((n) => `All ${replicasOf(n)} replicas of ${n.name} go.`);
  if (along.length) {
    lines.push(`${many(along.length, 'link')} ${along.length === 1 ? 'goes' : 'go'} too.`);
  }
  const touched = [
    ...nodes.filter((n) => isTouched(n, context)),
    ...draft.externals.filter((e) => ids.includes(e.name) && e.intf),
  ].map((n) => n.name);
  if (touched.length) {
    lines.push(
      `What was set on ${touched.length > 3 ? many(touched.length, 'node') : touched.join(', ')} is lost.`
    );
  }
  const written = draft.links.filter((l) => links.includes(l.key) && isWritten(l)).length;
  if (written)
    lines.push(`What was written on ${links.length === 1 ? 'it' : 'the links'} is lost.`);
  const noted = ids.filter((id) => annotationOf(draft, id)?.text).length;
  if (noted) {
    const what = ids.length + links.length === 1 ? 'it' : many(noted, 'annotation');
    lines.push(`What was written on ${what} is lost.`);
  }
  return lines;
};

// What a selection is called when it is asked about.
export const nameOfPicked = (draft, { ids = [], links = [] }) => {
  const drawn = ids.map((id) => annotationOf(draft, id)).filter(Boolean);
  const nodes = new Set(
    ids.filter((id) => !isAnnotationId(id)).map((id) => nodeOfPod(draft, id)?.name || id)
  );
  if (nodes.size + links.length + drawn.length === 1) {
    if (drawn.length) return `this ${shapeName(drawn[0])}`;
    return nodes.size ? [...nodes][0] : 'this link';
  }
  return listed([
    [nodes.size, 'node'],
    [links.length, 'link'],
    [drawn.length, 'annotation'],
  ]);
};

// Counts as a phrase, without the ones there are none of.
export const listed = (counts) =>
  counts
    .filter(([n]) => n)
    .map(([n, one]) => many(n, one))
    .join(', ')
    .replace(/, ([^,]*)$/, ' and $1');

// ---------- applied configuration ----------

// A row of a pod's history, by what tells it from any other.
export const rowKey = ({ pod, id }) => `${pod} ${id}`;
const rowOf = (entry) => ({ pod: entry.pod_name, id: entry.id });

// The actions that shape an interface. On the end of a link they are the
// link's, as the backend has it, and not part of the node's configuration.
const SHAPING = new Set(['add_qdisc', 'del_qdisc']);

// The rows applied on a pod that are its configuration, and how many more
// are the shaping of its links.
export const rowsOf = (start, pod) => {
  const all = (start?.rows || []).filter((r) => r.pod_name === pod);
  const ends = usedOn(start.draft, pod);
  const rows = all.filter(
    (r) => !SHAPING.has(r.action_type) || !r.action?.iface || !ends.has(r.action.iface)
  );
  return { rows, ofLinks: all.length - rows.length };
};

// Whether a pod that runs keeps its configuration in the draft: it is still
// there, and with the driver it has. Another driver starts with none.
export const keepsRows = (draft, start, pod, drivers) => {
  const was = start?.runs ? nodeOfPod(start.draft, pod) : null;
  const now = nodeOfPod(draft, pod);
  return !!was && !!now && driverOf(drivers, was)?.name === driverOf(drivers, now)?.name;
};

// The marks of a draft that count: of rows that are there, on pods that keep
// their configuration.
export const takenOf = (draft, start, drivers) => {
  if (!start?.runs || start.fixed || !draft.removed?.length) return [];
  const there = new Set(
    podsOf(start.draft).flatMap((p) => rowsOf(start, p.name).rows.map((r) => rowKey(rowOf(r))))
  );
  const kept = new Map();
  const keeps = (pod) => {
    if (!kept.has(pod)) kept.set(pod, keepsRows(draft, start, pod, drivers));
    return kept.get(pod);
  };
  return draft.removed.filter((r) => there.has(rowKey(r)) && keeps(r.pod));
};

// Marks rows to be taken away, or takes the marks back. restart marks them
// to go by a restart of their pod, whatever undoes them.
export const markRows = (draft, rows, on, restart = false) => {
  const keys = new Set(rows.map(rowKey));
  const had = draft.removed || [];
  const rest = had.filter((r) => !keys.has(rowKey(r)));
  if (!on) return rest.length === had.length ? draft : { ...draft, removed: rest };
  const marks = rows.map(({ pod, id }) => (restart ? { pod, id, restart: true } : { pod, id }));
  const same =
    rest.length + marks.length === had.length &&
    marks.every((m) => had.some((r) => rowKey(r) === rowKey(m) && !!r.restart === !!m.restart));
  return same ? draft : { ...draft, removed: [...rest, ...marks] };
};

// The draft without the marks of rows that are not there any more, itself
// when it had none.
export const withRowsOf = (draft, rows) => {
  const had = draft.removed || [];
  const there = new Set((rows || []).map((r) => rowKey(rowOf(r))));
  const left = had.filter((r) => there.has(rowKey(r)));
  if (left.length === had.length && draft.removed) return draft;
  return { ...draft, removed: left };
};

// ---------- links ----------

// Why a link cannot start or end at an id of the graph, '' when it can.
export const endProblem = (draft, id, drivers) =>
  externalNamed(draft, id) ||
  nextInterface(usedOn(draft, id), namingOf(drivers, nodeOfPod(draft, id)))
    ? ''
    : `Every interface of ${id} is in use.`;

// Joins two ids of the graph on their next free interfaces. Answers the draft
// and the new link's key, or why it cannot be.
export const addLink = (draft, a, b, drivers) => {
  const ends = [a, b].map((id) => ({ id, external: externalNamed(draft, id) }));
  if (ends.every((e) => e.external)) {
    return { draft, problem: 'An external network joins a node, not another network.' };
  }
  const problem = endProblem(draft, a, drivers) || endProblem(draft, b, drivers);
  if (problem) return { draft, problem };
  const link = { key: newKey() };
  for (const [i, [side, intf]] of [
    [0, ['node', 'localIntf']],
    [1, ['peerNode', 'peerIntf']],
  ]) {
    const { id, external } = ends[i];
    link[side] = id;
    if (external) {
      link[intf] = external.intf;
      continue;
    }
    link[intf] = nextInterface(usedOn(draft, id), namingOf(drivers, nodeOfPod(draft, id)));
  }
  link.localIp = '';
  link.peerIp = '';
  return { draft: { ...draft, links: [...draft.links, link] }, key: link.key };
};

export const updateLink = (draft, key, patch) => ({
  ...draft,
  links: draft.links.map((l) => {
    if (l.key !== key) return l;
    const out = { ...l, ...patch };
    for (const f of Object.keys(patch)) {
      if (f !== 'localIp' && f !== 'peerIp' && isBlank(out[f])) delete out[f];
    }
    return out;
  }),
});
