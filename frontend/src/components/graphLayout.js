// Where the nodes of a graph go when nobody placed them.
import {
  forceSimulation,
  forceManyBody,
  forceLink,
  forceCenter,
  forceCollide,
  forceX,
  forceY,
} from 'd3-force';
import { NODE_SIZE } from './CustomNode';

export const resolvePodName = (name, nodes) => {
  const matchingNode = nodes.find((n) => n.name === name);
  if (!matchingNode) return name;

  if ((matchingNode.replicas || 1) > 1) {
    console.warn(`⚠️ Ambiguous reference: '${name}' has multiple replicas. Use '${name}-N'`);
    return null; // or throw error
  }

  return `${name}-0`;
};

// Force-directed initial layout (d3-force): nodes repel each other and links
// act as springs, so the topology untangles from the centre outward. A weak
// per-type horizontal bias keeps the router/switch/host grouping of the grid
// layout. Run headless to convergence and frozen, so the result is static and
// deterministic for a given graph (no live physics, drag/save unaffected).
// Shared force-layout configuration. No per-type lanes (those forced same-type
// nodes into a single column and made the graph grow tall). Instead a stronger
// vertical centring than horizontal biases the layout to spread sideways, which
// fits wide screens, and repulsion/link distance scale with node count so large
// topologies do not clump. Initial positions are a deterministic ring around the
// centre so the result is reproducible.
const buildForceSim = (pods, links, originalNodes, initRadius) => {
  const N = pods.length;
  // Sort by id so the initial ring placement depends only on the graph
  // structure, not on the order the caller passed the nodes in. This makes
  // the layout identical whether it is computed from import placeholders or
  // from the deployed pods, so the import view matches the post-refresh view.
  const ordered = [...pods].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const simNodes = ordered.map((p, i) => {
    const a = (2 * Math.PI * i) / N;
    return { id: p.name, type: p.type, x: initRadius * Math.cos(a), y: initRadius * Math.sin(a) };
  });
  const idSet = new Set(simNodes.map((n) => n.id));

  // Resolve link endpoints to pod ids; keep only links whose both ends exist
  // (transient modify states can reference pods that are not present yet).
  const names = pods.map((p) => p.name);
  const simLinks = (links || [])
    .map((l) => {
      const s = names.includes(l.node) ? l.node : resolvePodName(l.node, originalNodes);
      const t = names.includes(l.peerNode) ? l.peerNode : resolvePodName(l.peerNode, originalNodes);
      return { source: s, target: t };
    })
    .filter((l) => l.source && l.target && idSet.has(l.source) && idSet.has(l.target));

  const charge = Math.max(-1500, -(300 + 20 * N)); // more nodes -> more repulsion
  const linkDistance = Math.min(260, 110 + 3 * N);

  const sim = forceSimulation(simNodes)
    .force('charge', forceManyBody().strength(charge))
    // High link strength makes each subnet cling tightly around its switch
    // so the groups stay coherent and do not interleave with one another.
    .force(
      'link',
      forceLink(simLinks)
        .id((d) => d.id)
        .distance(linkDistance)
        .strength(0.75)
    )
    .force('center', forceCenter(0, 0))
    .force('collide', forceCollide(NODE_SIZE * 0.9))
    .force('y', forceY(0).strength(0.13)) // vertical centring -> stays short
    .force('x', forceX(0).strength(0.045)); // weak horizontal centring -> spreads wide

  const byId = new Map(simNodes.map((n) => [n.id, n]));
  return { sim, simNodes, byId };
};

// Headless force layout: run to convergence and return final positions.
export const generateNodePositionsForce = (pods, links = [], originalNodes = []) => {
  if (!pods || pods.length === 0) return {};
  const { sim, simNodes } = buildForceSim(pods, links, originalNodes, 40);
  sim.stop();
  const ticks = Math.min(400, Math.max(150, pods.length * 6));
  for (let i = 0; i < ticks; i++) sim.tick();
  const positions = {};
  for (const n of simNodes) positions[n.id] = { x: Math.round(n.x), y: Math.round(n.y) };
  return positions;
};

// Like generateNodePositionsForce, but keeps the existing nodes pinned and only
// settles the new ones into the layout, so a modify blends new nodes into the
// organic arrangement instead of stacking them in a fixed grid. Existing nodes
// hold their exact positions (fx/fy); each new node is seeded near its pinned
// link neighbours (or same-name replicas / same-type nodes when it has none, as
// with a scale-up) and the simulation places it among them, respecting links
// and avoiding overlaps. `allPods` items are { name, type, baseName };
// `fixedPositions` maps a pinned node's name to { x, y }.
export const generateNodePositionsForceAnchored = (
  allPods,
  links,
  originalNodes,
  fixedPositions
) => {
  const newPods = allPods.filter((p) => !fixedPositions[p.name]);
  if (newPods.length === 0) return {};

  const centroid = (pts) =>
    pts.length === 0
      ? null
      : {
          x: pts.reduce((a, p) => a + p.x, 0) / pts.length,
          y: pts.reduce((a, p) => a + p.y, 0) / pts.length,
        };
  const center = centroid(Object.values(fixedPositions)) || { x: 0, y: 0 };

  const N = allPods.length;
  const nameSet = new Set(allPods.map((p) => p.name));
  const simLinks = (links || [])
    .map((l) => {
      const s = nameSet.has(l.node) ? l.node : resolvePodName(l.node, originalNodes);
      const t = nameSet.has(l.peerNode) ? l.peerNode : resolvePodName(l.peerNode, originalNodes);
      return { source: s, target: t };
    })
    .filter((l) => l.source && l.target && nameSet.has(l.source) && nameSet.has(l.target));

  // Seed each new node near an anchor so the simulation converges next to where
  // it belongs: pinned link neighbours first, then same-name replicas, then
  // same-type nodes, then the cluster centre. A small ring offset by index
  // breaks symmetry deterministically.
  const seed = {};
  const anchorOf = {};
  newPods.forEach((p, i) => {
    const nbrs = [];
    for (const l of simLinks) {
      if (l.source === p.name && fixedPositions[l.target]) nbrs.push(fixedPositions[l.target]);
      if (l.target === p.name && fixedPositions[l.source]) nbrs.push(fixedPositions[l.source]);
    }
    const sameName = allPods
      .filter((q) => q.baseName === p.baseName && fixedPositions[q.name])
      .map((q) => fixedPositions[q.name]);
    const sameType = allPods
      .filter((q) => q.type === p.type && fixedPositions[q.name])
      .map((q) => fixedPositions[q.name]);
    const anchor = centroid(nbrs) || centroid(sameName) || centroid(sameType) || center;
    anchorOf[p.name] = anchor;
    const a = (2 * Math.PI * i) / newPods.length;
    seed[p.name] = { x: anchor.x + 40 * Math.cos(a), y: anchor.y + 40 * Math.sin(a) };
  });

  const simNodes = allPods.map((p) => {
    const fixed = fixedPositions[p.name];
    if (fixed) return { id: p.name, x: fixed.x, y: fixed.y, fx: fixed.x, fy: fixed.y };
    const anchor = anchorOf[p.name];
    return { id: p.name, x: seed[p.name].x, y: seed[p.name].y, ax: anchor.x, ay: anchor.y };
  });

  const charge = Math.max(-1500, -(300 + 20 * N));
  const linkDistance = Math.min(260, 110 + 3 * N);
  const sim = forceSimulation(simNodes)
    .force('charge', forceManyBody().strength(charge))
    .force(
      'link',
      forceLink(simLinks)
        .id((d) => d.id)
        .distance(linkDistance)
        .strength(0.75)
    )
    // Stronger separation than the global layout: the anchor pull clusters new
    // nodes together, so a wider radius and extra iterations keep them from
    // landing on top of each other or an existing node.
    .force('collide', forceCollide(NODE_SIZE * 1.15).iterations(2))
    // Pull each free node toward its own anchor (its neighbours / same-type
    // cluster), so a node with no links stays by its group instead of drifting
    // off under repulsion. Pinned nodes ignore this through fx/fy.
    .force('x', forceX((d) => d.ax ?? center.x).strength(0.15))
    .force('y', forceY((d) => d.ay ?? center.y).strength(0.15));

  sim.stop();
  const ticks = Math.min(400, Math.max(150, N * 6));
  for (let i = 0; i < ticks; i++) sim.tick();

  // forceCollide splits each overlap between both nodes, but pinned nodes can't
  // move and discard their half, so a new node can stay pressed against one.
  // Final pass: push every new node fully clear of every other node (pinned
  // nodes hold, new nodes yield). Deterministic, no randomness.
  const MIN_DIST = NODE_SIZE * 2;
  for (let pass = 0; pass < 60; pass++) {
    let moved = false;
    for (const a of simNodes) {
      if (fixedPositions[a.id]) continue;
      for (const b of simNodes) {
        if (a === b) continue;
        let dx = a.x - b.x;
        let dy = a.y - b.y;
        let d = Math.hypot(dx, dy);
        if (d >= MIN_DIST) continue;
        if (d === 0) {
          dx = 1;
          dy = 0;
          d = 1;
        }
        const share = fixedPositions[b.id] ? 1 : 0.5;
        const push = ((MIN_DIST - d) / d) * share;
        a.x += dx * push;
        a.y += dy * push;
        moved = true;
      }
    }
    if (!moved) break;
  }

  const byId = new Map(simNodes.map((n) => [n.id, n]));
  const positions = {};
  for (const p of newPods) {
    const n = byId.get(p.name);
    positions[p.name] = { x: Math.round(n.x), y: Math.round(n.y) };
  }
  return positions;
};
