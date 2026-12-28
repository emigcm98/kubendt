import React, { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import Modal from 'react-modal';
import { useNodesState, useEdgesState, ReactFlowProvider } from 'reactflow';
import 'reactflow/dist/style.css';
import { ReactComponent as SearchIcon } from '../assets/images/icons/search.svg';
import { ReactComponent as WarningIcon } from '../assets/images/icons/warning.svg';
import {
  forceSimulation,
  forceManyBody,
  forceLink,
  forceCenter,
  forceCollide,
  forceX,
  forceY,
} from 'd3-force';
import PodInfoPanel from './PodInfoPanel';
import ExternalNodeInfoPanel from './ExternalNodeInfoPanel';
import LinkInfoPanel from './LinkInfoPanel';
import TopologyInputModal from './TopologyInputModal';
import PodInteractiveShellModal from './PodInteractiveShellModal';
import PodLogsModal from './PodLogsModal';
import CapturePanel from './CapturePanel';
import TCPanel from './TCPanel';
import TracePanel from './TracePanel';
import IperfPanel from './IperfPanel';
import { ReactComponent as PcapIcon } from '../assets/images/icons/pcap.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as LogsIcon } from '../assets/images/icons/logs.svg';
import { ReactComponent as UploadIcon } from '../assets/images/icons/upload.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { ReactComponent as EditIcon } from '../assets/images/icons/edit.svg';
import { ReactComponent as SlidersIcon } from '../assets/images/icons/sliders.svg';
import { ReactComponent as GaugeIcon } from '../assets/images/icons/gauge.svg';
import { ReactComponent as SaveIcon } from '../assets/images/icons/save.svg';
import { ReactComponent as DownloadIcon } from '../assets/images/icons/download.svg';
import { ReactComponent as ImageIcon } from '../assets/images/icons/image.svg';
import { ReactComponent as ChevronDownIcon } from '../assets/images/icons/chevron-down.svg';
import { ReactComponent as FileIcon } from '../assets/images/icons/file.svg';
import { pictureToPng, pictureToPdf, svgDataUrl } from './graphPicture';
import { topologyFile } from './topologyExport';
import InnerGraph from './InnerGraph';
import { useLayout, isAnnotationId, nodeToAnnotation } from './useLayout';
import LoadingOverlay from './LoadingOverlay';
import './NetworkGraph.css';
import { NODE_SIZE } from './CustomNode';
import ResultDialog from './ResultDialog';
import AlertModal from './AlertModal';
import DeleteExtrasCheckboxes from './DeleteExtrasCheckboxes';
import { podLogTailsText } from './podLogTails';
import ErrorModal from './ErrorModal';
import { API_BASE_URL } from '../config';
import { iconOf, specType } from './nodeIcons';
import AddLinkDialog from './AddLinkDialog';
import { fitsNaming, namingText, usedInterfaces } from './addLink';

Modal.setAppElement('#root');

const RELOAD_TIME = 60;
const MIN_TOPOLOGY_FETCH_GAP_MS = 1500;
const OP_LOCK_POLL_MS = 5000; // cheap lock-status poll while an op runs
const MAX_REPLICAS = 128; // matches backend types.MaxReplicas

// Mirror of backend/types/types.go, enforced client-side too so typos
// (e.g. 'typee', 'replicaas') surface with a clear error before submit.
const NODE_SPEC_FIELDS = new Set([
  'name',
  'image',
  'type',
  'shellMode',
  'privileged',
  'replicas',
  'commands',
  'readiness',
  'env',
  'mounts',
  'devices',
  'driver',
  'icon',
  'terminationGracePeriodSeconds',
  'nodeSelector',
  'nodeName',
  'expose',
]);
const EXPOSE_SPEC_FIELDS = new Set(['port', 'protocol']);
const UPDATE_FIELDS = new Set(['nodes', 'links']);
const LINK_SPEC_FIELDS = new Set([
  'localIntf',
  'node',
  'peerNode',
  'peerIntf',
  'uid',
  'localIp',
  'peerIp',
  'peerLabel',
  'name',
  'delay',
  'jitter',
  'loss',
  'bandwidth',
  'mtu',
  'kind',
]);
const MOUNT_SPEC_FIELDS = new Set(['file', 'mountTo', 'sensitive']);
const DEVICE_SPEC_FIELDS = new Set(['path']);
const CONFIGURE_TARGET_FIELDS = new Set(['pod', 'actions']);
const CONFIGURE_LINK_FIELDS = new Set([
  'node',
  'localIntf',
  'peerNode',
  'peerIntf',
  'shaping',
  'symmetric',
  'reverse',
  'remove',
  'mtu',
  'kind',
]);
const SCALE_SPEC_FIELDS = new Set(['name', 'replicas']);

const ensureAllowedFields = (obj, allowed, label) => {
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return;
  for (const key of Object.keys(obj)) {
    if (!allowed.has(key)) {
      throw new Error(
        `Unknown field '${key}' in ${label}. Allowed fields: ${[...allowed].join(', ')}.`
      );
    }
  }
};

const isPlainObject = (v) => !!v && typeof v === 'object' && !Array.isArray(v);
const isNonEmptyString = (v) => typeof v === 'string' && v.trim().length > 0;

// Type-strict validation of a NodeSpec, shared by import and modify.add.
// With changes the node is an entry of a modify's 'update', which names only
// what it changes.
const validateNodeSpecFields = (node, label, changes = false) => {
  if (!isPlainObject(node)) throw new Error(`${label}: must be an object.`);
  ensureAllowedFields(node, NODE_SPEC_FIELDS, label);

  for (const f of changes && node.image === undefined ? ['name'] : ['name', 'image']) {
    if (!isNonEmptyString(node[f])) throw new Error(`${label}: '${f}' must be a non-empty string.`);
  }
  // A node names its type, its driver or both; the driver gives the type.
  if (!changes && node.type === undefined && !isNonEmptyString(node.driver)) {
    throw new Error(`${label}: name its 'type' or its 'driver'.`);
  }
  if (node.type !== undefined && !['host', 'router', 'switch'].includes(node.type)) {
    throw new Error(`${label}: invalid type '${node.type}'. Must be 'host', 'router' or 'switch'.`);
  }
  if (node.replicas !== undefined && node.replicas !== null) {
    if (!Number.isInteger(node.replicas) || node.replicas < 1 || node.replicas > MAX_REPLICAS) {
      throw new Error(
        `${label}: 'replicas' must be an integer between 1 and ${MAX_REPLICAS} (got ${JSON.stringify(node.replicas)}).`
      );
    }
  }
  if (node.privileged !== undefined && typeof node.privileged !== 'boolean') {
    throw new Error(`${label}: 'privileged' must be a boolean.`);
  }
  if (
    node.terminationGracePeriodSeconds !== undefined &&
    node.terminationGracePeriodSeconds !== null
  ) {
    if (
      !Number.isInteger(node.terminationGracePeriodSeconds) ||
      node.terminationGracePeriodSeconds < 1
    ) {
      throw new Error(
        `${label}: 'terminationGracePeriodSeconds' must be an integer >= 1 (got ${JSON.stringify(node.terminationGracePeriodSeconds)}).`
      );
    }
  }
  for (const f of ['shellMode', 'driver', 'icon', 'nodeName']) {
    if (node[f] !== undefined && node[f] !== null && typeof node[f] !== 'string') {
      throw new Error(`${label}: '${f}' must be a string.`);
    }
  }
  if (node.nodeSelector !== undefined && node.nodeSelector !== null) {
    if (
      !isPlainObject(node.nodeSelector) ||
      !Object.values(node.nodeSelector).every((v) => typeof v === 'string')
    ) {
      throw new Error(`${label}: 'nodeSelector' must be an object with string values.`);
    }
  }
  if (node.commands !== undefined && node.commands !== null) {
    if (!Array.isArray(node.commands) || !node.commands.every((c) => typeof c === 'string')) {
      throw new Error(`${label}: 'commands' must be an array of strings.`);
    }
  }
  if (node.readiness !== undefined && node.readiness !== null) {
    if (!Array.isArray(node.readiness) || !node.readiness.every((c) => typeof c === 'string')) {
      throw new Error(`${label}: 'readiness' must be an array of strings (a command).`);
    }
  }
  if (node.env !== undefined && node.env !== null) {
    if (!isPlainObject(node.env) || !Object.values(node.env).every((v) => typeof v === 'string')) {
      throw new Error(`${label}: 'env' must be an object with string values.`);
    }
  }
  if (node.mounts !== undefined && node.mounts !== null) {
    if (!Array.isArray(node.mounts)) throw new Error(`${label}: 'mounts' must be an array.`);
    node.mounts.forEach((m, mi) => {
      const ml = `${label}.mounts[${mi}]`;
      if (!isPlainObject(m)) throw new Error(`${ml}: must be an object.`);
      ensureAllowedFields(m, MOUNT_SPEC_FIELDS, ml);
      if (!isNonEmptyString(m.file)) throw new Error(`${ml}: 'file' must be a non-empty string.`);
      if (!isNonEmptyString(m.mountTo))
        throw new Error(`${ml}: 'mountTo' must be a non-empty string.`);
      if (m.sensitive !== undefined && typeof m.sensitive !== 'boolean') {
        throw new Error(`${ml}: 'sensitive' must be a boolean.`);
      }
    });
  }
  if (node.expose !== undefined && node.expose !== null) {
    if (!Array.isArray(node.expose)) throw new Error(`${label}: 'expose' must be an array.`);
    node.expose.forEach((e, ei) => {
      const el = `${label}.expose[${ei}]`;
      if (!isPlainObject(e)) throw new Error(`${el}: must be an object.`);
      ensureAllowedFields(e, EXPOSE_SPEC_FIELDS, el);
      if (!Number.isInteger(e.port) || e.port < 1 || e.port > 65535) {
        throw new Error(`${el}: 'port' must be a number from 1 to 65535.`);
      }
      if (e.protocol !== undefined && !['tcp', 'udp'].includes(String(e.protocol).toLowerCase())) {
        throw new Error(`${el}: 'protocol' must be tcp or udp.`);
      }
    });
  }
  if (node.devices !== undefined && node.devices !== null) {
    if (!Array.isArray(node.devices)) throw new Error(`${label}: 'devices' must be an array.`);
    node.devices.forEach((d, di) => {
      const dl = `${label}.devices[${di}]`;
      if (!isPlainObject(d)) throw new Error(`${dl}: must be an object.`);
      ensureAllowedFields(d, DEVICE_SPEC_FIELDS, dl);
      if (!isNonEmptyString(d.path)) throw new Error(`${dl}: 'path' must be a non-empty string.`);
    });
  }
};

// Type-strict validation of a LinkSpec's fields, shared by import and modify's
// add. An update names one end of the link, the other if it wants.
const validateLinkSpecFields = (link, label, isUpdate = false) => {
  if (!isPlainObject(link)) throw new Error(`${label}: must be an object.`);
  ensureAllowedFields(link, LINK_SPEC_FIELDS, label);
  for (const f of ['node', 'localIntf', 'peerNode', 'peerIntf']) {
    if (isUpdate && f.startsWith('peer') && link[f] === undefined) continue;
    if (!isNonEmptyString(link[f])) throw new Error(`${label}: '${f}' must be a non-empty string.`);
  }
  if (link.uid !== undefined && link.uid !== null && !Number.isInteger(link.uid)) {
    throw new Error(`${label}: 'uid' must be an integer.`);
  }
  for (const f of ['peerLabel', 'name', 'delay', 'jitter', 'loss', 'bandwidth', 'kind']) {
    if (link[f] !== undefined && link[f] !== null && typeof link[f] !== 'string') {
      throw new Error(`${label}: '${f}' must be a string.`);
    }
  }
  if (link.mtu !== undefined && link.mtu !== null && !Number.isInteger(link.mtu)) {
    throw new Error(`${label}: 'mtu' must be an integer.`);
  }
  // An end's addresses: one string, or an array of them.
  for (const f of ['localIp', 'peerIp']) {
    const v = link[f];
    if (v === undefined || v === null || typeof v === 'string') continue;
    if (!Array.isArray(v) || !v.every((a) => typeof a === 'string')) {
      throw new Error(`${label}: '${f}' must be a string or an array of strings.`);
    }
  }
};

const parseGoDurationToSeconds = (durationText) => {
  if (!durationText || typeof durationText !== 'string') return null;

  const unitToSeconds = {
    h: 3600,
    m: 60,
    s: 1,
    ms: 0.001,
    us: 0.000001,
    µs: 0.000001,
    ns: 0.000000001,
  };

  const regex = /([+-]?\d+(?:\.\d+)?)(h|ms|us|µs|ns|m|s)/g;
  let totalSeconds = 0;
  let found = false;
  let match;

  while ((match = regex.exec(durationText)) !== null) {
    const value = Number(match[1]);
    const unit = match[2];
    const factor = unitToSeconds[unit];
    if (Number.isFinite(value) && factor !== undefined) {
      totalSeconds += value * factor;
      found = true;
    }
  }

  if (!found) return null;
  return Math.round(totalSeconds);
};

// Simple hash function for topology versioning
const hashTopology = (nodes, edges) => {
  const str = JSON.stringify({ nodes, edges });
  let hash = 0;
  for (let i = 0; i < str.length; i++) {
    const char = str.charCodeAt(i);
    hash = (hash << 5) - hash + char;
    hash = hash & hash; // Convert to 32-bit integer
  }
  return Math.abs(hash).toString(16);
};

const expandNodesIntoPods = (nodes) => {
  const pods = [];

  for (const node of nodes) {
    const count = node.replicas || 1;
    for (let i = 0; i < count; i++) {
      pods.push({
        ...node,
        name: `${node.name}-${i}`,
        baseName: node.name,
        replicaIndex: i,
      });
    }
  }

  return pods;
};

// Interfaces reserved platform-wide: eth0 is the primary CNI/management
// interface on every pod and lo is loopback. Neither can be a topology link
// interface (the backend rejects them too; this gives instant feedback).
// The external end names a worker's NIC instead, often eth0 itself, so
// there only lo is refused. dum<N> is the name of the loopbacks a router adds.
const RESERVED_IFACE_NAMES = new Set(['eth0', 'lo']);
const LOOPBACK_IFACE_RE = /^dum\d+$/;
const reservedOn = (endpoint, name) =>
  endpoint === 'external'
    ? name === 'lo'
    : RESERVED_IFACE_NAMES.has(name) || LOOPBACK_IFACE_RE.test(name);

// The node a link's end names, by its name or by its pod's (r1 or r1-0).
const specNamed = (nodes, endpoint) =>
  (Array.isArray(nodes) ? nodes : []).find((n) => n?.name === endpoint) ||
  (Array.isArray(nodes) ? nodes : []).find(
    (n) => typeof endpoint === 'string' && n?.name === endpoint.replace(/-\d+$/, '')
  );

const resolvePodName = (name, nodes) => {
  const matchingNode = nodes.find((n) => n.name === name);
  if (!matchingNode) return name;

  if ((matchingNode.replicas || 1) > 1) {
    console.warn(`⚠️ Ambiguous reference: '${name}' has multiple replicas. Use '${name}-N'`);
    return null; // or throw error
  }

  return `${name}-0`;
};

const normalizeInterfaces = (rawInterfacesData) => {
  const normalized = {};
  for (const pod in rawInterfacesData) {
    const podEntry = rawInterfacesData[pod];
    normalized[pod] = {
      internet: typeof podEntry.internet === 'string' ? podEntry.internet : false,
      interfaces: podEntry.interfaces || {},
    };
  }
  return normalized;
};

const generateNodePositions = (pods) => {
  const podPositions = {};
  const SPACING_X = 140;
  const SPACING_Y = 120;
  const GROUP_GAP = 100;

  // Horizontal layout: groups laid out left → right (routers | switches | hosts).
  // Each group fills a column block of roughly sqrt(N) rows, then wraps right.
  const placeGroup = (group, startX) => {
    if (group.length === 0) return startX;
    const rows = Math.ceil(Math.sqrt(group.length));
    const totalHeight = (rows - 1) * SPACING_Y;
    group.forEach((pod, i) => {
      const row = i % rows;
      const col = Math.floor(i / rows);
      podPositions[pod.name] = {
        x: startX + col * SPACING_X,
        y: row * SPACING_Y - totalHeight / 2 + 300,
      };
    });
    const cols = Math.ceil(group.length / rows);
    return startX + cols * SPACING_X + GROUP_GAP;
  };

  const routers = pods.filter((p) => p.type === 'router');
  const switchs = pods.filter((p) => p.type === 'switch' || p.type === 'external');
  const hosts = pods.filter((p) => p.type === 'host');

  let x = 50;
  x = placeGroup(routers, x);
  x = placeGroup(switchs, x);
  placeGroup(hosts, x);

  return podPositions;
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
const generateNodePositionsForce = (pods, links = [], originalNodes = []) => {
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
const generateNodePositionsForceAnchored = (allPods, links, originalNodes, fixedPositions) => {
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

// Tween nodes from the centre (0,0) to their target positions with an
// ease-out, used to glide imported nodes into their saved layout. Nodes are
// assumed to start at the origin; the final frame snaps exactly to target.
const animateToPositions = (targets, setNodes, duration = 750) =>
  new Promise((resolve) => {
    const ids = Object.keys(targets || {});
    if (ids.length === 0) {
      resolve();
      return;
    }
    const ease = (t) => 1 - Math.pow(1 - t, 3); // easeOutCubic
    let startTs = null;
    const step = (ts) => {
      if (startTs === null) startTs = ts;
      const t = Math.min(1, (ts - startTs) / duration);
      const k = ease(t);
      setNodes((prev) =>
        prev.map((n) => {
          const tgt = targets[n.id];
          return tgt ? { ...n, position: { x: tgt.x * k, y: tgt.y * k } } : n;
        })
      );
      if (t < 1) {
        requestAnimationFrame(step);
      } else {
        setNodes((prev) =>
          prev.map((n) => (targets[n.id] ? { ...n, position: { ...targets[n.id] } } : n))
        );
        resolve();
      }
    };
    requestAnimationFrame(step);
  });

// Animate a set of nodes from their current positions to targets (unlike
// animateToPositions, which flies them in from the origin). Used for the small
// "bounce apart" nudge when a node is dropped too close to another.
const animateNodesFromTo = (fromMap, toMap, setNodes, duration = 280) =>
  new Promise((resolve) => {
    const ids = Object.keys(toMap || {});
    if (ids.length === 0) {
      resolve();
      return;
    }
    const ease = (t) => 1 - Math.pow(1 - t, 3); // easeOutCubic
    let startTs = null;
    const step = (ts) => {
      if (startTs === null) startTs = ts;
      const t = Math.min(1, (ts - startTs) / duration);
      const k = ease(t);
      setNodes((prev) =>
        prev.map((n) => {
          const to = toMap[n.id];
          const from = fromMap[n.id];
          if (!to || !from) return n;
          return {
            ...n,
            position: { x: from.x + (to.x - from.x) * k, y: from.y + (to.y - from.y) * k },
          };
        })
      );
      if (t < 1) {
        requestAnimationFrame(step);
      } else {
        setNodes((prev) =>
          prev.map((n) => (toMap[n.id] ? { ...n, position: { ...toMap[n.id] } } : n))
        );
        resolve();
      }
    };
    requestAnimationFrame(step);
  });

// Minimum center-to-center clearance enforced when a node is dropped
const MIN_GAP_X = NODE_SIZE * 2; // horizontal
const MIN_GAP_Y = NODE_SIZE * 1.6; // vertical

const generateNodes = ({
  pods,
  interfacesData,
  podPositions,
  podStatusMap,
  podDetailsMap,
  currentPositions,
  restartingPods = new Set(),
}) => {
  return pods.map((pod) => {
    const isExternal = pod.type === 'external';
    const podInterfaceData = interfacesData[pod.name] || {};
    const interfaces = isExternal
      ? pod.hostInterfaces || []
      : Object.keys(podInterfaceData.interfaces || {});
    const internet =
      typeof podInterfaceData.internet === 'string' ? podInterfaceData.internet : false;

    const position = currentPositions[pod.name] || podPositions[pod.name] || { x: 0, y: 0 };

    const displayName =
      pod.replicaIndex === 0 && (pod.replicas === 1 || pod.replicas === undefined)
        ? pod.baseName
        : pod.name;

    const fullInfo = isExternal
      ? {
          id: pod.name,
          name: pod.name,
          baseName: pod.baseName,
          type: 'external',
          runtime: 'external-uplink',
          hostInterfaces: pod.hostInterfaces || [],
          connectedNodes: pod.connectedNodes || [],
          connectedWorkers: pod.connectedWorkers || [],
          connectedLinks: pod.connectedLinks || [],
          status: 'External',
        }
      : podDetailsMap[pod.name];

    return {
      id: pod.name,
      type: 'custom',
      data: {
        label: displayName,
        type: pod.type,
        icon: pod.icon,
        interfaces,
        status: isExternal ? 'External' : podStatusMap[pod.name] || 'Unknown',
        internet,
        restarting: !isExternal && restartingPods.has(pod.name),
        fullInfo,
      },
      position,
    };
  });
};

// Distance between two links drawn between the same pair of nodes, and the
// most a bundle may spread so its cables still leave the node body.
const PARALLEL_LINK_GAP = 16;
const PARALLEL_LINK_SPREAD = NODE_SIZE * 0.56;

const generateEdges = (links, expandedPods, originalNodes) => {
  const podNames = expandedPods.map((p) => p.name);
  const resolve = (name) => (podNames.includes(name) ? name : resolvePodName(name, originalNodes));
  const ends = links.map((link) => ({ src: resolve(link.node), dst: resolve(link.peerNode) }));

  // Links between the same two pods are spread sideways so none hides
  // another. The sign follows the sorted pair, so both directions agree.
  const pairKey = (a, b) => (a < b ? `${a}|${b}` : `${b}|${a}`);
  const siblings = new Map();
  ends.forEach(({ src, dst }, i) => {
    const key = pairKey(src, dst);
    if (!siblings.has(key)) siblings.set(key, []);
    siblings.get(key).push(i);
  });
  const parallelOf = (i, src, dst) => {
    const group = siblings.get(pairKey(src, dst));
    if (group.length < 2) return { offset: 0, labelStep: 0 };
    const gap = Math.min(PARALLEL_LINK_GAP, PARALLEL_LINK_SPREAD / (group.length - 1));
    const rank = group.indexOf(i);
    const slot = rank - (group.length - 1) / 2;
    // Cables closer than a label is tall (about NODE_SIZE / 5) spread their
    // labels over as many columns along the cable as needed.
    const columns = Math.max(1, Math.ceil(NODE_SIZE / 5 / gap));
    return {
      offset: slot * gap * (src < dst ? 1 : -1),
      labelStep: rank % columns,
      labelColumns: columns,
    };
  };

  return links
    .map((link, index) => {
      const { src, dst } = ends[index];

      return {
        id: `${src}-${dst}-${index}`,
        source: src,
        target: dst,
        sourceHandle: 'center',
        targetHandle: 'center',
        type: 'link',
        animated: false,
        data: {
          localIntf: link.localIntf,
          peerIntf: link.peerIntf,
          uid: link.uid,
          ...parallelOf(index, src, dst),
          linkName: link.name || null,
          kind: link.kind || null,
          // Declared link properties, shown in the link panel.
          attributes:
            link.delay || link.jitter || link.loss || link.bandwidth || link.mtu
              ? {
                  delay: link.delay,
                  jitter: link.jitter,
                  loss: link.loss,
                  bandwidth: link.bandwidth,
                  mtu: link.mtu,
                }
              : null,
        },
        style: {
          strokeWidth: 1.4,
          stroke: 'var(--graph-edge)',
          strokeLinecap: 'round',
        },
      };
    })
    .filter((e) => e.source && e.target); // remove invalid edges
};

// Whether this browser left the namespace's annotations hidden.
const HIDE_ANNOTATIONS_KEY_PREFIX = 'kubendt.graph.hideAnnotations.';
const storedHideAnnotations = (namespace) => {
  try {
    return localStorage.getItem(HIDE_ANNOTATIONS_KEY_PREFIX + namespace) === 'true';
  } catch {
    return false;
  }
};

// What a failed refresh says under the graph: the backend's own error when
// the answer carries one, a line for no answer at all.
const refreshFailure = (err) => {
  const text = String(err?.message || '').trim();
  try {
    const parsed = JSON.parse(text);
    if (parsed?.error) return String(parsed.error);
  } catch {
    // not JSON, the text itself is the reason
  }
  if (!text || /failed to fetch|networkerror|load failed/i.test(text)) {
    return 'The backend did not answer.';
  }
  return text.length > 200 ? `${text.slice(0, 200)}...` : text;
};

const NetworkGraph = ({
  namespace,
  onError,
  onImportingChange,
  refreshTrigger = 0,
  onTopologyStats,
  level,
  beingEdited = false,
}) => {
  // What the account may do in this namespace: below editor, or while someone
  // else edits it, the lab is read and worked on, never changed from here.
  const canEdit = !beingEdited && (!level || level === 'editor' || level === 'owner');
  const [nodes, setNodes, onNodesChange] = useNodesState([]);
  const [edges, setEdges, onEdgesChange] = useEdgesState([]);
  const {
    annotationNodes,
    annotationsDirty,
    loadLayout,
    showAnnotations,
    saveLayout,
    addAnnotation,
    removeAnnotations,
    applyAnnotationChanges,
  } = useLayout();
  const nodesRef = useRef([]);
  const edgesRef = useRef([]);
  const [selectedNodeInfo, setSelectedNodeInfo] = useState(null);
  const [selectedLink, setSelectedLink] = useState(null);
  // The kinds a link may have and whether this cluster takes them, read once:
  // how each is drawn, and what the link panel offers.
  const [linkKinds, setLinkKinds] = useState({ kinds: [], supported: false });
  useEffect(() => {
    let gone = false;
    fetch(`${API_BASE_URL}/network/link-kinds`)
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (!gone && data) setLinkKinds({ kinds: data.kinds || [], supported: !!data.supported });
      })
      .catch(() => {});
    return () => {
      gone = true;
    };
  }, []);
  // Each driver's type, read once: a node may name only its driver, and the
  // placeholders drawn while it deploys need the type the backend will give it.
  // With it, how each names its interfaces, for the editors' checks.
  const driverTypesRef = useRef({});
  const driverNamingRef = useRef({});
  useEffect(() => {
    let gone = false;
    fetch(`${API_BASE_URL}/drivers/`)
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (gone || !Array.isArray(data?.drivers)) return;
        const types = {};
        const naming = {};
        for (const d of data.drivers) {
          for (const name of [d.name, ...(d.aliases || [])]) {
            types[name] = d.type;
            naming[name] = d.interfaceNameConstraints;
          }
        }
        driverTypesRef.current = types;
        driverNamingRef.current = naming;
      })
      .catch(() => {});
    return () => {
      gone = true;
    };
  }, []);
  // Bumped to ask the open info panel to play its exit animation before it
  // unmounts (e.g. when the user clicks the graph background).
  const [closeSignal, setCloseSignal] = useState(0);
  const requestClosePanels = () => setCloseSignal((n) => n + 1);

  // Shared across the graph edge labels and the node panel's Links tab so that
  // toggling an interface from either place shows the same loading spinner and
  // updates the graph optimistically.
  const [loadingInterfaces, setLoadingInterfaces] = useState(new Set());
  const updateInterfaceStatus = (podName, ifaceName, newStatus) => {
    setInterfacesData((prev) => ({
      ...prev,
      [podName]: {
        ...prev[podName],
        interfaces: { ...(prev[podName]?.interfaces || {}), [ifaceName]: newStatus },
      },
    }));
  };
  const [openShells, setOpenShells] = useState([]); // Array of {id, podName, pod, shellMode, zIndex, minimized}
  const [openLogs, setOpenLogs] = useState([]); // Array of {id, podName, zIndex, minimized}
  const openShellsRef = useRef(openShells);
  const [openCaptures, setOpenCaptures] = useState([]); // Array of {id, pod, iface, zIndex, minimized}
  const [openTCs, setOpenTCs] = useState([]); // Array of {id, pod, iface, zIndex, minimized}
  const [openIperfs, setOpenIperfs] = useState([]); // Array of {id, source, initialDest, zIndex, minimized}
  const [maxZIndex, setMaxZIndex] = useState(1000);

  // Traceroute visualization: one session at a time. traceSession opens the
  // control panel (seeded with a source pod); traceViz holds the packet
  // animation state (waypoints/segments/step) the graph overlay renders.
  const [traceSession, setTraceSession] = useState(null); // { source, sourceLabel, z } | null
  const [traceViz, setTraceViz] = useState(null); // { source, waypoints, segments, step } | null
  // Like an open shell, an active trace runs inside a pod and reads live
  // topology, so topology-mutating actions are blocked while it is open.
  const traceOpen = traceSession !== null;

  const traceSeqRef = useRef(0);
  const openTrace = (fullInfo) => {
    if (!fullInfo || !fullInfo.name) return;
    traceSeqRef.current += 1;
    setMaxZIndex((z) => z + 1);
    setTraceSession({
      id: traceSeqRef.current, // used as React key → a new trace remounts fresh
      source: fullInfo.name,
      sourceLabel: fullInfo.baseName || fullInfo.name,
      z: maxZIndex + 1,
    });
    setTraceViz(null);
  };
  const closeTrace = () => {
    setTraceSession(null);
    setTraceViz(null);
  };
  const bringTraceToFront = () => {
    setMaxZIndex((z) => z + 1);
    setTraceSession((s) => (s ? { ...s, z: maxZIndex + 1 } : s));
  };

  const positionRef = useRef({});
  const [hoveredInfo, setHoveredInfo] = useState(null);
  const [tooltipPos, setTooltipPos] = useState({ x: 0, y: 0 });
  const [tooltipLoading, setTooltipLoading] = useState(false);
  const [interfacesData, setInterfacesData] = useState({});
  // Pods moved since the layout was loaded or saved.
  const [positionsDirty, setPositionsDirty] = useState(false);
  const [importing, setImporting] = useState(false);
  const [loadingConfig, setLoadingConfig] = useState(false);
  const [modifyingTopology, setModifyingTopology] = useState(false);
  const [clearingTopology, setClearingTopology] = useState(false);
  // operation_type from the backend lock while an op runs, else null.
  const [operationInProgress, setOperationInProgress] = useState(null);
  const opRunningRef = useRef(false);
  const [topologyInputKind, setTopologyInputKind] = useState(null); // 'import' | 'modify' | 'config' | null
  const [graphSearchQuery, setGraphSearchQuery] = useState('');
  const [hideExternal, setHideExternal] = useState(false); // hide external-network nodes and their links when checked
  // Hide the annotations drawn on the graph when checked. Display only: the
  // layout keeps them and saves them. Remembered per browser and namespace.
  // One drawn or brought by a file while they are hidden shows them again:
  // an annotation nobody sees would look lost.
  const [hideAnnotations, setHideAnnotationsRaw] = useState(() => storedHideAnnotations(namespace));
  const setHideAnnotations = (hide) => {
    setHideAnnotationsRaw(hide);
    try {
      if (hide) localStorage.setItem(HIDE_ANNOTATIONS_KEY_PREFIX + namespace, 'true');
      else localStorage.removeItem(HIDE_ANNOTATIONS_KEY_PREFIX + namespace);
    } catch {
      /* localStorage unavailable, the switch still works for this visit */
    }
  };
  useEffect(() => {
    setHideAnnotationsRaw(storedHideAnnotations(namespace));
  }, [namespace]);

  const isDeployingRef = useRef(false);
  const animatingRef = useRef(false); // true while the import force-layout animation runs
  const restartingPodsRef = useRef(new Set());
  const deletingPodsRef = useRef(new Set());
  const deletingLinksRef = useRef(new Set());
  const knownLinkUidsRef = useRef(new Set());
  const knownNodeNamesRef = useRef(new Set());
  const isFirstTopologyFetchRef = useRef(true);
  // Set once the backend has answered for this namespace: from then on a
  // refresh that fails keeps the lab on screen under a notice, and only a
  // first load that fails is an error page.
  const loadedOnceRef = useRef(false);
  const [refreshError, setRefreshError] = useState(null);
  const creatingUidsRef = useRef(new Set());
  const creatingTimersRef = useRef(new Map());
  const creatingNodeNamesRef = useRef(new Set());
  const creatingNodeTimersRef = useRef(new Map());
  const isBusyRef = useRef(false);
  const CREATE_FLASH_IDLE_MS = 4000; // periodic-refresh detection
  const CREATE_FLASH_AFTER_OP_MS = 2500; // delay after a busy op ends
  const CREATE_FLASH_SAFETY_MS = 120000; // hard cap if no busy transition happens

  const addRestartingPod = (podName) => {
    restartingPodsRef.current = new Set([...restartingPodsRef.current, podName]);
    setNodes((prev) =>
      prev.map((n) => (n.id === podName ? { ...n, data: { ...n.data, restarting: true } } : n))
    );
  };

  const removeRestartingPod = (podName) => {
    restartingPodsRef.current = new Set(
      [...restartingPodsRef.current].filter((n) => n !== podName)
    );
    setNodes((prev) =>
      prev.map((n) => (n.id === podName ? { ...n, data: { ...n.data, restarting: false } } : n))
    );
  };

  // Brief green flash on the node when a restart completes successfully.
  const flashRestartSuccess = (podName) => {
    setNodes((prev) =>
      prev.map((n) => (n.id === podName ? { ...n, data: { ...n.data, restartSuccess: true } } : n))
    );
    setTimeout(() => {
      setNodes((prev) =>
        prev.map((n) =>
          n.id === podName ? { ...n, data: { ...n.data, restartSuccess: false } } : n
        )
      );
    }, 700);
  };

  const addDeletingPod = (podName) => {
    deletingPodsRef.current = new Set([...deletingPodsRef.current, podName]);
    setNodes((prev) =>
      prev.map((n) => (n.id === podName ? { ...n, data: { ...n.data, deleting: true } } : n))
    );
  };

  const removeDeletingPod = (podName) => {
    deletingPodsRef.current = new Set([...deletingPodsRef.current].filter((n) => n !== podName));
    setNodes((prev) =>
      prev.map((n) => (n.id === podName ? { ...n, data: { ...n.data, deleting: false } } : n))
    );
  };

  const addDeletingLink = (edgeId) => {
    deletingLinksRef.current = new Set([...deletingLinksRef.current, edgeId]);
    setEdges((prev) =>
      prev.map((e) => (e.id === edgeId ? { ...e, data: { ...e.data, deleting: true } } : e))
    );
  };

  const removeDeletingLink = (edgeId) => {
    deletingLinksRef.current = new Set([...deletingLinksRef.current].filter((id) => id !== edgeId));
    setEdges((prev) =>
      prev.map((e) => (e.id === edgeId ? { ...e, data: { ...e.data, deleting: false } } : e))
    );
  };

  const clearCreatingUids = (uids) => {
    if (!uids || uids.length === 0) return;
    const uidSet = new Set(uids);
    uids.forEach((uid) => {
      creatingUidsRef.current.delete(uid);
      const t = creatingTimersRef.current.get(uid);
      if (t) clearTimeout(t);
      creatingTimersRef.current.delete(uid);
    });
    setEdges((prev) =>
      prev.map((e) =>
        uidSet.has(e.data?.uid) ? { ...e, data: { ...e.data, creating: false } } : e
      )
    );
  };

  // Build "creating" placeholder nodes from the submitted JSON so they appear
  // immediately. Positions pinned in positionRef so the post-op fetch doesn't shuffle them.
  const buildPlaceholderNodes = (requestSpecs, addLinks = []) => {
    if (!Array.isArray(requestSpecs) || requestSpecs.length === 0) return [];
    const newNodeSpecs = requestSpecs.map((spec) =>
      spec.type ? spec : { ...spec, type: specType(spec, driverTypesRef.current) }
    );

    const existing = (nodesRef.current || []).filter((n) => n.data?.type !== 'external');
    const existingIds = new Set(existing.map((n) => n.id));

    // 1) Lock current positions of existing pods so the post-op auto-layout
    //    (recomputed with N+1 pods) doesn't push them around.
    for (const n of existing) {
      if (!positionRef.current[n.id] && n.position) {
        positionRef.current[n.id] = { ...n.position };
      }
    }

    // 2) Build the flat list of placeholder pods (one per replica).
    const placeholderPods = [];
    for (const spec of newNodeSpecs) {
      const replicas = spec.replicas || 1;
      for (let i = 0; i < replicas; i++) {
        const podName = `${spec.name}-${i}`;
        if (existingIds.has(podName)) continue;
        placeholderPods.push({ spec, podName, replicas, replicaIndex: i });
      }
    }

    // 3) Positions: empty namespace → fresh auto-layout; existing topology →
    //    settle the new pods into the force layout with existing nodes pinned,
    //    so they blend in instead of stacking in a fixed grid.
    const positions = {};
    if (existing.length === 0) {
      const podsForLayout = placeholderPods.map((p) => ({ name: p.podName, type: p.spec.type }));
      Object.assign(positions, generateNodePositions(podsForLayout));
    } else {
      const fixed = {};
      for (const n of existing) {
        const pos = positionRef.current[n.id] || n.position;
        if (pos) fixed[n.id] = { x: pos.x, y: pos.y };
      }
      const allPods = [
        ...existing.map((n) => ({
          name: n.id,
          type: n.data?.type,
          baseName: n.data?.fullInfo?.baseName,
        })),
        ...placeholderPods.map((p) => ({
          name: p.podName,
          type: p.spec.type,
          baseName: p.spec.name,
        })),
      ];
      // { name, replicas } list so link endpoints (base names) resolve to pod ids.
      const replicasByBase = {};
      for (const n of existing) {
        const base = n.data?.fullInfo?.baseName;
        if (base) replicasByBase[base] = (replicasByBase[base] || 0) + 1;
      }
      const nodeDefs = Object.entries(replicasByBase).map(([name, replicas]) => ({
        name,
        replicas,
      }));
      for (const spec of newNodeSpecs)
        nodeDefs.push({ name: spec.name, replicas: spec.replicas || 1 });

      Object.assign(
        positions,
        generateNodePositionsForceAnchored(allPods, addLinks, nodeDefs, fixed)
      );
    }

    // 5) Build the graph node entries and pin positions in positionRef.
    const placeholders = [];
    for (const p of placeholderPods) {
      const { spec, podName, replicas, replicaIndex } = p;
      const displayName = replicas === 1 ? spec.name : podName;
      // Freshly computed position wins over a remembered one: a re-added node
      // (or a stale leftover from a scale-down) must take the new anchored,
      // de-overlapped spot instead of reappearing where it was before.
      const position = positions[podName] || positionRef.current[podName] || { x: 0, y: 0 };
      placeholders.push({
        id: podName,
        type: 'custom',
        data: {
          label: displayName,
          type: spec.type,
          icon: spec.icon,
          interfaces: [],
          status: 'Pending',
          internet: false,
          restarting: false,
          creating: true,
          fullInfo: {
            name: podName,
            baseName: spec.name,
            type: spec.type,
            icon: spec.icon,
            image: spec.image,
            status: 'Pending',
            replicaCount: replicas,
            replicaIndex,
            env: spec.env || {},
            mounts: spec.mounts || [],
            driver: spec.driver,
          },
        },
        position,
      });
      positionRef.current[podName] = position;
    }
    return placeholders;
  };

  // Extract external-endpoint placeholder nodes from link specs, rewriting link.node /
  // link.peerNode from the "external" keyword to the actual peerLabel id so that
  // buildPlaceholderEdges can later resolve them.
  const buildPlaceholderExternalNodes = (linkSpecs) => {
    const seen = new Map();
    for (const link of linkSpecs) {
      const nodeIsExternal = link.node === 'external';
      const peerIsExternal = link.peerNode === 'external';
      if (!nodeIsExternal && !peerIsExternal) continue;

      const hostIntf = nodeIsExternal ? link.localIntf : link.peerIntf;
      const externalId = link.peerLabel?.trim() || `uplink (${hostIntf})`;
      if (!externalId) continue;

      if (nodeIsExternal) link.node = externalId;
      else link.peerNode = externalId;

      if (!seen.has(externalId)) {
        const position = positionRef.current[externalId] || { x: 0, y: 0 };
        seen.set(externalId, {
          id: externalId,
          type: 'custom',
          data: {
            label: externalId,
            type: 'external',
            interfaces: [],
            status: 'External',
            internet: false,
            restarting: false,
            fullInfo: {
              name: externalId,
              baseName: externalId,
              type: 'external',
              status: 'External',
              hostInterfaces: [],
              connectedNodes: [],
              connectedWorkers: [],
              connectedLinks: [],
            },
          },
          position,
        });
      }
    }
    return Array.from(seen.values());
  };

  // Build placeholder edges for the new links in the user-submitted JSON. References
  // may be base names (single replica), we resolve to indexed pod names if possible.
  const buildPlaceholderEdges = (newLinkSpecs, placeholderNodes = []) => {
    if (!Array.isArray(newLinkSpecs) || newLinkSpecs.length === 0) return [];

    const existing = nodesRef.current || [];
    const allNodes = [...existing, ...placeholderNodes];
    const idSet = new Set(allNodes.map((n) => n.id));

    // Build a base-name → unique id resolver (only for single-replica bases)
    const bySingletonBase = new Map();
    for (const n of allNodes) {
      const baseName = n.data?.fullInfo?.baseName;
      if (!baseName) continue;
      if (n.data?.fullInfo?.replicaCount === 1) {
        bySingletonBase.set(baseName, n.id);
      }
    }
    const resolve = (name) => {
      if (!name) return null;
      if (idSet.has(name)) return name;
      if (bySingletonBase.has(name)) return bySingletonBase.get(name);
      const candidate = `${name}-0`;
      if (idSet.has(candidate)) return candidate;
      return null;
    };

    const stamp = Date.now();
    return newLinkSpecs
      .map((link, idx) => {
        const src = resolve(link.node);
        const dst = resolve(link.peerNode);
        if (!src || !dst) return null;
        return {
          id: `placeholder-${src}-${dst}-${idx}-${stamp}`,
          source: src,
          target: dst,
          sourceHandle: 'center',
          targetHandle: 'center',
          type: 'straight',
          animated: false,
          data: {
            localIntf: link.localIntf,
            peerIntf: link.peerIntf,
            creating: true,
          },
          style: {
            strokeWidth: 1.4,
            stroke: 'var(--graph-edge)',
            strokeLinecap: 'round',
          },
        };
      })
      .filter(Boolean);
  };

  // Mark existing pods/edges as deleting based on the JSON's `delete` section.
  // Pre-marks the soon-to-be-removed pods and edges so the UI flips them red
  // immediately when the user submits a modify. Returns the IDs it marked so
  // the caller can revert on backend error.
  const preMarkDeleteFromJson = (deleteSpec) => {
    const markedPods = new Set();
    const markedLinks = new Set();
    if (!deleteSpec) return { markedPods, markedLinks };

    const podsBeingDeleted = new Set();

    // Resolve a name in the delete payload (which may be a base name like
    // "router") to the actual pod id used by the graph edges (which is
    // always an indexed form like "router-0"). Falls back to "name-0".
    const resolvePodId = (name) => {
      if (!name || name === 'external') return name;
      if (/-\d+$/.test(name)) return name;
      const existing = nodesRef.current || [];
      if (existing.some((n) => n.id === name)) return name;
      const byBase = existing.filter((n) => n.data?.fullInfo?.baseName === name);
      if (byBase.length > 0) return byBase[0].id;
      return `${name}-0`;
    };

    if (Array.isArray(deleteSpec.nodes)) {
      const existing = nodesRef.current || [];
      for (const baseName of deleteSpec.nodes) {
        const matches = existing.filter((n) => n.data?.fullInfo?.baseName === baseName);
        matches.forEach((m) => {
          addDeletingPod(m.id);
          markedPods.add(m.id);
          podsBeingDeleted.add(m.id);
        });
      }
    }

    // Mark explicit link removals (delete.links).
    if (Array.isArray(deleteSpec.links)) {
      const existingEdges = edgesRef.current || [];
      for (const linkSpec of deleteSpec.links) {
        const srcId = resolvePodId(linkSpec.node);
        const dstId = resolvePodId(linkSpec.peerNode);
        const match = existingEdges.find(
          (e) =>
            (e.source === srcId &&
              e.target === dstId &&
              e.data?.localIntf === linkSpec.localIntf &&
              e.data?.peerIntf === linkSpec.peerIntf) ||
            (e.source === dstId &&
              e.target === srcId &&
              e.data?.localIntf === linkSpec.peerIntf &&
              e.data?.peerIntf === linkSpec.localIntf)
        );
        if (match) {
          addDeletingLink(match.id);
          markedLinks.add(match.id);
        }
      }
    }

    // Flash edges red when their pod is being deleted, otherwise the
    // node turns red while its links stay black until the roundtrip ends.
    if (podsBeingDeleted.size > 0) {
      const existingEdges = edgesRef.current || [];
      for (const edge of existingEdges) {
        if (podsBeingDeleted.has(edge.source) || podsBeingDeleted.has(edge.target)) {
          addDeletingLink(edge.id);
          markedLinks.add(edge.id);
        }
      }
    }

    return { markedPods, markedLinks };
  };

  const clearCreatingNodeNames = (names) => {
    if (!names || names.length === 0) return;
    const nameSet = new Set(names);
    names.forEach((name) => {
      creatingNodeNamesRef.current.delete(name);
      const t = creatingNodeTimersRef.current.get(name);
      if (t) clearTimeout(t);
      creatingNodeTimersRef.current.delete(name);
    });
    setNodes((prev) =>
      prev.map((n) => (nameSet.has(n.id) ? { ...n, data: { ...n.data, creating: false } } : n))
    );
  };

  const [hasGraph, setHasGraph] = useState(false); // true when are nodes painted
  const [resultOpen, setResultOpen] = useState(false);
  const [applyResult, setApplyResult] = useState(null);
  const [initialLoading, setInitialLoading] = useState(true); // true until the first load

  // Estados para AlertModal
  const [alertModal, setAlertModal] = useState({
    isOpen: false,
    type: 'info',
    title: '',
    message: '',
    onConfirm: null,
    onCancel: null,
    confirmText: 'Accept',
    cancelText: 'Cancel',
    showPositionCheckbox: false,
    timingData: null,
  });
  const [clearPositionsChecked, setClearPositionsChecked] = useState(false);
  // Export image: the format and background picked in its dialog, and the
  // function the graph hands over to take the picture.
  const [imageExport, setImageExport] = useState({
    format: 'png',
    transparent: false,
    margin: 40,
    scale: 2,
  });
  const imageExportRef = useRef({ format: 'png', transparent: false, margin: 40, scale: 2 });
  // The topology export leaves the link uids out unless asked, so a file
  // deploys anywhere with fresh ones.
  const [topologyExport, setTopologyExport] = useState({ keepUids: false });
  const topologyExportRef = useRef({ keepUids: false });
  const exportImageRef = useRef(null);
  // The export menu under its button, closed by a click elsewhere or Esc.
  const [exportMenuOpen, setExportMenuOpen] = useState(false);
  const exportMenuRef = useRef(null);
  useEffect(() => {
    if (!exportMenuOpen) return undefined;
    const onDown = (e) => {
      if (!exportMenuRef.current?.contains(e.target)) setExportMenuOpen(false);
    };
    const onKey = (e) => {
      if (e.key === 'Escape') setExportMenuOpen(false);
    };
    document.addEventListener('pointerdown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('pointerdown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [exportMenuOpen]);
  const clearPositionsRef = useRef(false);
  const [clearFilesChecked, setClearFilesChecked] = useState(false);
  const clearFilesRef = useRef(false);
  // null when hidden; otherwise { title, details, note } for the error modal.
  const [deploymentError, setDeploymentError] = useState(null);
  const skipInitialFetchRef = useRef(false);

  // showError opens the shared error modal (copyable error box) for genuine
  // failures that block an operation. Warnings/confirmations stay on AlertModal.
  const showError = (title, details, note = '') => setDeploymentError({ title, details, note });
  const topologyVersionRef = useRef(null); // Track current topology version
  const topologyFetchInFlightRef = useRef(false);
  const topologyFetchPromiseRef = useRef(Promise.resolve());
  const lastTopologyFetchAtRef = useRef(0);
  const clearingTopologyRef = useRef(false);
  const modifyingTopologyRef = useRef(false);

  // Actualizar ref cuando cambia openShells
  useEffect(() => {
    openShellsRef.current = openShells;
  }, [openShells]);

  useEffect(() => {
    nodesRef.current = nodes;
  }, [nodes]);

  useEffect(() => {
    edgesRef.current = edges;
  }, [edges]);

  useEffect(() => {
    clearingTopologyRef.current = clearingTopology;
  }, [clearingTopology]);

  useEffect(() => {
    modifyingTopologyRef.current = modifyingTopology;
  }, [modifyingTopology]);

  const openInteractiveShell = (pod, shellMode = 'sh') => {
    const shellLabel = (pod?.shells || []).find((s) => s.mode === shellMode)?.label || shellMode;
    const shellId = `shell-${Date.now()}-${Math.random()}`;
    setMaxZIndex((prev) => prev + 1);
    setOpenShells((prev) => [
      ...prev,
      {
        id: shellId,
        podName: pod?.metadata?.name || pod?.name,
        pod,
        shellMode,
        shellLabel,
        zIndex: maxZIndex + 1,
        minimized: false,
      },
    ]);
  };

  // Log windows: same lifecycle as the shells, one per open window.
  const openPodLogs = (pod) => {
    const podName = pod?.metadata?.name || pod?.name;
    if (!podName) return;
    setMaxZIndex((prev) => prev + 1);
    setOpenLogs((prev) => [
      ...prev,
      {
        id: `logs-${Date.now()}-${Math.random()}`,
        podName,
        zIndex: maxZIndex + 1,
        minimized: false,
      },
    ]);
  };
  const closePodLogs = (id) => setOpenLogs((prev) => prev.filter((l) => l.id !== id));
  const minimizePodLogs = (id) =>
    setOpenLogs((prev) => prev.map((l) => (l.id === id ? { ...l, minimized: true } : l)));
  const restorePodLogs = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenLogs((prev) =>
      prev.map((l) => (l.id === id ? { ...l, minimized: false, zIndex: maxZIndex + 1 } : l))
    );
  };
  const bringPodLogsToFront = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenLogs((prev) => prev.map((l) => (l.id === id ? { ...l, zIndex: maxZIndex + 1 } : l)));
  };

  const closeInteractiveShell = (shellId) => {
    setOpenShells((prev) => prev.filter((s) => s.id !== shellId));
  };

  const bringShellToFront = (shellId) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenShells((prev) =>
      prev.map((s) => (s.id === shellId ? { ...s, zIndex: maxZIndex + 1 } : s))
    );
  };

  const minimizeShell = (shellId) => {
    setOpenShells((prev) => prev.map((s) => (s.id === shellId ? { ...s, minimized: true } : s)));
  };

  const restoreShell = (shellId) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenShells((prev) =>
      prev.map((s) => (s.id === shellId ? { ...s, minimized: false, zIndex: maxZIndex + 1 } : s))
    );
  };

  // --- Packet capture panels (mirror the shell-window manager) ---
  const openCapture = (pod, iface) => {
    if (!pod || !iface) return;
    const id = `cap-${Date.now()}-${Math.random()}`;
    setMaxZIndex((prev) => prev + 1);
    setOpenCaptures((prev) => [
      ...prev,
      {
        id,
        pod,
        iface,
        zIndex: maxZIndex + 1,
        minimized: false,
      },
    ]);
  };

  const closeCapture = (id) => setOpenCaptures((prev) => prev.filter((c) => c.id !== id));

  const bringCaptureToFront = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenCaptures((prev) => prev.map((c) => (c.id === id ? { ...c, zIndex: maxZIndex + 1 } : c)));
  };

  const minimizeCapture = (id) =>
    setOpenCaptures((prev) => prev.map((c) => (c.id === id ? { ...c, minimized: true } : c)));

  const restoreCapture = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenCaptures((prev) =>
      prev.map((c) => (c.id === id ? { ...c, minimized: false, zIndex: maxZIndex + 1 } : c))
    );
  };

  // Traffic-control panels are per pod. Opening a pod again focuses its
  // window and selects the interface asked for, if any, instead of stacking a
  // second editor. focusToken tells the panel it was asked again.
  // --- Throughput test panels, one per run the user opens ---
  const openIperf = (fullInfo, initialDest = null) => {
    if (!fullInfo || !fullInfo.name) return;
    const id = `iperf-${Date.now()}-${Math.random()}`;
    setMaxZIndex((prev) => prev + 1);
    setOpenIperfs((prev) => [
      ...prev,
      {
        id,
        source: fullInfo.name,
        initialDest,
        zIndex: maxZIndex + 1,
        minimized: false,
      },
    ]);
  };
  const closeIperf = (id) => setOpenIperfs((prev) => prev.filter((t) => t.id !== id));
  const minimizeIperf = (id) =>
    setOpenIperfs((prev) => prev.map((t) => (t.id === id ? { ...t, minimized: true } : t)));
  const bringIperfToFront = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenIperfs((prev) => prev.map((t) => (t.id === id ? { ...t, zIndex: maxZIndex + 1 } : t)));
  };
  const restoreIperf = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenIperfs((prev) =>
      prev.map((t) => (t.id === id ? { ...t, minimized: false, zIndex: maxZIndex + 1 } : t))
    );
  };

  const openTC = (pod, iface = null, { symmetric = false } = {}) => {
    if (!pod) return;
    setMaxZIndex((prev) => prev + 1);
    setOpenTCs((prev) => {
      const existing = prev.find((t) => t.pod === pod);
      if (existing) {
        return prev.map((t) =>
          t.id === existing.id
            ? {
                ...t,
                iface: iface || t.iface,
                symmetric,
                focusToken: (t.focusToken || 0) + 1,
                minimized: false,
                zIndex: maxZIndex + 1,
              }
            : t
        );
      }
      const id = `tc-${Date.now()}-${Math.random()}`;
      return [
        ...prev,
        { id, pod, iface, symmetric, focusToken: 1, zIndex: maxZIndex + 1, minimized: false },
      ];
    });
  };

  // The pod at the other end of each interface's link, for shaping both
  // ends at once. Links to the external network have no pod to shape.
  const podPeers = (pod) => {
    const isExternal = (id) => nodes.find((n) => n.id === id)?.type === 'external';
    const peers = {};
    edges.forEach((e) => {
      if (e.source === pod && e.data?.localIntf && !isExternal(e.target)) {
        peers[e.data.localIntf] = { node: e.target, iface: e.data.peerIntf };
      } else if (e.target === pod && e.data?.peerIntf && !isExternal(e.source)) {
        peers[e.data.peerIntf] = { node: e.source, iface: e.data.localIntf };
      }
    });
    return peers;
  };

  // The speed the kind of each of a pod's links gives it, by interface, for
  // its traffic-control panel: a shaping above it has no effect.
  const podLinkSpeeds = (pod) => {
    const speeds = {};
    edges.forEach((e) => {
      const rate = linkKinds.kinds.find((k) => k.name === e.data?.kind)?.rate;
      if (!rate) return;
      if (e.source === pod && e.data?.localIntf) speeds[e.data.localIntf] = rate;
      else if (e.target === pod && e.data?.peerIntf) speeds[e.data.peerIntf] = rate;
    });
    return speeds;
  };

  // Changes a running link's kind through the links section of a configure,
  // and resolves to what the link panel has to say of it.
  const setLinkKind = async (edge, kind) => {
    try {
      const res = await fetch(`${API_BASE_URL}/network/configure/${namespace}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          links: [{ node: edge.source, localIntf: edge.data?.localIntf, kind }],
        }),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) return { error: data?.error || `HTTP ${res.status}` };
      // The graph follows on its own, the panel does not wait for it.
      fetchTopology(true);
      const errors = (data?.errors || []).map((e) => e.error).filter(Boolean);
      if (errors.length > 0) return { error: errors.join('; ') };
      return { warnings: (data?.warnings || []).map((w) => w.detail).filter(Boolean) };
    } catch (err) {
      return { error: err.message };
    }
  };

  // The icon of a node, every replica of it. The graph follows on its own.
  const setNodeIcon = async (node, icon) => {
    try {
      const res = await fetch(`${API_BASE_URL}/network/node-icon/${namespace}/${node}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ icon }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        return { error: data?.error || `HTTP ${res.status}` };
      }
      setSelectedNodeInfo((prev) =>
        prev && (prev.baseName || prev.name) === node ? { ...prev, icon: icon || undefined } : prev
      );
      fetchTopology(true);
      return {};
    } catch (err) {
      return { error: err.message };
    }
  };

  // The interfaces a pod has in the topology, in link order, for its
  // traffic-control panel.
  const podInterfaces = (pod) => [
    ...new Set(
      edges
        .map((e) =>
          e.source === pod ? e.data?.localIntf : e.target === pod ? e.data?.peerIntf : null
        )
        .filter(Boolean)
    ),
  ];

  const closeTC = (id) => setOpenTCs((prev) => prev.filter((t) => t.id !== id));

  // The bar's Close all: every minimized window goes, the open ones stay.
  const closeMinimized = () => {
    const keepOpen = (prev) => prev.filter((w) => !w.minimized);
    setOpenShells(keepOpen);
    setOpenLogs(keepOpen);
    setOpenCaptures(keepOpen);
    setOpenTCs(keepOpen);
    setOpenIperfs(keepOpen);
  };
  const minimizedCount = [openShells, openLogs, openCaptures, openTCs, openIperfs].reduce(
    (n, windows) => n + windows.filter((w) => w.minimized).length,
    0
  );

  const bringTCToFront = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenTCs((prev) => prev.map((t) => (t.id === id ? { ...t, zIndex: maxZIndex + 1 } : t)));
  };

  const minimizeTC = (id) =>
    setOpenTCs((prev) => prev.map((t) => (t.id === id ? { ...t, minimized: true } : t)));

  const restoreTC = (id) => {
    setMaxZIndex((prev) => prev + 1);
    setOpenTCs((prev) =>
      prev.map((t) => (t.id === id ? { ...t, minimized: false, zIndex: maxZIndex + 1 } : t))
    );
  };

  const isBusy =
    importing || loadingConfig || modifyingTopology || clearingTopology || !!operationInProgress;

  // Keep ref synced so fetchTopology can read the current busy state synchronously
  useEffect(() => {
    isBusyRef.current = isBusy;
  }, [isBusy]);

  // When a busy operation ends, fade out any "creating" flashes shortly after
  useEffect(() => {
    if (!isBusy && (creatingUidsRef.current.size > 0 || creatingNodeNamesRef.current.size > 0)) {
      const t = setTimeout(() => {
        clearCreatingUids([...creatingUidsRef.current]);
        clearCreatingNodeNames([...creatingNodeNamesRef.current]);
      }, CREATE_FLASH_AFTER_OP_MS);
      return () => clearTimeout(t);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isBusy]);

  const showBusyWarning = () => {
    setAlertModal({
      isOpen: true,
      type: 'warning',
      title: 'Operation in progress',
      message:
        'There is an operation in progress in this namespace. Please wait for it to finish before starting another.',
      onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
      onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
    });
  };

  const handleRestartPod = (podName) => {
    if (isBusy) {
      showBusyWarning();
      return;
    }
    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Restart pod',
      message: `Are you sure you want to restart pod ${podName}?`,
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
        executeRestartPod(podName);
      },
      onCancel: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
      },
    });
  };

  const executeRestartPod = async (podName) => {
    addRestartingPod(podName);
    try {
      const scheduleStatusRefreshes = () => {
        // Pod phase often changes shortly after restart request is accepted.
        [700, 1800, 3500, 5500].forEach((delayMs) => {
          setTimeout(() => {
            refreshPodStatuses();
          }, delayMs);
        });
      };

      const restartPromise = fetch(`${API_BASE_URL}/pods/restart/${namespace}/${podName}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
      });

      // Suppress background topology polling while the pod restarts and
      // driver replay runs, avoids cascading SSH timeouts hitting the guest VM.
      isDeployingRef.current = true;

      // Refresh immediately via /pods endpoint so pod status changes appear sooner.
      refreshPodStatuses();
      scheduleStatusRefreshes();

      const res = await restartPromise;

      if (res.ok) {
        removeRestartingPod(podName);
        flashRestartSuccess(podName);
        // The restart is over, whatever state the pod shows; draw it.
        isDeployingRef.current = false;
        await fetchTopology(true);
        setTimeout(() => {
          fetchTopology(true);
        }, 1200);
      } else {
        isDeployingRef.current = false;
        removeRestartingPod(podName);
        const text = await res.text();
        showError('Error restarting', text || 'Could not restart pod');
      }
    } catch (err) {
      isDeployingRef.current = false;
      removeRestartingPod(podName);
      console.error('Error restarting pod:', err);
      showError('Connection error', err.message || 'Could not connect to server');
    }
  };

  class HTTPError extends Error {
    constructor(status, message) {
      super(message);
      this.name = 'HTTPError';
      this.status = status;
    }
  }

  const checkResponse = async (res) => {
    if (!res.ok) {
      const text = await res.text();
      throw new HTTPError(res.status, text);
    }
    return res.json();
  };

  const showOperationSuccessModal = (title, message, tookTime, warnings) => {
    let timingData = null;
    if (tookTime && typeof tookTime === 'object') {
      timingData = tookTime;
    } else if (typeof tookTime === 'string') {
      const secs = parseGoDurationToSeconds(tookTime);
      if (secs !== null) timingData = { total: `${secs}s` };
    }
    const warningsList = Array.isArray(warnings) ? warnings : [];
    setAlertModal({
      isOpen: true,
      type: 'success',
      title,
      message,
      timingData,
      warningsList,
      confirmText: 'OK',
      cancelText: 'Cancel',
      onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
      onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
    });
  };

  const addExternalNodesFromLinks = (links, podsList = [], originalNodes = []) => {
    const externalNodeMap = new Map();
    const podNames = new Set();
    const podNodeMap = new Map();
    const podsByBase = new Map();

    for (const pod of podsList) {
      podNames.add(pod.name);
      podNodeMap.set(pod.name, pod.node || 'unknown-worker');

      if (pod.baseName) {
        const names = podsByBase.get(pod.baseName) || [];
        names.push(pod.name);
        podsByBase.set(pod.baseName, names);
      }
    }

    const resolveLinkedPodName = (name) => {
      if (!name) return '';
      if (podNames.has(name)) return name;

      const singletonName = `${name}-0`;
      if (podNames.has(singletonName)) return singletonName;

      const byBase = podsByBase.get(name);
      if (byBase && byBase.length === 1) return byBase[0];

      const resolvedFromTopology = resolvePodName(name, originalNodes);
      if (resolvedFromTopology && podNames.has(resolvedFromTopology)) return resolvedFromTopology;

      return name;
    };

    for (const link of links) {
      // "external" can appear on either side of a link (node or peerNode)
      const nodeIsExternal = link.node === 'external';
      const peerIsExternal = link.peerNode === 'external';
      if (!nodeIsExternal && !peerIsExternal) continue;

      // The host-facing interface and the real-pod side depend on which end is external
      const hostIntf = nodeIsExternal ? link.localIntf : link.peerIntf;
      const podSide = nodeIsExternal ? link.peerNode : link.node;
      const podIntf = nodeIsExternal ? link.peerIntf : link.localIntf;

      const externalId = link.peerLabel?.trim() || `uplink (${hostIntf})`;
      if (!externalId) {
        console.warn('⚠️ missing peerLabel field on external link:', link);
        continue;
      }

      // Rewrite the external side so generateEdges sees a real node id
      if (nodeIsExternal) {
        link.node = externalId;
      } else {
        link.peerNode = externalId;
      }

      if (!externalNodeMap.has(externalId)) {
        externalNodeMap.set(externalId, {
          name: externalId,
          baseName: externalId,
          type: 'external',
          replicas: 1,
          replicaIndex: 0,
          commands: [],
          hostInterfaces: [],
          connectedNodes: [],
          connectedWorkers: [],
          connectedLinks: [],
        });
      }

      const externalNode = externalNodeMap.get(externalId);
      const resolvedPodName = resolveLinkedPodName(podSide);
      const workerName = podNodeMap.get(resolvedPodName) || 'unknown-worker';
      if (hostIntf && !externalNode.hostInterfaces.includes(hostIntf)) {
        externalNode.hostInterfaces.push(hostIntf);
      }
      if (resolvedPodName && !externalNode.connectedNodes.includes(resolvedPodName)) {
        externalNode.connectedNodes.push(resolvedPodName);
      }
      if (workerName && !externalNode.connectedWorkers.includes(workerName)) {
        externalNode.connectedWorkers.push(workerName);
      }

      const linkDescriptor = `${resolvedPodName}:${podIntf} -> host:${hostIntf} @ ${workerName}`;
      if (!externalNode.connectedLinks.includes(linkDescriptor)) {
        externalNode.connectedLinks.push(linkDescriptor);
      }
    }

    return Array.from(externalNodeMap.values());
  };

  const refreshPodStatuses = async () => {
    try {
      const podsRes = await fetch(`${API_BASE_URL}/pods/${namespace}`);
      const podsData = await checkResponse(podsRes);
      const podsList = podsData.pods || [];

      const podStatusMap = {};
      // Whether a pod's configuration is being put back or could not be.
      const recoveryMap = {};
      for (const pod of podsList) {
        podStatusMap[pod.name] = pod.status;
        recoveryMap[pod.name] = { recovery: pod.recovery, recoveryError: pod.recoveryError };
      }
      const sameRecovery = (info, name) =>
        (info?.recovery || '') === (recoveryMap[name]?.recovery || '') &&
        (info?.recoveryError || '') === (recoveryMap[name]?.recoveryError || '');

      setNodes((prevNodes) =>
        prevNodes.map((node) => {
          if (node.data?.type === 'external') return node;

          const nextStatus = podStatusMap[node.id];
          if (!nextStatus) return node;
          if (node.data?.status === nextStatus && sameRecovery(node.data?.fullInfo, node.id))
            return node;

          const nextFullInfo = node.data?.fullInfo
            ? { ...node.data.fullInfo, status: nextStatus, ...recoveryMap[node.id] }
            : node.data?.fullInfo;

          return {
            ...node,
            data: {
              ...node.data,
              status: nextStatus,
              fullInfo: nextFullInfo,
            },
          };
        })
      );

      setSelectedNodeInfo((prev) => {
        if (!prev || prev.type === 'external') return prev;
        const nextStatus = podStatusMap[prev.name];
        if (!nextStatus) return prev;
        if (prev.status === nextStatus && sameRecovery(prev, prev.name)) return prev;
        return { ...prev, status: nextStatus, ...recoveryMap[prev.name] };
      });
    } catch (err) {
      console.error('❌ Error refreshing pod statuses:', err);
    }
  };

  const fetchTopology = async (force = false) => {
    // A forced fetch (after an operation, the refresh button) waits for the
    // one in flight and runs after it, since that one may predate the
    // operation and would be the last thing drawn. Background ones drop.
    while (topologyFetchInFlightRef.current) {
      if (!force) return;
      await topologyFetchPromiseRef.current;
    }
    const now = Date.now();

    // Don't let background refreshes touch the graph while the import
    // force-layout animation is playing (the backend has no pods yet, a
    // refresh would wipe the placeholders mid-animation).
    if (animatingRef.current) {
      return;
    }

    // Defensive guard: skip background refreshes while a deploy/modify/
    // clear/configure is in progress. Avoids hammering /namespaces/ips
    // with sshqemu probes against pods that are still booting (each one
    // costs ~5s of dead-session detection inside the backend). Explicit
    // force=true calls (post-operation refresh, manual refresh button)
    // still go through.
    if (!force && isBusyRef.current) {
      return;
    }

    if (!force && now - lastTopologyFetchAtRef.current < MIN_TOPOLOGY_FETCH_GAP_MS) {
      return;
    }

    topologyFetchInFlightRef.current = true;
    lastTopologyFetchAtRef.current = now;
    let settle;
    topologyFetchPromiseRef.current = new Promise((resolve) => {
      settle = resolve;
    });

    try {
      const [topologyRes, podsRes, ipRes, linksRes] = await Promise.all([
        fetch(`${API_BASE_URL}/network/get-network/${namespace}`),
        fetch(`${API_BASE_URL}/pods/${namespace}`),
        fetch(`${API_BASE_URL}/namespaces/ips/${namespace}`),
        // Realization is decoration, a failure here must not take the graph down.
        fetch(`${API_BASE_URL}/network/links/${namespace}`).catch(() => null),
      ]);

      const topologyData = await checkResponse(topologyRes);
      const podsData = await checkResponse(podsRes);
      const rawInterfacesData = await checkResponse(ipRes);
      loadedOnceRef.current = true;
      setRefreshError(null);
      let linkStatusByUid = new Map();
      if (linksRes && linksRes.ok) {
        try {
          const linksData = await linksRes.json();
          linkStatusByUid = new Map(
            (linksData.links || [])
              .filter((l) => l.uid !== undefined && l.uid !== null)
              .map((l) => [l.uid, l])
          );
        } catch {
          linkStatusByUid = new Map();
        }
      }

      const normalized = normalizeInterfaces(rawInterfacesData);
      setInterfacesData(normalized);

      const podsList = podsData.pods || [];
      const podStatusMap = {};
      for (const pod of podsList) {
        podStatusMap[pod.name] = pod.status;
      }

      // Nodes-but-zero-links is still a valid topology (isolated pod).
      // Backend serializes nil links as JSON null, so don't treat null
      // links as "no topology", only a missing `nodes` field is empty.
      if (!topologyData.nodes) {
        // No topology (e.g. after Clear): drop any nodes/edges still in state so
        // a stale graph isn't left rendered under the "No topology" message.
        setInitialLoading(false);
        setNodes([]);
        setEdges([]);
        deletingPodsRef.current = new Set();
        deletingLinksRef.current = new Set();
        setHasGraph(false);
        return;
      }

      // const expandedPods = expandNodesIntoPods(topologyData.nodes || []);
      // const podPositions = generateNodePositions(expandedPods);
      const realNodes = topologyData.nodes || [];
      const nodeSpecByName = {};
      for (const node of realNodes) {
        nodeSpecByName[node.name] = node;
      }
      const podDetailsMap = {};
      for (const pod of podsList) {
        const spec = nodeSpecByName[pod.baseName] || nodeSpecByName[pod.name];
        podDetailsMap[pod.name] = {
          ...pod,
          icon: spec?.icon,
          env: spec?.env || {},
          mounts: spec?.mounts || [],
        };
      }
      const expandedPods = expandNodesIntoPods(realNodes);
      const externalNodes = addExternalNodesFromLinks(
        topologyData.links || [],
        podsList,
        realNodes
      );
      const allPods = [...expandedPods, ...externalNodes];
      const podPositions = generateNodePositionsForce(
        allPods,
        topologyData.links || [],
        topologyData.nodes || []
      );

      const newNodes = generateNodes({
        pods: allPods,
        interfacesData: normalized,
        podPositions,
        podStatusMap,
        podDetailsMap,
        currentPositions: positionRef.current,
        restartingPods: restartingPodsRef.current,
      });

      //const newEdges = generateEdges(topologyData.links);
      const newEdges = generateEdges(
        topologyData.links || [],
        allPods,
        topologyData.nodes || []
      ).map((e) => {
        const st = linkStatusByUid.get(e.data?.uid);
        if (!st) return e;
        // Workers keyed by pod name, so either side of the link panel can
        // look up its own regardless of which end the CRD calls "node".
        const workers = {};
        if (st.nodeWorker) workers[st.node] = st.nodeWorker;
        if (st.peerWorker) workers[st.peerNode] = st.peerWorker;
        // The most a VXLAN end can carry on its worker, once the backend knows it.
        const maxMtus = {};
        if (st.nodeMaxMtu) maxMtus[st.node] = st.nodeMaxMtu;
        if (st.peerMaxMtu) maxMtus[st.peerNode] = st.peerMaxMtu;
        return {
          ...e,
          data: { ...e.data, realization: st.realization, workers, maxMtus },
        };
      });

      // Detect newly-created links by comparing UIDs against known set.
      // Skip on the very first fetch for this namespace (initial load shouldn't flash).
      const currentUids = new Set();
      const newlyCreatedUids = new Set();
      for (const e of newEdges) {
        const uid = e.data?.uid;
        if (uid === undefined || uid === null) continue;
        currentUids.add(uid);
        if (!isFirstTopologyFetchRef.current && !knownLinkUidsRef.current.has(uid)) {
          newlyCreatedUids.add(uid);
        }
      }
      // Detect newly-created nodes by comparing names (skip external endpoints).
      const currentNodeNames = new Set();
      const newlyCreatedNodeNames = new Set();
      for (const n of newNodes) {
        if (n.data?.type === 'external') continue;
        currentNodeNames.add(n.id);
        if (!isFirstTopologyFetchRef.current && !knownNodeNamesRef.current.has(n.id)) {
          newlyCreatedNodeNames.add(n.id);
        }
      }
      // Add new ones to the persistent "still creating" set, with a per-uid safety net.
      // If a busy op is active, give a long safety window (the isBusy→false transition
      // will clear it sooner). Otherwise, short window since this came from a periodic refresh.
      const safetyMs = isBusyRef.current ? CREATE_FLASH_SAFETY_MS : CREATE_FLASH_IDLE_MS;
      newlyCreatedUids.forEach((uid) => {
        creatingUidsRef.current.add(uid);
        if (creatingTimersRef.current.has(uid)) {
          clearTimeout(creatingTimersRef.current.get(uid));
        }
        const t = setTimeout(() => clearCreatingUids([uid]), safetyMs);
        creatingTimersRef.current.set(uid, t);
      });
      newlyCreatedNodeNames.forEach((name) => {
        creatingNodeNamesRef.current.add(name);
        if (creatingNodeTimersRef.current.has(name)) {
          clearTimeout(creatingNodeTimersRef.current.get(name));
        }
        const t = setTimeout(() => clearCreatingNodeNames([name]), safetyMs);
        creatingNodeTimersRef.current.set(name, t);
      });
      // Apply creating flag from the persistent refs (so flag survives across refetches)
      if (creatingUidsRef.current.size > 0) {
        for (const e of newEdges) {
          if (creatingUidsRef.current.has(e.data?.uid)) {
            e.data = { ...e.data, creating: true };
          }
        }
      }
      if (creatingNodeNamesRef.current.size > 0) {
        for (const n of newNodes) {
          if (creatingNodeNamesRef.current.has(n.id)) {
            n.data = { ...n.data, creating: true };
          }
        }
      }
      knownLinkUidsRef.current = currentUids;
      knownNodeNamesRef.current = currentNodeNames;
      isFirstTopologyFetchRef.current = false;

      // Compute hash of new topology
      const newVersion = hashTopology(newNodes, newEdges);

      // If topology version changed (e.g., deleted and recreated), clear cache
      if (topologyVersionRef.current && topologyVersionRef.current !== newVersion) {
        const cacheKey = `kubendt.networkGraph.${namespace}`;
        sessionStorage.removeItem(cacheKey);
      }

      // A refresh rebuilds the node objects; the multi-selection lives on them
      // (React Flow's `selected`), so carry it over or it vanishes mid-use.
      setNodes((prev) => {
        const picked = new Set(prev.filter((n) => n.selected).map((n) => n.id));
        return picked.size === 0
          ? newNodes
          : newNodes.map((n) => (picked.has(n.id) ? { ...n, selected: true } : n));
      });
      setEdges(newEdges);
      setHasGraph(newNodes.length > 0);
      setInitialLoading(false); // Disable initial loading after first fetch
    } catch (err) {
      console.error('❌ Error fetching topology:', err);
      // A namespace that is gone or closed to this account is no lab to keep.
      const gone = [401, 403, 404].includes(err?.status);
      if (loadedOnceRef.current && !gone) setRefreshError(refreshFailure(err));
      else if (onError) onError(err);
      setInitialLoading(false); // Also disable on error
    } finally {
      topologyFetchInFlightRef.current = false;
      settle();
    }
  };

  const handleNodesChange = (changes) => {
    // The annotations are nodes of their own: their changes go to the layout.
    const own = [];
    const ann = [];
    for (const change of changes) (isAnnotationId(change.id) ? ann : own).push(change);
    if (ann.length > 0) {
      // A resize commits before the frame paints, or the pending size lands
      // inside the resize observer's delivery and Chrome reports a loop.
      if (ann.some((c) => c.type === 'dimensions' && c.resizing)) {
        flushSync(() => applyAnnotationChanges(ann));
      } else {
        applyAnnotationChanges(ann);
      }
    }
    own.forEach((change) => {
      if (change.type === 'position' && change.id && change.position) {
        positionRef.current[change.id] = change.position;
      }
    });
    if (own.some((c) => c.type === 'position')) setPositionsDirty(true);
    if (own.length > 0) onNodesChange(own);
  };

  // When a node is dropped too close to another, push ONLY the dropped node out
  // until it clears the elliptical gap from every neighbor, then animate it
  // there. Nothing
  // else moves, so the rest of the layout the user arranged stays put.
  const relaxDroppedNode = (nodeId, dropPos) => {
    const all = nodesRef.current || [];
    const others = all.filter((n) => n.id !== nodeId && n.position && !n.data?.deleting);
    if (others.length === 0 || !dropPos) return;

    // Work in ELLIPSE space (divide by the two gaps) so the forbidden region
    // around every node becomes a unit circle. The drop point is valid when it
    // sits >= 1 unit from every other node there.
    const gx = MIN_GAP_X;
    const gy = MIN_GAP_Y;
    const othersN = others.map((o) => ({ x: o.position.x / gx, y: o.position.y / gy }));
    const dropN = { x: dropPos.x / gx, y: dropPos.y / gy };
    const clearAt = (p) => othersN.every((o) => Math.hypot(p.x - o.x, p.y - o.y) >= 1);

    // Already clear: leave it exactly where dropped.
    if (clearAt(dropN)) return;

    // Search outward ring by ring for the NEAREST valid spot (in real distance),
    // instead of summing repulsions (which could fling the node far or leave it
    // still overlapping). Deterministic and always lands somewhere valid+close.
    const ANGLES = 48;
    let best = null;
    let bestCost = Infinity;
    for (let r = 0.08; r <= 5 && !best; r += 0.08) {
      for (let k = 0; k < ANGLES; k++) {
        const a = (2 * Math.PI * k) / ANGLES;
        const cand = { x: dropN.x + r * Math.cos(a), y: dropN.y + r * Math.sin(a) };
        if (!clearAt(cand)) continue;
        const cost = Math.hypot(cand.x * gx - dropPos.x, cand.y * gy - dropPos.y);
        if (cost < bestCost) {
          bestCost = cost;
          best = cand;
        }
      }
    }
    if (!best) return; // no room found (shouldn't happen); leave as dropped

    const pos = { x: best.x * gx, y: best.y * gy };
    positionRef.current[nodeId] = { ...pos };
    // Longer, eased tween so the bounce reads as a smooth glide, not a snap.
    animateNodesFromTo({ [nodeId]: dropPos }, { [nodeId]: pos }, setNodes, 520);
  };

  // POST a { id: {x, y} } map to the backend, the auto-save after a modify.
  const persistPositions = async (positionsToSave) => {
    await fetch(`${API_BASE_URL}/network/positions/${namespace}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(positionsToSave),
    });
    setPositionsDirty(false);
  };

  // The whole layout, positions and annotations. The marker going out is
  // the confirmation.
  const handleSaveLayout = async () => {
    if (nodes.length === 0 && annotationNodes.length === 0) return;
    const positionsToSave = Object.fromEntries(nodes.map((n) => [n.id, n.position]));
    try {
      await saveLayout(namespace, positionsToSave);
      setPositionsDirty(false);
    } catch (error) {
      console.error('❌ Error saving the layout:', error);
      showError(
        'Error saving the layout',
        'An error occurred while saving the positions and annotations.'
      );
    }
  };

  // Ctrl+S saves the layout when something changed, and never opens the
  // browser's save dialog on the graph.
  useEffect(() => {
    const onKey = (e) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 's') return;
      e.preventDefault();
      if ((positionsDirty || annotationsDirty) && !isBusy && !beingEdited) handleSaveLayout();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });

  const exportImageNow = async () => {
    const { format, transparent, margin, scale } = imageExportRef.current;
    try {
      const picture = await exportImageRef.current?.({
        margin: Math.min(400, Math.max(0, Number(margin) || 0)),
        transparent: format !== 'pdf' && transparent,
      });
      if (!picture) return;
      const { svg, width, height } = picture;
      const name = `graph-${namespace}.${format}`;
      if (format === 'pdf') {
        (await pictureToPdf(svg, width, height)).save(name);
        return;
      }
      const a = document.createElement('a');
      a.href = format === 'svg' ? svgDataUrl(svg) : await pictureToPng(svg, width, height, scale);
      a.download = name;
      a.click();
    } catch (err) {
      console.error('❌ Error exporting the graph image:', err);
      showError('Export failed', err.message || 'Could not export the graph as an image.');
    }
  };

  const handleExportImageClick = () => {
    if (nodes.length === 0) return;
    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Export image',
      message: 'The graph as it is now: nodes, links and annotations, with a margin around them.',
      confirmText: 'Export',
      cancelText: 'Cancel',
      showImageOptions: true,
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false, showImageOptions: false }));
        exportImageNow();
      },
      onCancel: () =>
        setAlertModal((prev) => ({ ...prev, isOpen: false, showImageOptions: false })),
    });
  };

  const exportTopologyNow = async () => {
    try {
      // The file carries the layout too, so a deploy of it brings the picture back.
      const res = await fetch(`${API_BASE_URL}/network/get-network/${namespace}?layout=true`);
      const data = await res.json();
      if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
      const file = topologyFile(data, topologyExportRef.current);

      const blob = new Blob([JSON.stringify(file, null, 2)], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `topology-${namespace}.json`;
      a.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      console.error('❌ Error exporting topology:', err);
      showError('Export failed', err.message || 'Could not export the current topology.');
    }
  };

  const handleExportTopology = () => {
    if (!namespace) return;
    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Export topology',
      message: 'The nodes, links and layout as a file the deploy takes.',
      confirmText: 'Export',
      cancelText: 'Cancel',
      showTopologyOptions: true,
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false, showTopologyOptions: false }));
        exportTopologyNow();
      },
      onCancel: () =>
        setAlertModal((prev) => ({ ...prev, isOpen: false, showTopologyOptions: false })),
    });
  };

  // Downloads the configuration applied in this namespace as a network_conf
  // JSON, the same file Load network conf takes.
  const handleExportNetworkConf = async () => {
    if (!namespace) return;

    try {
      const res = await fetch(`${API_BASE_URL}/network/export-conf/${namespace}`);
      const data = await res.json();
      if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
      if (!data.targets || data.targets.length === 0) {
        setAlertModal({
          isOpen: true,
          type: 'warning',
          title: 'Nothing to export',
          message: 'No configuration has been applied in this namespace yet.',
          onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
          onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        });
        return;
      }

      const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `network_conf-${namespace}.json`;
      a.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      console.error('❌ Error exporting network conf:', err);
      showError('Export failed', err.message || 'Could not export the network configuration.');
    }
  };

  // Pure validator for the import (deploy) payload. Throws on the first error encountered.
  // Does NOT mutate the input, name resolution happens in applyImportTopology.
  const validateImportTopologyPayload = (json) => {
    if (!json || typeof json !== 'object' || Array.isArray(json)) {
      throw new Error('Topology JSON must be an object.');
    }
    const allowedKeys = new Set(['nodes', 'links', 'layout', 'placement']);
    for (const key of Object.keys(json)) {
      if (!allowedKeys.has(key)) {
        throw new Error(
          `Unrecognized root-level field: '${key}'. Only 'nodes', 'links', 'layout' and 'placement' are allowed.`
        );
      }
    }
    if (json.placement !== undefined && !['pack', 'spread'].includes(json.placement)) {
      throw new Error("'placement' must be 'pack' or 'spread'.");
    }
    if (!Array.isArray(json.nodes) || json.nodes.length < 1) {
      throw new Error('Must have at least 1 node.');
    }
    if (json.layout !== undefined && (typeof json.layout !== 'object' || json.layout === null)) {
      throw new Error("'layout' must be an object with positions and annotations.");
    }

    const nodeNames = new Set();
    for (let i = 0; i < json.nodes.length; i++) {
      const node = json.nodes[i];
      const label = isNonEmptyString(node?.name) ? `node '${node.name}'` : `nodes[${i}]`;
      validateNodeSpecFields(node, label);
      if (nodeNames.has(node.name)) {
        throw new Error(`Duplicate node name '${node.name}'.`);
      }
      nodeNames.add(node.name);
    }

    if (json.links !== undefined && !Array.isArray(json.links)) {
      throw new Error("'links' must be an array if present.");
    }

    if (Array.isArray(json.links) && json.links.length > 0) {
      const replicaMap = new Map(json.nodes.map((n) => [n.name, n.replicas || 1]));
      const resolveName = (input) => {
        if (nodeNames.has(input)) return input;
        if (typeof input === 'string' && input.match(/-\d+$/)) return input;
        const replicas = replicaMap.get(input);
        if (replicas === 1) return `${input}-0`;
        return null;
      };
      const ifaceCheck = (name, field, endpoint) => {
        if (!name) return;
        if (reservedOn(endpoint, name)) {
          throw new Error(
            `link.${field} "${name}": reserved interface (primary CNI/management or loopback). A link takes another name.`
          );
        }
        if (name.length > 15) {
          throw new Error(
            `link.${field} "${name}": interface name exceeds 15 characters (Linux limit).`
          );
        }
        if (/[/: \t\n]/.test(name)) {
          throw new Error(
            `link.${field} "${name}": invalid characters ('/', ':', whitespace). Use hyphens (e.g. Gi0-0-0-0).`
          );
        }
        const naming = driverNamingRef.current[specNamed(json.nodes, endpoint)?.driver];
        if (!fitsNaming(name, naming)) {
          throw new Error(
            `link.${field} "${name}": ${endpoint} names its interfaces ${namingText(naming)}.`
          );
        }
      };
      const uids = new Set();
      for (let i = 0; i < json.links.length; i++) {
        const link = json.links[i];
        validateLinkSpecFields(link, `links[${i}]`);
        ifaceCheck(link.localIntf, 'localIntf', link.node);
        ifaceCheck(link.peerIntf, 'peerIntf', link.peerNode);
        const nodeIsExternal = link.node === 'external';
        const peerIsExternal = link.peerNode === 'external';
        if (nodeIsExternal && peerIsExternal) {
          throw new Error(
            `links[${i}]: both 'node' and 'peerNode' cannot be 'external'; at least one must be a real node.`
          );
        }
        if (!nodeIsExternal && !resolveName(link.node)) {
          throw new Error(
            `Link references non-existent or ambiguous node: ${link.node} ↔ ${link.peerNode}`
          );
        }
        if (!peerIsExternal && !resolveName(link.peerNode)) {
          throw new Error(
            `Link references non-existent or ambiguous node: ${link.node} ↔ ${link.peerNode}`
          );
        }
        if (link.uid !== undefined && link.uid !== null) {
          if (uids.has(link.uid)) throw new Error(`Duplicated UID in links: ${link.uid}`);
          uids.add(link.uid);
        }
      }
    }
  };

  // force=true replays the deploy after the user confirms past the meshnet
  // gate (backend returned 412 meshnet_missing). It adds ?force=true so the
  // same guard that protects API clients does not block a deliberate deploy.
  const applyImportTopology = async (json, force = false) => {
    try {
      // Re-validate as a safety net (modal already validated; this is harmless if valid).
      validateImportTopologyPayload(json);

      const nodeNames = new Set(json.nodes.map((n) => n.name));
      const replicaMap = new Map(json.nodes.map((n) => [n.name, n.replicas || 1]));

      const resolveNodeName = (input) => {
        if (nodeNames.has(input)) return input;
        if (input.match(/-\d+$/)) return input;
        const replicas = replicaMap.get(input);
        if (replicas === 1) return `${input}-0`;
        return null;
      };

      // Mutate links to use resolved (indexed) pod names, backend expects this form.
      // "external" is a reserved name; skip resolution for whichever side uses it.
      for (const link of json.links || []) {
        link.node = link.node === 'external' ? 'external' : resolveNodeName(link.node) || link.node;
        link.peerNode =
          link.peerNode === 'external'
            ? 'external'
            : resolveNodeName(link.peerNode) || link.peerNode;
      }

      isDeployingRef.current = true;

      // Snapshot the real saved positions (loaded from the DB on namespace
      // change) BEFORE buildPlaceholderNodes runs, because that function
      // pins its own grid layout into positionRef and would otherwise make
      // every fresh import look like it already had saved positions. The
      // positions the file carries count as saved, the backend writes them.
      const savedSnapshot = { ...positionRef.current, ...(json.layout?.positions || {}) };

      // Render "creating" placeholders straight from the JSON so the user
      // sees the graph appear before the backend finishes. Deep-copy links
      // so buildPlaceholderExternalNodes can rewrite "external" → peerLabel
      // without touching the json sent to the backend.
      const phLinksCopy = (json.links || []).map((l) => ({ ...l }));
      // Pass the links so nodes imported into an existing topology anchor next
      // to their neighbours. On a fresh import the empty-graph branch ignores
      // them and the force layout below places everything anyway.
      const phNodes = buildPlaceholderNodes(json.nodes || [], json.links || []);
      const phExternalNodes = buildPlaceholderExternalNodes(phLinksCopy);
      phNodes.forEach((n) => creatingNodeNamesRef.current.add(n.id));
      const allPhNodes = [...phNodes, ...phExternalNodes];
      const phEdges = buildPlaceholderEdges(phLinksCopy, allPhNodes);

      // Fresh import (empty graph): drop the nodes at the centre and animate
      // them spreading apart with a live force layout before the import
      // overlay appears. Adding to an existing topology keeps the previous
      // behaviour (no animation, overlay straight away).
      const isFreshImport =
        (nodesRef.current || []).filter((n) => n.data?.type !== 'external').length === 0 &&
        allPhNodes.length > 0;

      // If this namespace already has saved positions for every imported
      // node (loaded into positionRef on namespace change), animate the
      // nodes from the centre to their saved spots instead of running the
      // force layout, and keep the saved positions intact.
      const savedTargets = {};
      let allHaveSaved = allPhNodes.length > 0;
      allPhNodes.forEach((n) => {
        const p = savedSnapshot[n.id];
        if (p) savedTargets[n.id] = p;
        else allHaveSaved = false;
      });

      if (isFreshImport && allHaveSaved) {
        // Real saved layout exists: restore it into positionRef (overwriting
        // the grid that buildPlaceholderNodes pinned) and glide to it.
        allPhNodes.forEach((n) => {
          n.position = { x: 0, y: 0 };
          positionRef.current[n.id] = savedTargets[n.id];
        });
        setNodes((prev) => [...prev, ...allPhNodes]);
        if (phEdges.length > 0) setEdges((prev) => [...prev, ...phEdges]);
        animatingRef.current = true;
        try {
          await animateToPositions(savedTargets, setNodes);
        } finally {
          animatingRef.current = false;
        }
        setImporting(true);
      } else if (isFreshImport) {
        // No saved layout: compute the force layout (deterministic, the
        // same one a refresh produces) and glide the nodes out to it from
        // the centre. Drop the grid positions buildPlaceholderNodes pinned
        // and pin the force result so the post-deploy fetch reuses it.
        const animPods = allPhNodes.map((n) => ({ name: n.id, type: n.data?.type }));
        const finalPos = generateNodePositionsForce(animPods, phLinksCopy, json.nodes || []);
        allPhNodes.forEach((n) => {
          n.position = { x: 0, y: 0 };
          positionRef.current[n.id] = finalPos[n.id] || { x: 0, y: 0 };
        });
        setNodes((prev) => [...prev, ...allPhNodes]);
        if (phEdges.length > 0) setEdges((prev) => [...prev, ...phEdges]);
        animatingRef.current = true;
        try {
          await animateToPositions(finalPos, setNodes);
        } finally {
          animatingRef.current = false;
        }
        setImporting(true);
      } else {
        setImporting(true);
        if (allPhNodes.length > 0) {
          setNodes((prev) => [...prev, ...allPhNodes]);
        }
        if (phEdges.length > 0) {
          setEdges((prev) => [...prev, ...phEdges]);
        }
      }

      // The annotations the file brings show with the placeholders, so the
      // picture is whole while the deploy runs.
      if (Array.isArray(json.layout?.annotations)) {
        showAnnotations(json.layout.annotations);
        setHideAnnotations(false);
      }

      // Track what we optimistically added so we can roll it back on
      // backend errors (lock conflict, validation, etc.), otherwise the
      // partial graph lingers until the user manually refreshes.
      const phNodeIds = new Set(allPhNodes.map((n) => n.id));
      const phEdgeIds = new Set(phEdges.map((e) => e.id));
      const rollbackPlaceholders = () => {
        if (phNodeIds.size > 0) {
          setNodes((prev) => prev.filter((n) => !phNodeIds.has(n.id)));
          phNodes.forEach((n) => creatingNodeNamesRef.current.delete(n.id));
        }
        if (phEdgeIds.size > 0) {
          setEdges((prev) => prev.filter((e) => !phEdgeIds.has(e.id)));
        }
        // and the saved layout comes back in place of the file's
        if (json.layout) loadLayout(namespace).catch(() => {});
      };

      let res;
      try {
        res = await fetch(
          `${API_BASE_URL}/network/deploy-network/${namespace}${force ? '?force=true' : ''}`,
          {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(json),
          }
        );
      } catch (netErr) {
        rollbackPlaceholders();
        throw netErr;
      }

      if (res.ok) {
        const payload = await res.json().catch(() => null);
        await fetchTopology(true);
        // The deploy wrote the layout the file carried: pick the annotations
        // and the positions up from the namespace.
        if (json.layout) {
          try {
            const positions = await loadLayout(namespace);
            positionRef.current = { ...positionRef.current, ...positions };
            setNodes((prev) =>
              prev.map((n) => (positions[n.id] ? { ...n, position: positions[n.id] } : n))
            );
            setPositionsDirty(false);
          } catch (e) {
            console.error('❌ Error loading the layout after the deploy:', e);
          }
        }
        showOperationSuccessModal(
          'Topology deployed',
          payload?.message || 'Network infrastructure deployed successfully.',
          payload?.took_time,
          payload?.warnings
        );
      } else if (
        res.status === 412 &&
        (
          await res
            .clone()
            .json()
            .catch(() => null)
        )?.reason === 'meshnet_missing'
      ) {
        // Meshnet gate. Nothing was deployed yet, so just drop the placeholders
        // and let the user decide whether to force the deploy anyway.
        rollbackPlaceholders();
        setAlertModal({
          isOpen: true,
          type: 'confirm',
          title: 'Meshnet not detected',
          message:
            'The Meshnet CNI dataplane was not found in this cluster. The topology will deploy but its links will not be wired, so pods will come up without their extra interfaces. Deploy anyway?',
          onConfirm: () => {
            setAlertModal((prev) => ({ ...prev, isOpen: false }));
            applyImportTopology(json, true);
          },
          onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        });
        return;
      } else {
        const payload = await res.json().catch(() => null);
        // The backend rolled back the partial deploy. Show the attempted
        // nodes/edges as "deleting" briefly so it's clear they are being
        // removed (not left as if deployed and tempting a re-import), then drop
        // them and refresh to the true, empty state.
        setNodes((prev) =>
          prev.map((n) =>
            phNodeIds.has(n.id) ? { ...n, data: { ...n.data, creating: false, deleting: true } } : n
          )
        );
        setEdges((prev) =>
          prev.map((e) =>
            phEdgeIds.has(e.id) ? { ...e, data: { ...e.data, creating: false, deleting: true } } : e
          )
        );
        setTimeout(() => {
          rollbackPlaceholders();
          fetchTopology(true);
        }, 1200);
        showError(
          'Deployment failed',
          [
            payload?.error || 'Backend returned an error during deployment.',
            podLogTailsText(payload?.pod_logs),
          ]
            .filter(Boolean)
            .join('\n\n'),
          payload?.rolledBack ? 'The partially created topology was rolled back.' : ''
        );
        return;
      }
    } catch (err) {
      showError('Deployment failed', err.message || 'Deployment failed.');
    } finally {
      // The deploy is over either way: let the refreshes run again, a node
      // that is still restarting shows as such on the graph.
      isDeployingRef.current = false;
      setImporting(false);
    }
  };

  const validateNetworkConfigure = (json) => {
    if (!json || typeof json !== 'object' || Array.isArray(json)) {
      throw new Error('Network configuration must be a JSON object.');
    }
    // Root accepts 'targets' and 'links'
    for (const key of Object.keys(json)) {
      if (key !== 'targets' && key !== 'links') {
        throw new Error(
          `Unknown root-level field '${key}'. Only 'targets' and 'links' are allowed.`
        );
      }
    }
    const links = json.links ?? [];
    if (!Array.isArray(links)) throw new Error("'links' must be an array.");
    for (let i = 0; i < links.length; i++) {
      const l = links[i];
      if (!isPlainObject(l)) throw new Error(`links[${i}]: must be an object.`);
      ensureAllowedFields(l, CONFIGURE_LINK_FIELDS, `links[${i}]`);
      if (!isNonEmptyString(l.node) || !isNonEmptyString(l.localIntf)) {
        throw new Error(`links[${i}]: must include 'node' and 'localIntf' (strings).`);
      }
      if (l.mtu !== undefined && l.mtu !== null && !Number.isInteger(l.mtu)) {
        throw new Error(`links[${i}]: 'mtu' must be an integer.`);
      }
      // An empty kind takes the link's kind away.
      if (l.kind !== undefined && l.kind !== null && typeof l.kind !== 'string') {
        throw new Error(`links[${i}]: 'kind' must be a string.`);
      }
    }
    const targets = json.targets ?? [];
    if (!Array.isArray(targets) || (targets.length === 0 && links.length === 0)) {
      throw new Error("'targets' must be a non-empty array, unless 'links' is given.");
    }
    for (let i = 0; i < targets.length; i++) {
      const t = targets[i];
      if (!t || typeof t !== 'object' || Array.isArray(t)) {
        throw new Error(`targets[${i}]: must be an object.`);
      }
      ensureAllowedFields(t, CONFIGURE_TARGET_FIELDS, `targets[${i}]`);
      if (!t.pod || typeof t.pod !== 'string') {
        throw new Error(`targets[${i}]: must include 'pod' (string).`);
      }
      if (!Array.isArray(t.actions) || t.actions.length === 0) {
        throw new Error(`Target '${t.pod}': must include 'actions' (non-empty array).`);
      }
      for (let j = 0; j < t.actions.length; j++) {
        const a = t.actions[j];
        if (!a || typeof a !== 'object' || Array.isArray(a)) {
          throw new Error(`Target '${t.pod}'.actions[${j}]: must be an object.`);
        }
        if (!a.type || typeof a.type !== 'string') {
          throw new Error(`Target '${t.pod}'.actions[${j}]: missing 'type'.`);
        }
        // Action fields beyond 'type' are driver-specific (varies per action type),
        // so we don't strict-check them, backend's driver validates per-action.
      }
    }
  };

  const handleLoadNetworkConfClick = () => {
    if (!hasGraph) {
      setAlertModal({
        isOpen: true,
        type: 'warning',
        title: 'No topology loaded',
        message: 'Import a topology before applying a network configuration.',
        onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
      });
      return;
    }
    setTopologyInputKind('config');
  };

  const validateModifyTopologyPayload = (json) => {
    if (!json || typeof json !== 'object' || Array.isArray(json)) {
      throw new Error('File must be a JSON object.');
    }

    const keys = Object.keys(json);
    const allowedKeys = new Set(['add', 'delete', 'update', 'scale', 'positions']);
    for (const key of keys) {
      if (!allowedKeys.has(key)) {
        throw new Error(
          `Unrecognized root-level field: '${key}'. Only 'add', 'delete', 'update', 'scale' and 'positions' are allowed.`
        );
      }
    }

    const hasAdd = Object.prototype.hasOwnProperty.call(json, 'add');
    const hasDelete = Object.prototype.hasOwnProperty.call(json, 'delete');
    const hasUpdate = Object.prototype.hasOwnProperty.call(json, 'update');
    const hasScale = Object.prototype.hasOwnProperty.call(json, 'scale');
    const hasPositions = Object.prototype.hasOwnProperty.call(json, 'positions');
    if (!hasAdd && !hasDelete && !hasUpdate && !hasScale && !hasPositions) {
      throw new Error(
        "Modify topology JSON must include 'add', 'delete', 'update', 'scale' and/or 'positions'."
      );
    }
    if (
      hasPositions &&
      (!json.positions || typeof json.positions !== 'object' || Array.isArray(json.positions))
    ) {
      throw new Error("'positions' must be an object of pod name to {x, y}.");
    }

    const validateAdd = (addObj) => {
      if (!addObj || typeof addObj !== 'object' || Array.isArray(addObj)) {
        throw new Error("'add' must be an object.");
      }
      const addKeys = Object.keys(addObj);
      for (const key of addKeys) {
        if (key !== 'nodes' && key !== 'links' && key !== 'annotations') {
          throw new Error(
            `'add' contains unsupported field '${key}'. Allowed: 'nodes', 'links', 'annotations'.`
          );
        }
      }
      if (addObj.nodes !== undefined && !Array.isArray(addObj.nodes)) {
        throw new Error("'add.nodes' must be an array.");
      }
      if (addObj.links !== undefined && !Array.isArray(addObj.links)) {
        throw new Error("'add.links' must be an array.");
      }
      if (addObj.annotations !== undefined) {
        if (!Array.isArray(addObj.annotations)) {
          throw new Error("'add.annotations' must be an array.");
        }
        addObj.annotations.forEach((a, i) => {
          if (!a || typeof a !== 'object' || !isNonEmptyString(a.id)) {
            throw new Error(`add.annotations[${i}]: must be an object with an id.`);
          }
        });
      }
      if (Array.isArray(addObj.nodes)) {
        addObj.nodes.forEach((n, i) => {
          const label = isNonEmptyString(n?.name) ? `add.nodes['${n.name}']` : `add.nodes[${i}]`;
          validateNodeSpecFields(n, label);
        });
      }
      if (Array.isArray(addObj.links)) {
        addObj.links.forEach((l, i) => {
          validateLinkSpecFields(l, `add.links[${i}]`);
          for (const [f, endpoint] of [
            ['localIntf', l.node],
            ['peerIntf', l.peerNode],
          ]) {
            if (reservedOn(endpoint, l[f])) {
              throw new Error(
                `add.links[${i}].${f} "${l[f]}": reserved interface (primary CNI/management or loopback). A link takes another name.`
              );
            }
            // A node the modify adds, or gives another driver, says its
            // driver, one of the lab its pod's naming.
            const added =
              specNamed(addObj.nodes, endpoint) || specNamed(json.update?.nodes || [], endpoint);
            const naming = added?.driver
              ? driverNamingRef.current[added.driver]
              : (nodesRef.current || []).find((n) => n.id === endpoint || n.id === `${endpoint}-0`)
                  ?.data?.fullInfo?.ifaceNames;
            if (l[f] && !fitsNaming(l[f], naming)) {
              throw new Error(
                `add.links[${i}].${f} "${l[f]}": ${endpoint} names its interfaces ${namingText(naming)}.`
              );
            }
          }
        });
      }
    };

    const validateDelete = (delObj) => {
      if (!delObj || typeof delObj !== 'object' || Array.isArray(delObj)) {
        throw new Error("'delete' must be an object.");
      }
      const delKeys = Object.keys(delObj);
      for (const key of delKeys) {
        if (key !== 'nodes' && key !== 'links' && key !== 'annotations') {
          throw new Error(
            `'delete' contains unsupported field '${key}'. Allowed: 'nodes', 'links', 'annotations'.`
          );
        }
      }
      if (delObj.nodes !== undefined && !Array.isArray(delObj.nodes)) {
        throw new Error("'delete.nodes' must be an array.");
      }
      if (delObj.links !== undefined && !Array.isArray(delObj.links)) {
        throw new Error("'delete.links' must be an array.");
      }
      if (delObj.annotations !== undefined) {
        if (!Array.isArray(delObj.annotations)) {
          throw new Error("'delete.annotations' must be an array of ids.");
        }
        delObj.annotations.forEach((id, i) => {
          if (!isNonEmptyString(id)) {
            throw new Error(
              `delete.annotations[${i}]: must be a non-empty string (annotation id).`
            );
          }
        });
      }
      // delete.nodes is just an array of base names (strings) → only type check
      if (Array.isArray(delObj.nodes)) {
        delObj.nodes.forEach((n, i) => {
          if (typeof n !== 'string' || !n.trim()) {
            throw new Error(`delete.nodes[${i}]: must be a non-empty string (node base name).`);
          }
        });
      }
      // delete.links carries LinkSpec objects → field-strict
      if (Array.isArray(delObj.links)) {
        delObj.links.forEach((l, i) => {
          if (!l || typeof l !== 'object' || Array.isArray(l)) {
            throw new Error(`delete.links[${i}]: must be an object.`);
          }
          ensureAllowedFields(l, LINK_SPEC_FIELDS, `delete.links[${i}]`);
        });
      }
    };

    const validateUpdate = (update) => {
      if (!isPlainObject(update)) {
        throw new Error("'update' must be an object with 'nodes' and/or 'links'.");
      }
      ensureAllowedFields(update, UPDATE_FIELDS, "'update'");
      for (const f of UPDATE_FIELDS) {
        if (update[f] !== undefined && !Array.isArray(update[f])) {
          throw new Error(`'update.${f}' must be an array.`);
        }
      }
      const seen = new Set();
      (update.nodes || []).forEach((entry, i) => {
        const label = isNonEmptyString(entry?.name)
          ? `update.nodes['${entry.name}']`
          : `update.nodes[${i}]`;
        validateNodeSpecFields(entry, label, true);
        if (seen.has(entry.name)) {
          throw new Error(`update.nodes: duplicate entry for node '${entry.name}'.`);
        }
        seen.add(entry.name);
        if ((json.delete?.nodes || []).includes(entry.name)) {
          throw new Error(
            `update.nodes: node '${entry.name}' is also in delete.nodes; use one or the other.`
          );
        }
      });
      (update.links || []).forEach((l, i) => {
        validateLinkSpecFields(l, `update.links[${i}]`, true);
      });
    };

    const validateScale = (scaleArr) => {
      if (!Array.isArray(scaleArr)) {
        throw new Error("'scale' must be an array of objects.");
      }
      const seen = new Set();
      scaleArr.forEach((entry, i) => {
        if (!entry || typeof entry !== 'object' || Array.isArray(entry)) {
          throw new Error(`scale[${i}]: must be an object.`);
        }
        ensureAllowedFields(entry, SCALE_SPEC_FIELDS, `scale[${i}]`);
        if (typeof entry.name !== 'string' || !entry.name.trim()) {
          throw new Error(`scale[${i}]: 'name' is required and must be a non-empty string.`);
        }
        // A node's own name may end in a number too.
        const isNode = (nodesRef.current || []).some((n) => n.id === `${entry.name}-0`);
        if (/-\d+$/.test(entry.name) && !isNode) {
          throw new Error(
            `scale[${i}]: 'name' must be a node base name (e.g. 'host'), not an indexed pod ('${entry.name}').`
          );
        }
        if (seen.has(entry.name)) {
          throw new Error(`scale: duplicate entry for node '${entry.name}'.`);
        }
        seen.add(entry.name);
        if (!Number.isInteger(entry.replicas)) {
          throw new Error(`scale[${i}] ('${entry.name}'): 'replicas' must be an integer.`);
        }
        if (entry.replicas < 1) {
          throw new Error(
            `scale[${i}] ('${entry.name}'): 'replicas' must be >= 1. To remove the node entirely use delete.nodes.`
          );
        }
        if (entry.replicas > MAX_REPLICAS) {
          throw new Error(`scale[${i}] ('${entry.name}'): 'replicas' max is ${MAX_REPLICAS}.`);
        }
      });

      // Cross-section consistency: a node cannot be scaled if it's also
      // being added or deleted in the same request.
      if (hasAdd && Array.isArray(json.add?.nodes)) {
        const addNames = new Set(json.add.nodes.map((n) => n?.name).filter(Boolean));
        for (const entry of scaleArr) {
          if (addNames.has(entry.name)) {
            throw new Error(
              `scale: node '${entry.name}' is also in add.nodes; a node cannot be both newly created and scaled in the same request.`
            );
          }
        }
      }
      if (hasDelete && Array.isArray(json.delete?.nodes)) {
        const delNames = new Set(json.delete.nodes);
        for (const entry of scaleArr) {
          if (delNames.has(entry.name)) {
            throw new Error(
              `scale: node '${entry.name}' is also in delete.nodes; use one or the other.`
            );
          }
        }
      }
    };

    if (hasAdd) validateAdd(json.add);
    if (hasDelete) validateDelete(json.delete);
    if (hasUpdate) validateUpdate(json.update);
    if (hasScale) validateScale(json.scale);
  };

  // The link tool's two picks, the dialog open while they are set.
  const [addLinkEnds, setAddLinkEnds] = useState(null);
  const openAddLink = (fromId, toId) => {
    const nodes = nodesRef.current || [];
    const end = (id) => {
      const data = nodes.find((n) => n.id === id)?.data || {};
      return {
        pod: id,
        label: data.label || id,
        icon: iconOf(data).src,
        liveLinks: data.fullInfo?.liveLinks,
        naming: data.fullInfo?.ifaceNames,
        used: usedInterfaces(id, edgesRef.current, interfacesData),
      };
    };
    setAddLinkEnds([end(fromId), end(toId)]);
  };

  const handleModifyTopologyClick = () => {
    if (!hasGraph) {
      setAlertModal({
        isOpen: true,
        type: 'warning',
        title: 'No topology loaded',
        message: 'Import a topology before applying a modify payload.',
        onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
      });
      return;
    }
    setTopologyInputKind('modify');
  };

  const resetTopologyView = () => {
    setNodes([]);
    setEdges([]);
    setHasGraph(false);
    setSelectedNodeInfo(null);
    setSelectedLink(null);
    setInterfacesData({});
    topologyVersionRef.current = null;
  };

  const executeClearTopology = async () => {
    const shouldClearPositions = clearPositionsRef.current;
    const shouldDeleteFiles = clearFilesRef.current;

    // Mark ALL non-external nodes and ALL edges as deleting upfront, same visual
    // pattern as modify-delete: red translucent nodes + red dashed edges from t=0.
    // No polling: we just wait for the DELETE response and refetch once at the end.
    const targetPodNames = (nodesRef.current || [])
      .filter((n) => n.data?.type !== 'external')
      .map((n) => n.id);
    const targetEdgeIds = (edgesRef.current || []).map((e) => e.id);

    targetPodNames.forEach(addDeletingPod);
    targetEdgeIds.forEach(addDeletingLink);

    try {
      setClearingTopology(true);

      const params = new URLSearchParams();
      if (shouldClearPositions) params.set('deletePositions', 'true');
      if (shouldDeleteFiles) params.set('deleteFiles', 'true');
      const queryString = params.toString() ? `?${params.toString()}` : '';

      const res = await fetch(`${API_BASE_URL}/network/clear-topology/${namespace}${queryString}`, {
        method: 'DELETE',
      });
      const payload = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(payload?.error || `Backend error (${res.status}) while clearing topology.`);
      }

      resetTopologyView();
      if (shouldClearPositions) {
        // Clear local state; backend already cleaned the DB.
        positionRef.current = {};
        sessionStorage.removeItem(`kubendt.networkGraph.${namespace}`);
      }
      await fetchTopology(true);
      showOperationSuccessModal(
        'Topology cleared',
        payload?.message || `All topology resources were removed from namespace '${namespace}'.`,
        payload?.took_time
      );
    } catch (err) {
      // Rollback the deleting visuals so the user can see/retry the topology.
      targetPodNames.forEach(removeDeletingPod);
      targetEdgeIds.forEach(removeDeletingLink);
      showError('Clear failed', err.message || 'Could not clear topology resources.');
    } finally {
      setClearingTopology(false);
    }
  };

  const handleClearTopologyClick = () => {
    if (!hasGraph) {
      setAlertModal({
        isOpen: true,
        type: 'warning',
        title: 'No topology loaded',
        message: 'There is no topology to clear in this namespace.',
        confirmText: 'OK',
        cancelText: 'Cancel',
        showPositionCheckbox: false,
        onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
      });
      return;
    }

    clearPositionsRef.current = false;
    setClearPositionsChecked(false);
    clearFilesRef.current = false;
    setClearFilesChecked(false);
    const podCount = (nodesRef.current || []).filter((n) => n.data?.type !== 'external').length;
    const linkCount = (edgesRef.current || []).length;
    const inventory = `This will remove ${podCount} pod${podCount === 1 ? '' : 's'} and ${linkCount} link${linkCount === 1 ? '' : 's'}.`;
    setAlertModal({
      isOpen: true,
      type: 'warning',
      danger: true,
      title: 'Clear topology',
      message: `Delete all KubeNDT topology resources in namespace '${namespace}'? ${inventory} The namespace will be kept.`,
      confirmText: 'Clear topology',
      cancelText: 'Cancel',
      showPositionCheckbox: true,
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
        executeClearTopology();
      },
      onCancel: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
      },
    });
  };

  const executeDeleteModify = async (
    deletePayload,
    successTitle,
    onLocalSuccess,
    onLocalCleanup,
    force = false
  ) => {
    setModifyingTopology(true);
    try {
      const res = await fetch(
        `${API_BASE_URL}/network/modify-network/${namespace}${force ? '?force=true' : ''}`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ delete: deletePayload }),
        }
      );
      if (
        res.status === 412 &&
        (
          await res
            .clone()
            .json()
            .catch(() => null)
        )?.reason === 'meshnet_missing'
      ) {
        // Meshnet gate. A delete restarts the surviving peers so the CNI can
        // redraw their wiring; without meshnet they would come back stuck.
        setAlertModal({
          isOpen: true,
          type: 'confirm',
          title: 'Meshnet not detected',
          message:
            'The Meshnet CNI dataplane was not found in this cluster. This change restarts the affected pods, which will not come back correctly wired until Meshnet is running. Apply anyway?',
          onConfirm: () => {
            setAlertModal((prev) => ({ ...prev, isOpen: false }));
            executeDeleteModify(deletePayload, successTitle, onLocalSuccess, onLocalCleanup, true);
          },
          onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        });
        return;
      }
      if (!res.ok) {
        const payload = await res.json().catch(() => null);
        throw new Error(payload?.error || `Backend error (${res.status})`);
      }
      const payload = await res.json().catch(() => null);
      if (onLocalSuccess) onLocalSuccess();
      await fetchTopology(true);
      showOperationSuccessModal(
        successTitle,
        payload?.message || 'Delete applied successfully.',
        payload?.took_time,
        payload?.warnings
      );
    } catch (err) {
      showError('Delete error', err.message || 'Could not apply delete.');
    } finally {
      if (onLocalCleanup) onLocalCleanup();
      setModifyingTopology(false);
    }
  };

  const handleDeleteNode = (pod) => {
    if (!pod) return;
    if (pod.type === 'external') return; // external endpoints are not managed via modify-network
    if (isBusy) {
      showBusyWarning();
      return;
    }

    const baseName = pod.baseName || pod.name;
    const replicaCount = pod.replicaCount || 1;
    const message =
      replicaCount > 1
        ? `Delete node '${baseName}'? This will remove ALL ${replicaCount} replicas (${baseName}-0 … ${baseName}-${replicaCount - 1}) and their links.`
        : `Delete node '${baseName}' (pod '${pod.name}')? This will remove it from the topology along with its links.`;

    const targetPodNames = [];
    for (let i = 0; i < replicaCount; i++) {
      targetPodNames.push(`${baseName}-${i}`);
    }

    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Delete pod',
      message,
      confirmText: 'Delete',
      cancelText: 'Cancel',
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
        const targetPodNameSet = new Set(targetPodNames);
        const targetEdgeIds = (edgesRef.current || [])
          .filter((e) => targetPodNameSet.has(e.source) || targetPodNameSet.has(e.target))
          .map((e) => e.id);
        targetPodNames.forEach(addDeletingPod);
        targetEdgeIds.forEach(addDeletingLink);
        executeDeleteModify(
          { nodes: [baseName] },
          'Pod deleted',
          () => {
            setSelectedNodeInfo((prev) =>
              prev && (prev.baseName === baseName || prev.name === baseName) ? null : prev
            );
          },
          () => {
            targetPodNames.forEach(removeDeletingPod);
            targetEdgeIds.forEach(removeDeletingLink);
          }
        );
      },
      onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
    });
  };

  const handleDeleteExternal = (externalNode) => {
    if (!externalNode) return;
    if (isBusy) {
      showBusyWarning();
      return;
    }

    // The external node carries the friendly label as its id in the graph
    // (e.g. "External Network"). Find every edge touching that id.
    const externalId = externalNode.name || externalNode.baseName;
    if (!externalId) return;

    const allEdges = edgesRef.current || [];
    const externalEdges = allEdges.filter(
      (e) => e.source === externalId || e.target === externalId
    );
    if (externalEdges.length === 0) return;

    // Build the delete payload. Each edge contributes one link with the
    // external side translated back to the "external" keyword (the API
    // does not understand the friendly label).
    const linksToDelete = externalEdges.map((edge) => {
      const sourceType = (nodesRef.current || []).find((n) => n.id === edge.source)?.data?.type;
      const sourceIsExternal = sourceType === 'external' || edge.source === externalId;
      const node = sourceIsExternal ? 'external' : edge.source;
      const peerNode = sourceIsExternal ? edge.target : 'external';
      return {
        node,
        localIntf: edge.data?.localIntf,
        peerNode,
        peerIntf: edge.data?.peerIntf,
        ...(edge.data?.uid !== undefined && edge.data?.uid !== null ? { uid: edge.data.uid } : {}),
      };
    });

    // Build a readable summary of which pods will lose connectivity.
    const affectedPods = new Set();
    for (const edge of externalEdges) {
      if (edge.source !== externalId) affectedPods.add(edge.source);
      if (edge.target !== externalId) affectedPods.add(edge.target);
    }
    const podList = Array.from(affectedPods).sort().join(', ');
    const linksCountStr = `${externalEdges.length} link${externalEdges.length === 1 ? '' : 's'}`;

    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Delete external network',
      message: `Delete external network '${externalId}'? This will remove ${linksCountStr} connecting [${podList}] to it. The external node will disappear from the graph and the affected pods will be restarted.`,
      confirmText: 'Delete',
      cancelText: 'Cancel',
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
        const edgeIds = externalEdges.map((e) => e.id);
        edgeIds.forEach(addDeletingLink);
        addDeletingPod(externalId);
        executeDeleteModify(
          { links: linksToDelete },
          'External network deleted',
          () => {
            setSelectedNodeInfo((prev) =>
              prev && (prev.name === externalId || prev.baseName === externalId) ? null : prev
            );
          },
          () => {
            edgeIds.forEach(removeDeletingLink);
            removeDeletingPod(externalId);
          }
        );
      },
      onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
    });
  };

  const handleDeleteLink = (edge) => {
    if (!edge) return;
    const localIntf = edge.data?.localIntf;
    const peerIntf = edge.data?.peerIntf;
    const rawNode = edge.source;
    const rawPeerNode = edge.target;
    if (!localIntf || !peerIntf || !rawNode || !rawPeerNode) return;
    if (isBusy) {
      showBusyWarning();
      return;
    }

    // The graph carries external endpoints under their human label
    // (e.g. "External Network") but the API only understands the
    // "external" keyword. Translate before sending. The backend then
    // removes the link entry from the real-pod's Topology CRD; the
    // external side has no CRD of its own.
    const sourceType = nodes.find((n) => n.id === rawNode)?.data?.type;
    const targetType = nodes.find((n) => n.id === rawPeerNode)?.data?.type;
    const sourceIsExternal = sourceType === 'external';
    const targetIsExternal = targetType === 'external';
    const node = sourceIsExternal ? 'external' : rawNode;
    const peerNode = targetIsExternal ? 'external' : rawPeerNode;

    // Display: keep the friendly label on external sides so the user
    // recognises which link they are deleting.
    const displaySrc = sourceIsExternal ? rawNode : node;
    const displayDst = targetIsExternal ? rawPeerNode : peerNode;

    setAlertModal({
      isOpen: true,
      type: 'confirm',
      title: 'Delete link',
      message: `Delete link '${displaySrc}:${localIntf} ↔ ${displayDst}:${peerIntf}'?`,
      confirmText: 'Delete',
      cancelText: 'Cancel',
      onConfirm: () => {
        setAlertModal((prev) => ({ ...prev, isOpen: false }));
        addDeletingLink(edge.id);
        executeDeleteModify(
          {
            links: [
              {
                node,
                localIntf,
                peerNode,
                peerIntf,
                ...(edge.data?.uid !== undefined && edge.data?.uid !== null
                  ? { uid: edge.data.uid }
                  : {}),
              },
            ],
          },
          'Link deleted',
          () => {
            setSelectedLink((prev) => (prev && prev.id === edge.id ? null : prev));
          },
          () => {
            removeDeletingLink(edge.id);
          }
        );
      },
      onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
    });
  };

  // force=true replays past the meshnet gate (only reachable when the payload
  // has an `add`, which is the sole path the backend gates).
  const applyModifyTopology = async (json, force = false) => {
    try {
      validateModifyTopologyPayload(json);

      setModifyingTopology(true);

      // Optimistic UI: placeholders for `add` + pre-mark `delete`, with
      // scale entries surfacing as either creating (up) or deleting (down).
      const scaleEntries = Array.isArray(json.scale) ? json.scale : [];
      const scaleUpPlaceholderSpecs = [];
      const scaleDownPodNames = [];
      for (const entry of scaleEntries) {
        const baseName = entry?.name;
        const targetReplicas = entry?.replicas;
        if (!baseName || typeof targetReplicas !== 'number') continue;
        // Find the node spec by matching baseName of any of its pods.
        const existingPodNodes = (nodesRef.current || []).filter(
          (n) => n.data?.fullInfo?.baseName === baseName && n.data?.type !== 'external'
        );
        if (existingPodNodes.length === 0) continue;
        const currentReplicas = existingPodNodes.length;
        if (targetReplicas > currentReplicas) {
          // Scale-up: passing replicas=targetReplicas is safe,
          // buildPlaceholderNodes skips already-existing pods, so only
          // ordinals currentReplicas..targetReplicas-1 become placeholders.
          const sample = existingPodNodes[0].data?.fullInfo || {};
          scaleUpPlaceholderSpecs.push({
            name: baseName,
            type: sample.type || 'host',
            image: sample.image || 'alpine',
            replicas: targetReplicas,
            driver: sample.driver,
          });
        } else if (targetReplicas < currentReplicas) {
          // Scale-down: mark soon-to-be-removed pods as deleting.
          for (let i = targetReplicas; i < currentReplicas; i++) {
            scaleDownPodNames.push(`${baseName}-${i}`);
          }
        }
      }

      // Single buildPlaceholderNodes call so nextYByType increments
      // across add.nodes AND scale-up specs (two calls would stack
      // same-type pods on top of each other). Pass them explicitly to
      // buildPlaceholderEdges too, setNodes is async, nodesRef.current
      // won't reflect them yet.
      const combinedPlaceholderSpecs = [
        ...(json.add && Array.isArray(json.add.nodes) ? json.add.nodes : []),
        ...scaleUpPlaceholderSpecs,
      ];
      // Pass add.links so new nodes anchor next to the neighbours they connect to.
      const addLinks = json.add && Array.isArray(json.add.links) ? json.add.links : [];
      const allPlaceholderNodes = buildPlaceholderNodes(combinedPlaceholderSpecs, addLinks);
      // A spot the file gives a new node wins over the anchored guess.
      if (json.positions) {
        allPlaceholderNodes.forEach((n) => {
          const p = json.positions[n.id];
          if (p) {
            n.position = { x: p.x, y: p.y };
            positionRef.current[n.id] = { x: p.x, y: p.y };
          }
        });
      }

      // Deep-copy add.links so buildPlaceholderExternalNodes can rewrite
      // "external" → peerLabel without mutating the JSON the backend
      // receives. Without this rewrite the placeholder edge builder
      // can't resolve the "external" endpoint and silently drops the
      // edge (the user sees no green dashed link on the new external
      // attachment until the post-success refresh).
      const phAddLinksCopy =
        json.add && Array.isArray(json.add.links) ? json.add.links.map((l) => ({ ...l })) : [];
      const phExternalNodes = buildPlaceholderExternalNodes(phAddLinksCopy);
      const allPlaceholderNodesWithExternal = [...allPlaceholderNodes, ...phExternalNodes];

      allPlaceholderNodes.forEach((n) => creatingNodeNamesRef.current.add(n.id));
      const placeholderNodesToInsert = [...allPlaceholderNodes, ...phExternalNodes];
      if (placeholderNodesToInsert.length > 0) {
        setNodes((prev) => [...prev, ...placeholderNodesToInsert]);
      }

      const phNodeIds = new Set(placeholderNodesToInsert.map((n) => n.id));
      const phEdgeIds = new Set();

      if (json.add) {
        const phEdges = buildPlaceholderEdges(phAddLinksCopy, allPlaceholderNodesWithExternal);
        if (phEdges.length > 0) {
          phEdges.forEach((e) => phEdgeIds.add(e.id));
          setEdges((prev) => [...prev, ...phEdges]);
        }
      }

      // Track everything we pre-marked for delete so we can revert on
      // backend error. preMarkDeleteFromJson returns the IDs it touched.
      const preMarked = json.delete
        ? preMarkDeleteFromJson(json.delete)
        : { markedPods: new Set(), markedLinks: new Set() };

      // Visually mark scaled-down pods AND every edge touching them as
      // deleting, same rationale as in preMarkDeleteFromJson for
      // node deletions: a node turning red while its links stay solid
      // is jarring.
      const scaleDownMarkedLinks = new Set();
      scaleDownPodNames.forEach(addDeletingPod);
      if (scaleDownPodNames.length > 0) {
        const scaleDownSet = new Set(scaleDownPodNames);
        const existingEdges = edgesRef.current || [];
        for (const edge of existingEdges) {
          if (scaleDownSet.has(edge.source) || scaleDownSet.has(edge.target)) {
            addDeletingLink(edge.id);
            scaleDownMarkedLinks.add(edge.id);
          }
        }
      }

      // The file's annotations show at once: the ones it adds join or
      // replace by id, the ones it deletes go. A refusal brings the saved
      // ones back.
      const addAnns = Array.isArray(json.add?.annotations) ? json.add.annotations : [];
      const delAnns = new Set(
        Array.isArray(json.delete?.annotations) ? json.delete.annotations : []
      );
      const touchesLayout = addAnns.length > 0 || delAnns.size > 0 || !!json.positions;
      if (addAnns.length > 0 || delAnns.size > 0) {
        const byId = new Map(
          annotationNodes
            .map(nodeToAnnotation)
            .filter((a) => !delAnns.has(a.id))
            .map((a) => [a.id, a])
        );
        addAnns.forEach((a) => {
          if (!delAnns.has(a.id)) byId.set(a.id, a);
        });
        showAnnotations([...byId.values()]);
        setHideAnnotations(false);
      }

      // On backend error we have to drop every optimistic mutation we
      // applied above, otherwise the user keeps seeing "creating"
      // placeholders and red "deleting" pods/edges forever even though
      // nothing actually happened server-side.
      const rollbackOptimistic = () => {
        if (phNodeIds.size > 0) {
          setNodes((prev) => prev.filter((n) => !phNodeIds.has(n.id)));
          phNodeIds.forEach((id) => creatingNodeNamesRef.current.delete(id));
        }
        if (phEdgeIds.size > 0) {
          setEdges((prev) => prev.filter((e) => !phEdgeIds.has(e.id)));
        }
        preMarked.markedPods.forEach(removeDeletingPod);
        preMarked.markedLinks.forEach(removeDeletingLink);
        scaleDownPodNames.forEach(removeDeletingPod);
        scaleDownMarkedLinks.forEach(removeDeletingLink);
        if (touchesLayout) loadLayout(namespace).catch(() => {});
      };

      let res;
      try {
        res = await fetch(
          `${API_BASE_URL}/network/modify-network/${namespace}${force ? '?force=true' : ''}`,
          {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(json),
          }
        );
      } catch (netErr) {
        rollbackOptimistic();
        throw netErr;
      }

      if (
        res.status === 412 &&
        (
          await res
            .clone()
            .json()
            .catch(() => null)
        )?.reason === 'meshnet_missing'
      ) {
        // Meshnet gate. Undo the optimistic changes and let the user confirm
        // forcing the change through.
        rollbackOptimistic();
        setAlertModal({
          isOpen: true,
          type: 'confirm',
          title: 'Meshnet not detected',
          message:
            'The Meshnet CNI dataplane was not found in this cluster. This change creates or restarts pods that will not come up correctly wired until Meshnet is running. Apply anyway?',
          onConfirm: () => {
            setAlertModal((prev) => ({ ...prev, isOpen: false }));
            applyModifyTopology(json, true);
          },
          onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
        });
        return;
      }

      if (!res.ok) {
        const payload = await res.json().catch(() => null);
        rollbackOptimistic();
        if (payload?.not_updated) {
          // The rest of the request is in, so the lab is read again.
          await fetchTopology(true);
          showError('Node not updated', payload.error, podLogTailsText(payload.pod_logs));
          return;
        }
        throw new Error(payload?.error || `Backend error (${res.status})`);
      }

      const payload = await res.json().catch(() => null);
      await fetchTopology(true);
      // Drop positions of pods removed by a scale-down so they aren't
      // re-persisted or reused if the node is scaled up again later.
      scaleDownPodNames.forEach((n) => delete positionRef.current[n]);
      // The layout the file changed comes back from the namespace first, so
      // the auto-save below keeps the spots it gave and the shapes it drew.
      if (touchesLayout) {
        try {
          const positions = await loadLayout(namespace);
          positionRef.current = { ...positionRef.current, ...positions };
          setNodes((prev) =>
            prev.map((n) => (positions[n.id] ? { ...n, position: positions[n.id] } : n))
          );
        } catch (e) {
          console.error('❌ Error loading the layout after the modify:', e);
        }
      }
      // Persist the new layout so a reload shows the same arrangement instead of
      // re-running the global force over the changed node set. positionRef is
      // updated synchronously by fetchTopology, so it holds the settled spots.
      try {
        await persistPositions({ ...positionRef.current });
      } catch (e) {
        console.error('❌ Error auto-saving positions after modify:', e);
      }
      showOperationSuccessModal(
        'Topology modified',
        payload?.message || 'Network modify applied successfully.',
        payload?.took_time,
        payload?.warnings
      );
    } catch (err) {
      showError('Modify failed', err.message || 'Invalid modify payload or error applying.');
    } finally {
      setModifyingTopology(false);
    }
  };

  const applyLoadNetworkConf = async (json) => {
    try {
      validateNetworkConfigure(json);

      setLoadingConfig(true);
      const res = await fetch(`${API_BASE_URL}/network/configure/${namespace}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(json),
      });

      if (!res.ok) {
        const text = await res.text();
        throw new Error(`Backend error (${res.status}): ${text}`);
      }

      const data = await res.json();
      const {
        status,
        successes = 0,
        failures = 0,
        skipped = 0,
        errors = [],
        action_results = [],
        took_time,
        speedup,
      } = data || {};

      setApplyResult({
        status,
        successes,
        failures,
        skipped,
        errors,
        action_results,
        took_time,
        speedup,
      });
      setResultOpen(true);

      // Redraw with what the configuration changed.
      fetchTopology(true);
    } catch (err) {
      showError('Network configuration failed', err.message || 'Invalid config or error applying.');
    } finally {
      setLoadingConfig(false);
    }
  };

  useEffect(() => {
    if (!namespace) return;

    const cacheKey = `kubendt.networkGraph.${namespace}`;
    const restoreFlag = `kubendt.restoreCache.${namespace}`;
    const shouldRestore = sessionStorage.getItem(restoreFlag) === 'true';

    const cached = sessionStorage.getItem(cacheKey);
    if (shouldRestore && cached) {
      try {
        const payload = JSON.parse(cached);
        if (payload?.nodes && payload?.edges) {
          // Restore cached topology ONLY when coming back from Files
          const cachedVersion = payload.version;
          topologyVersionRef.current = cachedVersion;

          setNodes(payload.nodes);
          setEdges(payload.edges);
          setSelectedNodeInfo(payload.selectedNodeInfo || null);
          setInterfacesData(payload.interfacesData || {});
          // No layout is read on this path, so the annotations come from the
          // cache too and are painted with the nodes.
          showAnnotations(payload.annotations, Boolean(payload.annotationsDirty));
          // Derive hasGraph from the restored nodes, not the cached flag: a
          // snapshot taken mid-import has "creating" placeholders but a stale
          // hasGraph=false, which would show the "No topology" banner on top of
          // the graph.
          const hasRestoredNodes = (payload.nodes || []).some((n) => n.data?.type !== 'external');
          setHasGraph(hasRestoredNodes);
          setInitialLoading(false);
          positionRef.current = payload.positionRef || {};
          // The cache gives an instant paint (no blank flash); still let the
          // initial fetch run so an in-flight import/change reconciles to the
          // real state instead of freezing on the cached snapshot.

          // Pre-populate known link UIDs and node names so we don't flash existing
          // entities on the next fetch after returning from the Files page.
          knownLinkUidsRef.current = new Set(
            (payload.edges || [])
              .map((e) => e.data?.uid)
              .filter((uid) => uid !== undefined && uid !== null)
          );
          knownNodeNamesRef.current = new Set(
            (payload.nodes || []).filter((n) => n.data?.type !== 'external').map((n) => n.id)
          );
          isFirstTopologyFetchRef.current = false;
          loadedOnceRef.current = true;

          sessionStorage.removeItem(restoreFlag);
          return;
        }
      } catch (e) {
        console.warn('Cache restore failed:', e);
      }
    }

    // If we shouldn't restore, ensure we don't skip the initial fetch
    sessionStorage.removeItem(restoreFlag);

    setNodes([]);
    setEdges([]);
    setSelectedNodeInfo(null);
    setSelectedLink(null);
    setInitialLoading(true); // Reset loading when switching namespace
    topologyVersionRef.current = null;
    skipInitialFetchRef.current = false;
    knownLinkUidsRef.current = new Set();
    knownNodeNamesRef.current = new Set();
    isFirstTopologyFetchRef.current = true;
    loadedOnceRef.current = false;
    setRefreshError(null);
    creatingUidsRef.current = new Set();
    creatingTimersRef.current.forEach((t) => clearTimeout(t));
    creatingTimersRef.current = new Map();
    creatingNodeNamesRef.current = new Set();
    creatingNodeTimersRef.current.forEach((t) => clearTimeout(t));
    creatingNodeTimersRef.current = new Map();

    const fetchSavedLayout = async () => {
      try {
        const data = await loadLayout(namespace);
        setPositionsDirty(false);
        positionRef.current = { ...data };
      } catch (error) {
        console.error('❌ Error fetching the saved layout:', error);
      }
    };

    fetchSavedLayout();
  }, [namespace, setNodes, setEdges, loadLayout, showAnnotations]);

  useEffect(() => {
    if (!namespace) return;
    const cacheKey = `kubendt.networkGraph.${namespace}`;
    const currentVersion = hashTopology(nodes, edges);
    topologyVersionRef.current = currentVersion;

    const payload = {
      nodes,
      edges,
      selectedNodeInfo,
      interfacesData,
      hasGraph,
      positionRef: positionRef.current,
      annotations: annotationNodes.map(nodeToAnnotation),
      annotationsDirty,
      version: currentVersion, // Store version for validation
    };
    sessionStorage.setItem(cacheKey, JSON.stringify(payload));
  }, [
    namespace,
    nodes,
    edges,
    selectedNodeInfo,
    interfacesData,
    hasGraph,
    annotationNodes,
    annotationsDirty,
  ]);

  useEffect(() => {
    if (!namespace) return;

    if (!skipInitialFetchRef.current) {
      fetchTopology(true); // primer fetch
    } else {
      skipInitialFetchRef.current = false;
    }

    const interval = setInterval(() => {
      if (
        !isDeployingRef.current &&
        !clearingTopologyRef.current &&
        !modifyingTopologyRef.current
      ) {
        fetchTopology();
      }
    }, RELOAD_TIME * 1000);

    return () => clearInterval(interval);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namespace]);

  // What the navbar shows about the topology: pods, links and each pod's
  // type, taken from the graph so it costs no call.
  useEffect(() => {
    if (!onTopologyStats) return;
    const types = {};
    let pods = 0;
    for (const n of nodes) {
      const type = n.data?.type;
      if (type === 'external') continue;
      pods += 1;
      types[n.id] = type || 'other';
    }
    onTopologyStats({ pods, links: edges.length, types });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodes, edges]);

  // Reflect a running operation from the backend lock. Fast-polls only while a
  // lock exists; loads the topology once when it clears.
  useEffect(() => {
    if (!namespace) return;
    let cancelled = false;
    let interval = null;
    const stop = () => {
      if (interval) {
        clearInterval(interval);
        interval = null;
      }
    };

    const check = async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/namespaces/operation/${namespace}`);
        if (!res.ok || cancelled) return;
        const lock = (await res.json())?.operation_lock;
        if (cancelled) return;
        if (lock) {
          opRunningRef.current = true;
          setOperationInProgress(lock.operationType);
          if (!interval) interval = setInterval(check, OP_LOCK_POLL_MS);
        } else {
          const justFinished = opRunningRef.current;
          opRunningRef.current = false;
          setOperationInProgress(null);
          stop();
          if (justFinished) fetchTopology(true);
        }
      } catch {
        /* ignore */
      }
    };

    check();
    return () => {
      cancelled = true;
      stop();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namespace]);

  useEffect(() => {
    if (!namespace) return;
    if (!refreshTrigger) return;
    fetchTopology(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshTrigger, namespace]);

  // Keep selectedLink in sync with edges: drop it if the edge no longer exists,
  // otherwise refresh its reference so panel sees up-to-date data.
  useEffect(() => {
    if (!selectedLink) return;
    const match = edges.find((e) => e.id === selectedLink.id);
    if (!match) {
      setSelectedLink(null);
    } else if (match !== selectedLink) {
      setSelectedLink(match);
    }
  }, [edges, selectedLink]);

  // Propagate any in-flight op (or the initial topology load) to the parent
  // page so its navbar can be locked uniformly, the user must not be able
  // to delete the namespace or its history while we're mid-operation or
  // before we even know what's in the namespace.
  useEffect(() => {
    if (onImportingChange) {
      onImportingChange(
        initialLoading ||
          importing ||
          loadingConfig ||
          modifyingTopology ||
          clearingTopology ||
          !!operationInProgress
      );
    }
  }, [
    initialLoading,
    importing,
    loadingConfig,
    modifyingTopology,
    clearingTopology,
    operationInProgress,
    onImportingChange,
  ]);

  // External-network visibility filter (display-only; positions untouched).
  const hasExternalNodes = nodes.some((n) => n.data?.type === 'external');
  const externalNodeIds = new Set(
    nodes.filter((n) => n.data?.type === 'external').map((n) => n.id)
  );
  const visibleNodes =
    hideExternal && hasExternalNodes ? nodes.filter((n) => n.data?.type !== 'external') : nodes;
  const visibleEdges =
    hideExternal && hasExternalNodes
      ? edges.filter((e) => !externalNodeIds.has(e.source) && !externalNodeIds.has(e.target))
      : edges;

  return (
    <div style={{ display: 'flex', flex: 1, minHeight: 0, width: '100%' }}>
      {selectedNodeInfo &&
        (selectedNodeInfo.type === 'external' ? (
          <ExternalNodeInfoPanel
            node={selectedNodeInfo}
            onClosePanel={() => setSelectedNodeInfo(null)}
            onDeleteExternal={handleDeleteExternal}
            closeSignal={closeSignal}
            isBusy={isBusy || beingEdited}
          />
        ) : (
          <PodInfoPanel
            pod={selectedNodeInfo}
            namespace={namespace}
            onOpenInteractiveShell={openInteractiveShell}
            onOpenLogs={openPodLogs}
            onRestartPod={handleRestartPod}
            onDeletePod={handleDeleteNode}
            onSetIcon={canEdit ? setNodeIcon : null}
            isBusy={isBusy || beingEdited}
            showInteractiveShell={openShells.length > 0}
            onClosePanel={() => setSelectedNodeInfo(null)}
            closeSignal={closeSignal}
            loadingInterfaces={loadingInterfaces}
            setLoadingInterfaces={setLoadingInterfaces}
            onUpdateInterface={updateInterfaceStatus}
            onOpenTrafficControl={openTC}
            onStartCapture={openCapture}
          />
        ))}

      {!selectedNodeInfo && selectedLink && (
        <LinkInfoPanel
          link={selectedLink}
          nodes={nodes}
          namespace={namespace}
          onClosePanel={() => setSelectedLink(null)}
          onDeleteLink={handleDeleteLink}
          onStartCapture={openCapture}
          onStartTC={openTC}
          closeSignal={closeSignal}
          isBusy={isBusy || beingEdited}
          linkKinds={linkKinds}
          onSetKind={canEdit ? setLinkKind : null}
        />
      )}

      <div style={{ flex: 1, position: 'relative' }}>
        {refreshError && (
          <div className="graph-stale" role="status" aria-live="polite">
            <strong>Could not refresh this lab.</strong> Showing it as last read. {refreshError}
          </div>
        )}
        {/* Subtle initial loading animation */}
        {initialLoading && !hasGraph && (
          <div
            style={{
              position: 'absolute',
              top: '50%',
              left: '50%',
              transform: 'translate(-50%, -50%)',
              zIndex: 20,
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'center',
              gap: '1rem',
            }}
          >
            <div className="loading-dots">
              <div className="dot"></div>
              <div className="dot"></div>
              <div className="dot"></div>
            </div>
            <div
              style={{
                color: 'var(--graph-loading-text)',
                fontSize: '0.9rem',
                fontWeight: 500,
              }}
            >
              Loading network topology...
            </div>
          </div>
        )}

        {/* Empty state: load finished, no topology, no op in progress */}
        {!initialLoading &&
          !hasGraph &&
          !importing &&
          !modifyingTopology &&
          !clearingTopology &&
          !loadingConfig &&
          !operationInProgress && (
            <div className="empty-topology" role="status" aria-live="polite">
              <h3>No topology in this namespace</h3>
              <p>
                Use the <strong>Import topology</strong> action above to deploy nodes and links from
                a JSON payload.
              </p>
            </div>
          )}

        {importing && <LoadingOverlay variant="import" message="Importing topology..." />}

        {loadingConfig && (
          <LoadingOverlay
            variant="config"
            message="Loading network configuration..."
            withBackdrop={false}
          />
        )}

        {modifyingTopology && (
          <LoadingOverlay variant="modify" message="Applying topology changes..." />
        )}

        {clearingTopology && (
          <LoadingOverlay variant="clear" message="Clearing topology resources..." />
        )}

        {/* Op reconstructed from the backend lock (after reload/navigation). */}
        {operationInProgress &&
          !importing &&
          !modifyingTopology &&
          !clearingTopology &&
          !loadingConfig &&
          (() => {
            const map = {
              'deploy-network': { variant: 'import', message: 'Deploying topology...' },
              'modify-network': { variant: 'modify', message: 'Applying topology changes...' },
              'clear-topology': { variant: 'clear', message: 'Clearing topology resources...' },
            };
            const o = map[operationInProgress] || {
              variant: 'info',
              message: 'Operation in progress...',
            };
            return <LoadingOverlay variant={o.variant} message={o.message} />;
          })()}

        <div className="topbar">
          <div className="topbar-group" role="group" aria-label="Topology">
            <button
              type="button"
              className={`topbar-btn${!hasGraph && !initialLoading ? ' topbar-btn-primary' : ''}`}
              disabled={
                !canEdit ||
                initialLoading ||
                nodes.length > 0 ||
                openShells.length > 0 ||
                traceOpen ||
                clearingTopology ||
                loadingConfig ||
                modifyingTopology ||
                importing ||
                topologyInputKind !== null
              }
              onClick={() => {
                if (initialLoading) return;
                if (openShells.length > 0 || traceOpen) return;
                if (!namespace) {
                  setAlertModal({
                    isOpen: true,
                    type: 'warning',
                    title: 'Namespace required',
                    message: 'Select a namespace first.',
                    onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
                    onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
                  });
                  return;
                }
                if (nodes.length > 0) {
                  setAlertModal({
                    isOpen: true,
                    type: 'warning',
                    title: 'Namespace not empty',
                    message: 'This namespace already has a topology loaded.',
                    onConfirm: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
                    onCancel: () => setAlertModal((prev) => ({ ...prev, isOpen: false })),
                  });
                  return;
                }
                setTopologyInputKind('import');
              }}
              title="Import a topology JSON and deploy it in this namespace"
            >
              <UploadIcon className="app-icon" aria-hidden="true" />
              {hasGraph ? 'Import' : 'Import topology'}
            </button>

            <button
              type="button"
              className="topbar-btn"
              disabled={
                !canEdit ||
                !hasGraph ||
                openShells.length > 0 ||
                traceOpen ||
                clearingTopology ||
                loadingConfig ||
                modifyingTopology ||
                importing ||
                topologyInputKind !== null
              }
              onClick={handleModifyTopologyClick}
              title="Apply a modify JSON: add, delete, scale, annotations and positions"
            >
              <EditIcon className="app-icon" aria-hidden="true" />
              Modify
            </button>

            <button
              type="button"
              className="topbar-btn topbar-btn-danger"
              disabled={
                !canEdit ||
                !hasGraph ||
                openShells.length > 0 ||
                traceOpen ||
                clearingTopology ||
                loadingConfig ||
                modifyingTopology ||
                importing ||
                topologyInputKind !== null
              }
              onClick={handleClearTopologyClick}
              title="Delete every pod and link of this namespace, the namespace stays"
            >
              <TrashIcon className="app-icon" aria-hidden="true" />
              Clear
            </button>

            <span className="topbar-sep" aria-hidden="true" />

            <button
              type="button"
              className="topbar-btn"
              disabled={
                !canEdit ||
                !hasGraph ||
                clearingTopology ||
                loadingConfig ||
                modifyingTopology ||
                importing ||
                topologyInputKind !== null
              }
              onClick={handleLoadNetworkConfClick}
              title="Apply a network configuration JSON (targets and actions)"
            >
              <SlidersIcon className="app-icon" aria-hidden="true" />
              Load network conf
            </button>
          </div>

          <div className="topbar-group" role="group" aria-label="View">
            <div className="topbar-search">
              <SearchIcon className="topbar-search-icon" aria-hidden="true" />
              <input
                type="text"
                value={graphSearchQuery}
                onChange={(e) => setGraphSearchQuery(e.target.value)}
                placeholder="Search node…"
                aria-label="Search node by name"
                disabled={nodes.length === 0}
              />
              <span className="topbar-search-count">
                {graphSearchQuery &&
                  (() => {
                    const q = graphSearchQuery.trim().toLowerCase();
                    const count = nodes.filter((n) => {
                      const label = (n.data?.label || '').toLowerCase();
                      const id = (n.id || '').toLowerCase();
                      return label.includes(q) || id.includes(q);
                    }).length;
                    return `${count} match${count === 1 ? '' : 'es'}`;
                  })()}
              </span>
              {graphSearchQuery && (
                <button
                  type="button"
                  className="topbar-search-clear"
                  onClick={() => setGraphSearchQuery('')}
                  title="Clear search"
                >
                  <CloseIcon className="app-icon" />
                </button>
              )}
            </div>

            <span className="topbar-sep" aria-hidden="true" />

            <label
              className={`topbar-switch${hasExternalNodes ? '' : ' disabled'}`}
              title={
                hasExternalNodes
                  ? 'Show the external networks and their links'
                  : 'No external networks in this topology'
              }
            >
              <input
                type="checkbox"
                checked={hasExternalNodes && !hideExternal}
                disabled={!hasExternalNodes}
                onChange={(e) => setHideExternal(!e.target.checked)}
              />
              <span className="topbar-switch-track" aria-hidden="true" />
              External
            </label>

            <label
              className={`topbar-switch${annotationNodes.length > 0 ? '' : ' disabled'}`}
              title={
                annotationNodes.length > 0
                  ? 'Show the annotations drawn on the graph'
                  : 'No annotations on this graph'
              }
            >
              <input
                type="checkbox"
                checked={annotationNodes.length > 0 && !hideAnnotations}
                disabled={annotationNodes.length === 0}
                onChange={(e) => setHideAnnotations(!e.target.checked)}
              />
              <span className="topbar-switch-track" aria-hidden="true" />
              Annotations
            </label>
          </div>

          <div className="topbar-group" role="group" aria-label="Layout and export">
            <button
              type="button"
              className="topbar-btn"
              onClick={!isBusy ? handleSaveLayout : undefined}
              disabled={
                (nodes.length === 0 && annotationNodes.length === 0) || isBusy || beingEdited
              }
              title="Save the layout: node positions and annotations"
            >
              <SaveIcon className="app-icon" aria-hidden="true" />
              Save layout
              {(positionsDirty || annotationsDirty) && (
                <span className="dirty-dot" aria-label="Unsaved changes">
                  •
                </span>
              )}
            </button>

            <span className="topbar-sep" aria-hidden="true" />

            <div className="topbar-menu-anchor" ref={exportMenuRef}>
              <button
                type="button"
                className={`topbar-btn${exportMenuOpen ? ' topbar-btn-open' : ''}`}
                disabled={nodes.length === 0 || isBusy}
                onClick={() => setExportMenuOpen((v) => !v)}
                aria-haspopup="menu"
                aria-expanded={exportMenuOpen}
                title="Export the topology, the network conf or a picture of the graph"
              >
                <DownloadIcon className="app-icon" aria-hidden="true" />
                Export
                <ChevronDownIcon className="app-icon topbar-caret" aria-hidden="true" />
              </button>
              {exportMenuOpen && (
                <div className="topbar-menu" role="menu">
                  <div className="topbar-menu-head">Export</div>
                  <button
                    type="button"
                    className="topbar-menu-item"
                    role="menuitem"
                    onClick={() => {
                      setExportMenuOpen(false);
                      handleExportTopology();
                    }}
                  >
                    <FileIcon className="app-icon" aria-hidden="true" />
                    Topology
                    <span className="topbar-menu-sub">JSON, with layout</span>
                  </button>
                  <button
                    type="button"
                    className="topbar-menu-item"
                    role="menuitem"
                    onClick={() => {
                      setExportMenuOpen(false);
                      handleExportNetworkConf();
                    }}
                  >
                    <SlidersIcon className="app-icon" aria-hidden="true" />
                    Network conf
                    <span className="topbar-menu-sub">JSON</span>
                  </button>
                  <button
                    type="button"
                    className="topbar-menu-item"
                    role="menuitem"
                    onClick={() => {
                      setExportMenuOpen(false);
                      handleExportImageClick();
                    }}
                  >
                    <ImageIcon className="app-icon" aria-hidden="true" />
                    Image
                    <span className="topbar-menu-sub">PNG, SVG, PDF</span>
                  </button>
                </div>
              )}
            </div>
          </div>
        </div>
        <ReactFlowProvider>
          <InnerGraph
            namespace={namespace}
            exportImageRef={exportImageRef}
            onAddLink={canEdit && !modifyingTopology ? openAddLink : null}
            nodes={
              // The layout answers before the network does: its annotations
              // wait for the nodes, so the graph appears whole.
              annotationNodes.length > 0 && !hideAnnotations && !initialLoading
                ? [...annotationNodes, ...visibleNodes]
                : visibleNodes
            }
            edges={visibleEdges}
            onNodesChange={handleNodesChange}
            onEdgesChange={onEdgesChange}
            selectedNodeInfo={selectedNodeInfo}
            setSelectedNodeInfo={setSelectedNodeInfo}
            selectedLink={selectedLink}
            setSelectedLink={setSelectedLink}
            linkKinds={linkKinds}
            onDeselect={requestClosePanels}
            handleNodesChange={handleNodesChange}
            onNodeDropRelax={relaxDroppedNode}
            onAddAnnotation={(kind, rect) => {
              setHideAnnotations(false);
              addAnnotation(kind, rect);
            }}
            onDeleteAnnotations={removeAnnotations}
            hoveredInfo={hoveredInfo}
            setHoveredInfo={setHoveredInfo}
            setTooltipPos={setTooltipPos}
            tooltipPos={tooltipPos}
            tooltipLoading={tooltipLoading}
            setTooltipLoading={setTooltipLoading}
            interfacesData={interfacesData}
            fetchTopology={fetchTopology}
            loadingInterfaces={loadingInterfaces}
            setLoadingInterfaces={setLoadingInterfaces}
            onUpdateInterface={updateInterfaceStatus}
            onOpenInteractiveShell={openInteractiveShell}
            onOpenLogs={openPodLogs}
            onRestartPod={beingEdited ? null : handleRestartPod}
            onDeleteNode={beingEdited ? null : handleDeleteNode}
            onDeleteLink={beingEdited ? null : handleDeleteLink}
            onDeleteExternal={beingEdited ? null : handleDeleteExternal}
            onShowError={(msg) => showError('Operation failed', msg)}
            searchQuery={graphSearchQuery}
            isBusy={isBusy}
            onStartCapture={openCapture}
            onStartTC={openTC}
            onStartTrace={openTrace}
            onStartIperf={openIperf}
            trace={traceViz}
          />
        </ReactFlowProvider>
      </div>

      {/* Render multiple open terminals */}
      {openShells.map((shell) => (
        <PodInteractiveShellModal
          key={shell.id}
          shellId={shell.id}
          podName={shell.podName}
          namespace={namespace}
          shellMode={shell.shellMode}
          shellLabel={shell.shellLabel}
          zIndex={shell.zIndex}
          minimized={!!shell.minimized}
          onClose={() => closeInteractiveShell(shell.id)}
          onMinimize={() => minimizeShell(shell.id)}
          onBringToFront={() => bringShellToFront(shell.id)}
        />
      ))}

      {openLogs.map((win) => (
        <PodLogsModal
          key={win.id}
          logId={win.id}
          podName={win.podName}
          namespace={namespace}
          zIndex={win.zIndex}
          minimized={!!win.minimized}
          onClose={() => closePodLogs(win.id)}
          onMinimize={() => minimizePodLogs(win.id)}
          onBringToFront={() => bringPodLogsToFront(win.id)}
        />
      ))}

      {/* Render open capture panels */}
      {openCaptures.map((cap) => (
        <CapturePanel
          key={cap.id}
          captureId={cap.id}
          namespace={namespace}
          pod={cap.pod}
          iface={cap.iface}
          zIndex={cap.zIndex}
          minimized={!!cap.minimized}
          onClose={() => closeCapture(cap.id)}
          onMinimize={() => minimizeCapture(cap.id)}
          onBringToFront={() => bringCaptureToFront(cap.id)}
        />
      ))}

      {/* Render open traffic-control panels */}
      {openTCs.map((tc) => (
        <TCPanel
          key={tc.id}
          namespace={namespace}
          pod={tc.pod}
          iface={tc.iface}
          focusToken={tc.focusToken}
          interfaces={podInterfaces(tc.pod)}
          peers={podPeers(tc.pod)}
          linkSpeeds={podLinkSpeeds(tc.pod)}
          symmetric={!!tc.symmetric}
          zIndex={tc.zIndex}
          minimized={!!tc.minimized}
          onClose={() => closeTC(tc.id)}
          onMinimize={() => minimizeTC(tc.id)}
          onBringToFront={() => bringTCToFront(tc.id)}
        />
      ))}

      {/* Render open throughput test panels */}
      {openIperfs.map((t) => (
        <IperfPanel
          key={t.id}
          namespace={namespace}
          source={t.source}
          nodes={nodes}
          initialDest={t.initialDest}
          zIndex={t.zIndex}
          minimized={!!t.minimized}
          onClose={() => closeIperf(t.id)}
          onMinimize={() => minimizeIperf(t.id)}
          onBringToFront={() => bringIperfToFront(t.id)}
        />
      ))}

      {/* Traceroute control panel (packet animation renders on the graph) */}
      {traceSession && (
        <TracePanel
          key={traceSession.id}
          namespace={namespace}
          source={traceSession.source}
          nodes={nodes}
          edges={edges}
          zIndex={traceSession.z || 1500}
          onViz={setTraceViz}
          onClose={closeTrace}
          onBringToFront={bringTraceToFront}
        />
      )}

      {/* Bottom-centered taskbar with chips for minimized shells and captures */}
      {minimizedCount > 0 && (
        <div className="shell-taskbar" role="toolbar" aria-label="Minimized windows">
          <div className="shell-taskbar-chips">
            {openShells
              .filter((s) => s.minimized)
              .map((shell) => (
                <div key={shell.id} className="shell-taskbar-chip">
                  <button
                    type="button"
                    className="shell-taskbar-chip-restore"
                    onClick={() => restoreShell(shell.id)}
                    title={`Restore shell: ${shell.podName} (${shell.shellMode})`}
                  >
                    <span className="shell-taskbar-chip-icon">▶</span>
                    <span className="shell-taskbar-chip-name">{shell.podName}</span>
                    <span className="shell-taskbar-chip-mode">{shell.shellMode}</span>
                  </button>
                  <button
                    type="button"
                    className="shell-taskbar-chip-close"
                    onClick={() => closeInteractiveShell(shell.id)}
                    title="Close shell"
                  >
                    <CloseIcon className="app-icon" />
                  </button>
                </div>
              ))}
            {openLogs
              .filter((l) => l.minimized)
              .map((win) => (
                <div key={win.id} className="shell-taskbar-chip">
                  <button
                    type="button"
                    className="shell-taskbar-chip-restore"
                    onClick={() => restorePodLogs(win.id)}
                    title={`Restore logs: ${win.podName}`}
                  >
                    <span className="shell-taskbar-chip-icon">
                      <LogsIcon className="app-icon" />
                    </span>
                    <span className="shell-taskbar-chip-name">{win.podName}</span>
                    <span className="shell-taskbar-chip-mode">logs</span>
                  </button>
                  <button
                    type="button"
                    className="shell-taskbar-chip-close"
                    onClick={() => closePodLogs(win.id)}
                    title="Close logs"
                  >
                    <CloseIcon className="app-icon" />
                  </button>
                </div>
              ))}
            {openCaptures
              .filter((c) => c.minimized)
              .map((cap) => (
                <div key={cap.id} className="shell-taskbar-chip">
                  <button
                    type="button"
                    className="shell-taskbar-chip-restore"
                    onClick={() => restoreCapture(cap.id)}
                    title={`Restore capture: ${cap.pod} · ${cap.iface}`}
                  >
                    <span className="shell-taskbar-chip-icon">
                      <PcapIcon />
                    </span>
                    <span className="shell-taskbar-chip-name">{cap.pod}</span>
                    <span className="shell-taskbar-chip-mode">{cap.iface}</span>
                  </button>
                  <button
                    type="button"
                    className="shell-taskbar-chip-close"
                    onClick={() => closeCapture(cap.id)}
                    title="Close capture"
                  >
                    <CloseIcon className="app-icon" />
                  </button>
                </div>
              ))}
            {openTCs
              .filter((t) => t.minimized)
              .map((tc) => (
                <div key={tc.id} className="shell-taskbar-chip">
                  <button
                    type="button"
                    className="shell-taskbar-chip-restore"
                    onClick={() => restoreTC(tc.id)}
                    title={`Restore traffic control: ${tc.pod}`}
                  >
                    <span className="shell-taskbar-chip-icon">
                      <SlidersIcon />
                    </span>
                    <span className="shell-taskbar-chip-name">{tc.pod}</span>
                    <span className="shell-taskbar-chip-mode">tc</span>
                  </button>
                  <button
                    type="button"
                    className="shell-taskbar-chip-close"
                    onClick={() => closeTC(tc.id)}
                    title="Close traffic control"
                  >
                    <CloseIcon className="app-icon" />
                  </button>
                </div>
              ))}
            {openIperfs
              .filter((t) => t.minimized)
              .map((t) => (
                <div key={t.id} className="shell-taskbar-chip">
                  <button
                    type="button"
                    className="shell-taskbar-chip-restore"
                    onClick={() => restoreIperf(t.id)}
                    title={`Restore throughput test: ${t.source}`}
                  >
                    <span className="shell-taskbar-chip-icon">
                      <GaugeIcon className="app-icon" />
                    </span>
                    <span className="shell-taskbar-chip-name">{t.source}</span>
                    <span className="shell-taskbar-chip-mode">iperf</span>
                  </button>
                  <button
                    type="button"
                    className="shell-taskbar-chip-close"
                    onClick={() => closeIperf(t.id)}
                    title="Close throughput test"
                  >
                    <CloseIcon className="app-icon" />
                  </button>
                </div>
              ))}
          </div>
          {minimizedCount > 1 && (
            <button
              type="button"
              className="shell-taskbar-close-all"
              onClick={closeMinimized}
              title="Close every minimized window"
            >
              Close all ({minimizedCount})
            </button>
          )}
        </div>
      )}
      <ResultDialog open={resultOpen} onClose={() => setResultOpen(false)} result={applyResult} />

      {/* The link tool's dialog, for the two nodes picked on the graph. */}
      {addLinkEnds && (
        <AddLinkDialog
          ends={addLinkEnds}
          kinds={linkKinds.supported ? linkKinds.kinds : null}
          onCancel={() => setAddLinkEnds(null)}
          onSubmit={(spec) => {
            setAddLinkEnds(null);
            applyModifyTopology({ add: { links: [spec] } });
          }}
        />
      )}
      {/* Unified topology input modal: paste JSON or load from file */}
      <TopologyInputModal
        isOpen={topologyInputKind === 'import'}
        onClose={() => setTopologyInputKind(null)}
        title="Import topology"
        icon={UploadIcon}
        description="Paste a topology JSON (or load it from a file). It will deploy the described nodes and links in this namespace."
        warningText="This will deploy all pods and links in the current namespace."
        confirmLabel="Import topology"
        placeholder={'{\n  "nodes": [ ... ],\n  "links": [ ... ]\n}'}
        sampleSnippet={JSON.stringify(
          {
            nodes: [
              {
                name: 'host',
                image: 'alpine:3.24.2',
                type: 'host',
                replicas: 2,
              },
              {
                name: 'router1',
                image: 'quay.io/frrouting/frr:10.7.1',
                type: 'router',
                driver: 'FRRRouterDriver',
              },
            ],
            links: [
              {
                node: 'host-0',
                localIntf: 'eth1',
                peerNode: 'router1',
                peerIntf: 'eth1',
                localIp: '10.0.1.10/24',
                peerIp: '10.0.1.1/24',
              },
              {
                node: 'host-1',
                localIntf: 'eth1',
                peerNode: 'router1',
                peerIntf: 'eth2',
                localIp: ['10.0.2.10/24', 'fd00:2::10/64'],
                peerIp: ['10.0.2.1/24', 'fd00:2::1/64'],
              },
            ],
          },
          null,
          2
        )}
        semanticValidator={validateImportTopologyPayload}
        onSubmit={(json) => {
          try {
            validateImportTopologyPayload(json);
          } catch (err) {
            showError('Invalid topology payload', err.message || 'Invalid JSON payload.');
            return; // keep TopologyInputModal open with the JSON intact
          }
          setTopologyInputKind(null);
          applyImportTopology(json);
        }}
      />

      <TopologyInputModal
        isOpen={topologyInputKind === 'modify'}
        onClose={() => setTopologyInputKind(null)}
        title="Modify topology"
        icon={EditIcon}
        description="Paste a JSON with what to add, delete, update or scale in the current topology."
        confirmLabel="Apply changes"
        placeholder={
          '{\n  "scale": [ ... ],\n  "update": { "nodes": [ ... ], "links": [ ... ] },\n  "add": { "nodes": [ ... ], "links": [ ... ] },\n  "delete": { "nodes": [ ... ], "links": [ ... ] }\n}'
        }
        sampleSnippet={JSON.stringify(
          {
            scale: [{ name: 'host', replicas: 3 }],
            update: {
              nodes: [{ name: 'router1', image: 'quay.io/frrouting/frr:10.7.1' }],
              links: [{ node: 'router1', localIntf: 'eth1', delay: '20ms' }],
            },
            add: {
              nodes: [
                {
                  name: 'newnode',
                  image: 'alpine:3.24.2',
                  type: 'host',
                  driver: 'HostDriver',
                },
              ],
              links: [
                {
                  node: 'host-2',
                  localIntf: 'eth1',
                  peerNode: 'router1',
                  peerIntf: 'eth3',
                  localIp: '10.0.3.10/24',
                  peerIp: '10.0.3.1/24',
                },
                {
                  node: 'newnode',
                  localIntf: 'eth1',
                  peerNode: 'router1',
                  peerIntf: 'eth4',
                  localIp: '10.0.4.10/24',
                  peerIp: '10.0.4.1/24',
                },
              ],
            },
          },
          null,
          2
        )}
        semanticValidator={validateModifyTopologyPayload}
        onSubmit={(json) => {
          try {
            validateModifyTopologyPayload(json);
          } catch (err) {
            showError('Invalid modify payload', err.message || 'Invalid JSON payload.');
            return;
          }
          setTopologyInputKind(null);
          applyModifyTopology(json);
        }}
      />

      <TopologyInputModal
        isOpen={topologyInputKind === 'config'}
        onClose={() => setTopologyInputKind(null)}
        title="Load network configuration"
        icon={SlidersIcon}
        description="Paste a network configuration JSON (targets + actions) to apply driver operations on pods."
        confirmLabel="Apply configuration"
        placeholder={'{\n  "targets": [ { "pod": "...", "actions": [ ... ] } ]\n}'}
        sampleSnippet={JSON.stringify(
          {
            targets: [
              {
                pod: 'host-0',
                actions: [{ type: 'set_default_route', gateway: '10.0.1.1' }],
              },
              {
                pod: 'host-1',
                actions: [{ type: 'set_default_route', gateway: '10.0.2.1' }],
              },
              {
                pod: 'router1',
                actions: [{ type: 'enable_snat', iface: 'eth0' }],
              },
            ],
          },
          null,
          2
        )}
        semanticValidator={validateNetworkConfigure}
        onSubmit={(json) => {
          try {
            validateNetworkConfigure(json);
          } catch (err) {
            showError('Invalid network configuration', err.message || 'Invalid JSON payload.');
            return;
          }
          setTopologyInputKind(null);
          applyLoadNetworkConf(json);
        }}
      />

      {/* AlertModal for confirmations and results */}
      <AlertModal
        isOpen={alertModal.isOpen}
        type={alertModal.type}
        danger={alertModal.danger}
        title={alertModal.title}
        message={alertModal.message}
        onConfirm={alertModal.onConfirm}
        onCancel={alertModal.onCancel}
        confirmText={alertModal.confirmText}
        cancelText={alertModal.cancelText}
        extraContent={(() => {
          if (alertModal.showTopologyOptions) {
            return (
              <label>
                <input
                  type="checkbox"
                  checked={topologyExport.keepUids}
                  onChange={(e) => {
                    const next = { keepUids: e.target.checked };
                    topologyExportRef.current = next;
                    setTopologyExport(next);
                  }}
                />
                Keep link uids
              </label>
            );
          }
          if (alertModal.showImageOptions) {
            const pick = (patch) => {
              const next = { ...imageExportRef.current, ...patch };
              imageExportRef.current = next;
              setImageExport(next);
            };
            return (
              <>
                <label>
                  <input
                    type="radio"
                    name="image-format"
                    checked={imageExport.format === 'png'}
                    onChange={() => pick({ format: 'png' })}
                  />
                  PNG
                </label>
                <label>
                  <input
                    type="radio"
                    name="image-format"
                    checked={imageExport.format === 'svg'}
                    onChange={() => pick({ format: 'svg' })}
                  />
                  SVG
                </label>
                <label>
                  <input
                    type="radio"
                    name="image-format"
                    checked={imageExport.format === 'pdf'}
                    onChange={() => pick({ format: 'pdf' })}
                  />
                  PDF
                </label>
                <label>
                  <input
                    type="checkbox"
                    checked={imageExport.transparent && imageExport.format !== 'pdf'}
                    disabled={imageExport.format === 'pdf'}
                    onChange={(e) => pick({ transparent: e.target.checked })}
                  />
                  Transparent background
                </label>
                <label className="alert-modal-field">
                  Margin
                  <span>
                    <input
                      type="number"
                      min="0"
                      max="400"
                      step="10"
                      value={imageExport.margin}
                      onChange={(e) => pick({ margin: e.target.value })}
                    />
                    px
                  </span>
                </label>
                <label className="alert-modal-field">
                  Scale
                  <select
                    value={imageExport.scale}
                    disabled={imageExport.format !== 'png'}
                    onChange={(e) => pick({ scale: Number(e.target.value) })}
                  >
                    <option value={1}>1x</option>
                    <option value={2}>2x</option>
                    <option value={3}>3x</option>
                    <option value={4}>4x</option>
                  </select>
                </label>
              </>
            );
          }
          if (alertModal.showPositionCheckbox) {
            return (
              <DeleteExtrasCheckboxes
                positionsChecked={clearPositionsChecked}
                positionsLabel="Also delete the saved layout (positions and annotations)"
                onPositionsChange={(v) => {
                  setClearPositionsChecked(v);
                  clearPositionsRef.current = v;
                }}
                filesChecked={clearFilesChecked}
                onFilesChange={(v) => {
                  setClearFilesChecked(v);
                  clearFilesRef.current = v;
                }}
              />
            );
          }
          const hasTiming = !!alertModal.timingData;
          const warnings = Array.isArray(alertModal.warningsList) ? alertModal.warningsList : [];
          if (!hasTiming && warnings.length === 0) return null;
          return (
            <>
              {hasTiming &&
                (() => {
                  const { total, ...phases } = alertModal.timingData;
                  const phaseEntries = Object.entries(phases);
                  return (
                    <div className="am-timing">
                      <div className="am-timing-total">
                        <span className="am-timing-total-label">Duration</span>
                        <span className="am-timing-total-value">{total}</span>
                      </div>
                      {phaseEntries.length > 0 && (
                        <div className="am-timing-phases">
                          {phaseEntries.map(([k, v]) => (
                            <div key={k} className="am-timing-phase">
                              <span className="am-timing-phase-label">{k.replace(/_/g, ' ')}</span>
                              <span className="am-timing-phase-value">{v}</span>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  );
                })()}
              {warnings.length > 0 && (
                <div className="am-warnings">
                  <div className="am-warnings-header">
                    <WarningIcon className="app-icon" /> {warnings.length} warning
                    {warnings.length === 1 ? '' : 's'}
                  </div>
                  <ul className="am-warnings-list">
                    {warnings.map((w, i) => (
                      <li key={i} className="am-warnings-item">
                        {w.node && <span className="am-warnings-node">{w.node}</span>}
                        <span className="am-warnings-detail">{w.detail || w.kind}</span>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </>
          );
        })()}
      />

      {/* ErrorModal for deployment errors */}
      <ErrorModal
        isOpen={deploymentError !== null}
        title={deploymentError?.title || 'Error'}
        details={deploymentError?.details}
        note={deploymentError?.note}
        onClose={() => setDeploymentError(null)}
      />
    </div>
  );
};

export default NetworkGraph;
