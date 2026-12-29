// How the cables of a graph and the names at their ends are laid out.
import { NODE_SIZE } from './CustomNode';
import { iconOf, labelRadii } from './nodeIcons';

// Distance between two links drawn between the same pair of nodes, and the
// most a bundle may spread so its cables still leave the node body.
const PARALLEL_LINK_GAP = 16;
const PARALLEL_LINK_SPREAD = NODE_SIZE * 0.56;

// How far each link is moved sideways, so that none of the links between the
// same two pods hides another. ends are {src, dst} pairs.
export const parallelLinks = (ends) => {
  // The sign follows the sorted pair, so both directions agree.
  const pairKey = (a, b) => (a < b ? `${a}|${b}` : `${b}|${a}`);
  const siblings = new Map();
  ends.forEach(({ src, dst }, i) => {
    const key = pairKey(src, dst);
    if (!siblings.has(key)) siblings.set(key, []);
    siblings.get(key).push(i);
  });
  return ends.map(({ src, dst }, i) => {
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
  });
};

// How far an interface's name sits from its node's centre comes from the icon
// (labelRadii in nodeIcons.js), and a bundle's alternate names sit this much
// further along.
const LABEL_STAGGER = NODE_SIZE * 0.45;

// Where a link's two interface names go, on its cable, with the ends of the
// cable itself and its middle, for the link's own name. data is the edge's.
export const labelPoints = (sourceNode, targetNode, data) => {
  const centre = (n) => ({ x: n.position.x + NODE_SIZE / 2, y: n.position.y + NODE_SIZE / 2 });
  const sc = centre(sourceNode);
  const tc = centre(targetNode);
  const dx = tc.x - sc.x;
  const dy = tc.y - sc.y;
  const length = Math.hypot(dx, dy) || 1;
  const ux = dx / length;
  const uy = dy / length;
  // Parallel links are drawn shifted along the normal (LinkEdge), and their
  // names move with them.
  const offset = data?.offset || 0;
  const ox = -uy * offset;
  const oy = ux * offset;
  // On the cable, at the distance where it crosses the node's ellipse (radius
  // h sideways, v up and down), so a diagonal name never drifts off it, which
  // matters on a switch with links at many angles. The shift down, to clear
  // the node's own name, fades with how level the link is.
  const sr = labelRadii(iconOf(sourceNode.data), NODE_SIZE);
  const tr = labelRadii(iconOf(targetNode.data), NODE_SIZE);
  const vfactor = Math.abs(uy);
  const srcR = 1 / Math.hypot(ux / sr.h, uy / sr.v);
  const tgtR = 1 / Math.hypot(ux / tr.h, uy / tr.v);
  // The names of a bundle move along the cable by column, with the columns
  // squeezed together when the cable is short.
  const columns = data?.labelColumns || 1;
  const stagger =
    columns > 1
      ? (data?.labelStep || 0) *
        Math.min(
          LABEL_STAGGER,
          Math.max(0, (length - srcR - tgtR - LABEL_STAGGER) / (2 * (columns - 1)))
        )
      : 0;
  return {
    from: { x: sc.x + ox, y: sc.y + oy },
    to: { x: tc.x + ox, y: tc.y + oy },
    middle: { x: (sc.x + tc.x) / 2 + ox, y: (sc.y + tc.y) / 2 + oy },
    source: {
      x: sc.x + ux * (srcR + stagger) + ox,
      y: sc.y + uy * (srcR + stagger) + sr.s * vfactor + oy,
    },
    target: {
      x: tc.x - ux * (tgtR + stagger) + ox,
      y: tc.y - uy * (tgtR + stagger) + tr.s * vfactor + oy,
    },
  };
};
