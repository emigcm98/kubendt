// How a link's kind is drawn and worded. The live graph and the picture
// export share this, so a link looks the same in both.

// The dashes of a wireless link.
export const WIRELESS_DASH = '3 5';

// Half the bolt of a serial link: how far it leans along the cable and how
// far it reaches to each side.
const BOLT_ALONG = 2.5;
const BOLT_ACROSS = 6;

// The stroke of a kind, from the registry of GET /network/link-kinds. A kind
// the registry does not know draws like a link without one.
export const strokeOfKind = (kinds, name) => {
  const stroke = (kinds || []).find((k) => k.name === name)?.stroke;
  return stroke === 'serial' || stroke === 'wireless' ? stroke : 'solid';
};

export const labelOfKind = (kinds, name) =>
  (kinds || []).find((k) => k.name === name)?.label || name || '';

// The points of a link's line from a to b. A serial link gets a bolt in its
// middle, smaller on a short cable, and off the middle when the link has a
// name, whose badge sits there.
export const linkPoints = (a, b, stroke, named = false) => {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const length = Math.hypot(dx, dy);
  if (stroke !== 'serial' || length < 1) return [a, b];
  const ux = dx / length;
  const uy = dy / length;
  const across = Math.min(BOLT_ACROSS, length / 10);
  const along = (across * BOLT_ALONG) / BOLT_ACROSS;
  const at = named ? 0.34 : 0.5;
  const cx = a.x + dx * at;
  const cy = a.y + dy * at;
  return [
    a,
    { x: cx + ux * along - uy * across, y: cy + uy * along + ux * across },
    { x: cx - ux * along + uy * across, y: cy - uy * along - ux * across },
    b,
  ];
};

export const pathOf = (points) =>
  points.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(2)},${p.y.toFixed(2)}`).join(' ');

// A speed in tc units as people read it: "1544kbit" is "1.544 Mbit/s".
export const speedText = (rate) => {
  const m = /^\s*([0-9]+(?:\.[0-9]+)?)\s*([kmg]?)bit\s*$/i.exec(String(rate ?? ''));
  if (!m) return rate || '';
  const bits = parseFloat(m[1]) * { '': 1, k: 1e3, m: 1e6, g: 1e9 }[m[2].toLowerCase()];
  if (bits >= 1e9) return `${+(bits / 1e9).toFixed(3)} Gbit/s`;
  if (bits >= 1e6) return `${+(bits / 1e6).toFixed(3)} Mbit/s`;
  return `${+(bits / 1e3).toFixed(3)} kbit/s`;
};

// A link without a kind: it carries whatever the cluster gives its pods.
export const NO_KIND_TEXT = 'Default, cluster speed';

// A kind as a panel words it: "Serial, 1.544 Mbit/s", or the name alone for
// one without a speed.
export const kindText = (kinds, name) => {
  if (!name) return NO_KIND_TEXT;
  const kind = (kinds || []).find((k) => k.name === name);
  if (!kind) return name || '';
  return kind.rate ? `${kind.label}, ${speedText(kind.rate)}` : kind.label;
};

// The legend: one entry per stroke other than the plain one that some link
// uses, named by the kinds that use it, in the registry's order.
export const legendEntries = (kinds, edges) => {
  const used = new Set((edges || []).map((e) => e.data?.kind).filter(Boolean));
  const out = [];
  (kinds || []).forEach((k) => {
    const stroke = strokeOfKind(kinds, k.name);
    if (!used.has(k.name) || stroke === 'solid') return;
    const entry = out.find((e) => e.stroke === stroke);
    if (entry) entry.label += `, ${k.label}`;
    else out.push({ stroke, label: k.label });
  });
  return out;
};
