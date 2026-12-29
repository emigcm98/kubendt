// What the add-link tool of the graph needs apart from its dialog: the
// interfaces a pod already uses, the next free one, each end's checks and
// the link the modify adds.

// eth0 is the pod's own network and lo its loopback; a link takes neither.
const RESERVED = new Set(['eth0', 'lo']);
// dum<N> is the name of the loopbacks a router adds.
const LOOPBACK_RE = /^dum\d+$/;
// What a Linux interface name may be, as the backend checks it.
const IFACE_RE = /^[A-Za-z0-9_.-]{1,15}$/;

// The interfaces of a pod its links hold, from the graph's links, and those
// the pod reports.
export const usedInterfaces = (pod, edges, interfacesData) => {
  const used = new Set(Object.keys(interfacesData?.[pod]?.interfaces || {}));
  for (const e of edges || []) {
    if (e.source === pod && e.data?.localIntf) used.add(e.data.localIntf);
    if (e.target === pod && e.data?.peerIntf) used.add(e.data.peerIntf);
  }
  return used;
};

// The first free interface of a pod: ethN from eth1 up, or the name its
// driver gives its Nth one (a Cisco XRd router's Gi0-0-0-N, from 0). '' when
// the driver has no name left, as a switch with all its ports taken.
export const nextInterface = (used, naming) => {
  const name = (n) => (naming?.template ? naming.template.replace('%d', n) : `eth${n}`);
  for (let n = naming?.template ? naming.first || 0 : 1; ; n += 1) {
    if (!matchesPattern(name(n), naming)) return '';
    if (!used.has(name(n)) && !(naming?.reserved || []).includes(name(n))) return name(n);
  }
};

const V4_RE = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/;

const v4 = (cidr) => {
  const m = V4_RE.exec(cidr);
  if (!m) return null;
  const parts = m.slice(1, 5).map(Number);
  const bits = Number(m[5]);
  if (parts.some((p) => p > 255) || bits > 32) return null;
  return { addr: parts.reduce((a, p) => a * 256 + p, 0), bits };
};

// An address with its prefix, IPv4 or IPv6, as the backend takes it.
export const validCidr = (cidr) => {
  if (v4(cidr)) return true;
  const [addr, bits] = cidr.split('/');
  return (
    bits !== undefined &&
    /^\d{1,3}$/.test(bits) &&
    Number(bits) <= 128 &&
    addr.includes(':') &&
    /^[0-9A-Fa-f:.]+$/.test(addr)
  );
};

// The addresses typed for one end, one or several split by commas or spaces.
export const addressList = (text) => (text || '').split(/[\s,]+/).filter(Boolean);

const familyOf = (cidr) => (v4(cidr) ? 4 : 6);

// Whether two IPv4 addresses with their prefixes share a subnet; null when
// either is not IPv4, which the backend judges.
export const sameSubnet = (a, b) => {
  const x = v4(a);
  const y = v4(b);
  if (!x || !y) return null;
  const bits = Math.min(x.bits, y.bits);
  const size = 2 ** (32 - bits);
  return Math.floor(x.addr / size) === Math.floor(y.addr / size);
};

// The problem with an end's interface, '' when there is none.
export const ifaceProblem = (iface, used, naming) => {
  if (!iface) {
    return nextInterface(used, naming)
      ? 'Name its interface.'
      : 'Every interface of this node is in use.';
  }
  if (RESERVED.has(iface)) return `${iface} is the pod's own, a link cannot take it.`;
  if (LOOPBACK_RE.test(iface)) return `${iface} is a loopback's name, a link cannot take it.`;
  // Before the general rule, so a name typed the router's way is told the driver's.
  if (!fitsNaming(iface, naming)) return `This node names its interfaces ${namingText(naming)}.`;
  if (!IFACE_RE.test(iface)) return 'Up to 15 letters, digits, dots, dashes or underscores.';
  if (used.has(iface)) return `${iface} is already in use on this node.`;
  return '';
};

// Whether a name is one the node's driver takes, and how the driver says it
// names them.
export const fitsNaming = (iface, naming) =>
  matchesPattern(iface, naming) && !(naming?.reserved || []).includes(iface);
export const namingText = (naming) => naming?.patternHuman || naming?.pattern || '';

// Whether a name fits the pattern of the node's driver. One that does not
// compile here is left to the backend.
function matchesPattern(iface, naming) {
  if (!naming?.pattern) return true;
  try {
    return new RegExp(naming.pattern).test(iface);
  } catch {
    return true;
  }
}

// The problem with an end's addresses, '' when there is none.
export const addressProblem = (text) => {
  const list = addressList(text);
  const bad = list.find((a) => !validCidr(a));
  if (bad) return `${bad} needs its prefix, as 10.0.0.1/30.`;
  if (new Set(list).size !== list.length) return 'An address is there twice.';
  return '';
};

// What the two ends' addresses say together: a problem that keeps the link
// out, as the backend would, and a warning when no IPv4 pair shares a subnet.
export const pairCheck = (a, b) => {
  const x = addressList(a).filter(validCidr);
  const y = addressList(b).filter(validCidr);
  if (!x.length || !y.length) return { problem: '', apart: false };
  const both = x.find((addr) => y.includes(addr));
  if (both) return { problem: `${both} is on both ends.`, apart: false };
  const families = new Set(x.map(familyOf));
  if (!y.some((addr) => families.has(familyOf(addr)))) {
    return { problem: 'The two ends share no address family.', apart: false };
  }
  const pairs = x.flatMap((p) => y.map((q) => sameSubnet(p, q))).filter((r) => r !== null);
  return { problem: '', apart: pairs.length > 0 && !pairs.includes(true) };
};

// The link's own shaping and MTU, empty unless given. The platform applies
// the shaping on both ends, so each direction gets it.
export const SHAPING_FIELDS = [
  ['delay', 'Delay', '10ms'],
  ['jitter', 'Jitter', '2ms'],
  ['loss', 'Loss', '0.5%'],
  ['bandwidth', 'Bandwidth', '50mbit'],
  ['mtu', 'MTU', '1400'],
];

const TIME_RE = /^([0-9]+(?:\.[0-9]+)?)\s*(us|usec|usecs|ms|msec|msecs|s|sec|secs)?$/i;
const PERCENT_RE = /^([0-9]+(?:\.[0-9]+)?)\s*%?$/;
const RATE_RE = /^([0-9]+(?:\.[0-9]+)?)\s*([kmgt]?(?:bit|bps))?$/i;

// A tc time in ms, null when it does not parse.
const ms = (text) => {
  const m = TIME_RE.exec(text);
  if (!m) return null;
  const unit = (m[2] || 'ms').toLowerCase();
  const n = parseFloat(m[1]);
  if (unit.startsWith('us')) return n / 1000;
  return unit.startsWith('s') ? n * 1000 : n;
};

// The problem of each shaping field, by field, with the backend's ranges.
export const shapingProblems = (values, addresses) => {
  const v = (f) => (values[f] || '').trim();
  const out = {};
  const delay = v('delay') ? ms(v('delay')) : 0;
  if (delay === null || delay > 60000) out.delay = 'A time up to 60s, as 10ms.';
  const jitter = v('jitter') ? ms(v('jitter')) : 0;
  if (jitter === null || jitter > 10000) out.jitter = 'A time up to 10s, as 2ms.';
  else if (jitter > 0 && !(delay > 0)) out.jitter = 'Only with a delay.';
  const loss = PERCENT_RE.exec(v('loss'));
  if (v('loss') && (!loss || parseFloat(loss[1]) > 100)) out.loss = 'A percentage, as 0.5%.';
  const rate = RATE_RE.exec(v('bandwidth'));
  if (v('bandwidth') && (!rate || !(parseFloat(rate[1]) > 0))) {
    out.bandwidth = 'A rate, as 50mbit.';
  }
  if (v('mtu')) {
    const mtu = /^\d+$/.test(v('mtu')) ? Number(v('mtu')) : 0;
    const v6 = addresses.some((a) => validCidr(a) && !v4(a));
    if (mtu < 68 || mtu > 65535) out.mtu = 'A whole number of bytes, as 1400.';
    else if (v6 && mtu < 1280) out.mtu = 'IPv6 needs at least 1280.';
  }
  return out;
};

// One address goes as a string, several as a list, as the topology takes them.
const addressField = (text) => {
  const list = addressList(text);
  return list.length > 1 ? list : list[0] || '';
};

// The link a modify adds, in the topology's own fields.
export const linkSpec = (a, b, { kind, name, shaping = {} }) => {
  const spec = {
    node: a.pod,
    localIntf: a.iface,
    peerNode: b.pod,
    peerIntf: b.iface,
    localIp: addressField(a.address),
    peerIp: addressField(b.address),
  };
  if (name) spec.name = name;
  if (kind) spec.kind = kind;
  for (const [field] of SHAPING_FIELDS) {
    const value = (shaping[field] || '').trim();
    if (value) spec[field] = field === 'mtu' && /^\d+$/.test(value) ? Number(value) : value;
  }
  return spec;
};

// The form a link is written in: an interface and addresses on each end, and
// its kind, name and shaping.
export const linkForm = (a, b) => ({
  ends: [
    { iface: a, address: '' },
    { iface: b, address: '' },
  ],
  kind: '',
  name: '',
  shaping: {},
});

const addressText = (v) => (Array.isArray(v) ? v.join(', ') : v || '');

// The form of a link that is there, from its fields in a topology.
export const formOfLink = (link) => ({
  ends: [
    { iface: link.localIntf || '', address: addressText(link.localIp) },
    { iface: link.peerIntf || '', address: addressText(link.peerIp) },
  ],
  kind: link.kind || '',
  name: link.name || '',
  shaping: Object.fromEntries(
    SHAPING_FIELDS.filter(([f]) => link[f]).map(([f]) => [f, String(link[f])])
  ),
});

// The problems of a form, each by its field. An end's `used` are the
// interfaces its pod has taken. An external end has none of its own here.
export const linkProblems = (form, ends) => {
  const ifaces = form.ends.map((f, i) =>
    ends[i].external ? '' : ifaceProblem(f.iface, ends[i].used, ends[i].naming)
  );
  // Both ends on one pod cannot take the same interface.
  const [a, b] = form.ends;
  if (ends[0].pod === ends[1].pod && a.iface && a.iface === b.iface) {
    ifaces[1] = 'Both ends are on this node: give them different interfaces.';
  }
  const addresses = form.ends.map((f) => addressProblem(f.address));
  const pair = pairCheck(a.address, b.address);
  const name =
    form.name.length > 16 || /["/\\]/.test(form.name)
      ? 'Up to 16 characters, no quotes or slashes.'
      : '';
  const shaping = shapingProblems(form.shaping, [
    ...addressList(a.address),
    ...addressList(b.address),
  ]);
  return {
    ifaces,
    addresses,
    pair,
    name,
    shaping,
    any:
      [...ifaces, ...addresses, pair.problem, name].some(Boolean) ||
      Object.keys(shaping).length > 0,
  };
};
