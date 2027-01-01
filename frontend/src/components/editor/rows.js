// The configuration applied on a pod, as its history has it, in words, and how
// its rows stand with the draft.
import { groupHistoryByCapability } from '../podpanel/history';
import { rowKey } from './draft';

const blank = (v) =>
  v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0);

// A value that says what it is by itself, as an interface or an address. A
// number does not.
const telling = (v) => typeof v === 'string' && !/^-?\d+(\.\d+)?$/.test(v.trim());

const wordOf = (key, value) => {
  const name = key.replace(/_/g, ' ');
  if (value === true) return name;
  if (value === false) return `no ${name}`;
  if (Array.isArray(value)) return `${name} ${value.join(' ')}`;
  if (typeof value === 'object') {
    return Object.entries(value)
      .filter(([, v]) => !blank(v) && typeof v !== 'object')
      .map(([k, v]) => `${k.replace(/_/g, ' ')} ${v}`)
      .join(', ');
  }
  return telling(value) ? value : `${name} ${value}`;
};

// What an action names, in few words: eth2 · 10.0.2.1/24.
export const namesOf = (action = {}) =>
  Object.entries(action)
    .filter(([key, value]) => key !== 'type' && key !== 'options' && !blank(value))
    .map(([key, value]) => wordOf(key, value))
    .filter(Boolean)
    .join(' · ');

const typeOf = (row) => row.action_type || row.action?.type || 'unknown';

// What the driver calls an action, its type when it has no name for it.
export const actionLabel = (row, driver) => {
  const type = typeOf(row);
  for (const cap of driver?.capabilities || []) {
    const method = (cap.methods || []).find((m) => m.name === type);
    if (method) return method.label || type;
  }
  return type;
};

// A row in one line, for where it is told away from its pod's panel.
export const textOf = (row, driver) =>
  [actionLabel(row, driver), namesOf(row.action)].join(' ').trim();

// The rows of a pod by the capability of each, as the driver lists them.
export const groupsOf = (rows, driver) => groupHistoryByCapability(rows, driver?.capabilities);

// How each row of a pod stands with the draft, by its id: asked to go, or
// going with another, by, and whether its pod starts again for it. marks is
// the rows asked, and plan what undo-conf answered for them, which is the
// last word. Until it comes each row says what it takes by itself.
export const standingOf = (pod, rows, marks, plan) => {
  const asked = new Map(marks.filter((m) => m.pod === pod).map((m) => [m.id, m]));
  const standing = new Map();
  if (!asked.size) return standing;
  const planned = new Map(
    (plan?.rows || []).filter((r) => r.pod === pod && asked.has(r.id)).map((r) => [r.id, r])
  );
  const whole = planned.size === asked.size;
  for (const row of rows) {
    if (!asked.has(row.id)) continue;
    const said = planned.get(row.id);
    standing.set(row.id, {
      asked: true,
      restart: whole ? !!said.restart : !row.undo || !!asked.get(row.id).restart,
      reason: whole ? said.reason || '' : '',
    });
  }
  const take = (id, by) => {
    if (!standing.has(id)) standing.set(id, { asked: false, by });
  };
  if (whole) {
    for (const t of plan.takes || []) if (t.pod === pod && asked.has(t.by)) take(t.id, t.by);
    // One asked that leaves with another is that other's to undo.
    for (const r of planned.values()) {
      if (r.with) standing.set(r.id, { ...standing.get(r.id), by: r.with });
    }
  } else {
    for (const row of rows) {
      if (asked.has(row.id)) for (const id of row.takes || []) take(id, row.id);
    }
  }
  return standing;
};

// What a plan takes away, a line each for the summary, pod by pod: the rows
// asked and, after them, the ones that leave with them. rows is the history of
// the lab, driverOf the driver of a pod and calledOf how the graph calls it.
export const removedOf = (plan, rows, driverOf, calledOf) => {
  if (!plan) return [];
  const byKey = new Map(rows.map((r) => [rowKey({ pod: r.pod_name, id: r.id }), r]));
  const rowOf = ({ pod, id }) => byKey.get(rowKey({ pod, id }));
  const said = (r) => {
    const row = rowOf(r);
    return `${calledOf(r.pod)}: ${row ? textOf(row, driverOf(r.pod)) : r.action}`;
  };
  const withOf = (t) => {
    const by = rowOf({ pod: t.pod, id: t.by });
    return by ? actionLabel(by, driverOf(t.pod)) : 'another';
  };
  const lines = [
    ...(plan.rows || []).map((r) => [r.pod, r.restart ? `${said(r)}, with a restart` : said(r)]),
    ...(plan.takes || []).map((t) => [t.pod, `${said(t)}, with ${withOf(t)}`]),
  ];
  const pods = [...new Set(lines.map(([pod]) => pod))];
  return pods.flatMap((pod) => lines.filter(([of]) => of === pod).map(([, line]) => line));
};
