// A trace's legs against the graph's edges. The backend names the cable of
// each leg by the pods and interfaces at its ends, which is how an edge is
// found: an edge's id is only the place of its link in the list.

// The edge a leg runs on. With no interfaces to tell (an older backend), the
// first cable between the two nodes.
export const edgeOfLeg = (edges, leg) => {
  if (!leg) return null;
  const between = (edges || []).filter(
    (e) =>
      (e.source === leg.from && e.target === leg.to) ||
      (e.source === leg.to && e.target === leg.from)
  );
  const named = between.find((e) =>
    e.source === leg.from
      ? e.data?.localIntf === leg.fromIface && e.data?.peerIntf === leg.toIface
      : e.data?.localIntf === leg.toIface && e.data?.peerIntf === leg.fromIface
  );
  return named || between[0] || null;
};

// How far an edge is drawn from the line between its nodes' centres. The
// shift goes by the edge's own direction, source to target, as LinkEdge draws
// it, so a leg crossed the other way stays on the same cable.
export const edgeShift = (edge, sourceCenter, targetCenter) => {
  const offset = edge?.data?.offset || 0;
  if (!offset || !sourceCenter || !targetCenter) return { x: 0, y: 0 };
  const dx = targetCenter.x - sourceCenter.x;
  const dy = targetCenter.y - sourceCenter.y;
  const len = Math.hypot(dx, dy) || 1;
  return { x: (-dy / len) * offset, y: (dx / len) * offset };
};

// A hop of the stream put in the list: a hop sent again, when the next one
// settled which cable it took, takes the place of the first by its TTL.
export const putHop = (hops, hop) =>
  hops.some((h) => h.ttl === hop.ttl)
    ? hops.map((h) => (h.ttl === hop.ttl ? hop : h))
    : [...hops, hop];
