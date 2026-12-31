// GET /drivers lists capabilities inside each driver. This turns it round:
// each capability with the drivers that implement it and what each one runs.

const TYPE_ORDER = ['router', 'switch', 'host', 'controller'];

export const typeRank = (type) => {
  const i = TYPE_ORDER.indexOf(type);
  return i < 0 ? TYPE_ORDER.length : i;
};

export const typeLabel = (type) =>
  type === 'switch' ? 'Switches' : `${type.charAt(0).toUpperCase()}${type.slice(1)}s`;

const byTypeRank = (a, b) => typeRank(a) - typeRank(b) || a.localeCompare(b);

// By type in the order a lab is read, the default of each type first.
export const groupDrivers = (drivers) => {
  const byType = {};
  for (const d of drivers || []) (byType[d.type] = byType[d.type] || []).push(d);
  return Object.keys(byType)
    .sort(byTypeRank)
    .map((type) => ({
      type,
      drivers: byType[type]
        .slice()
        .sort(
          (a, b) =>
            Number(Boolean(b.isDefault)) - Number(Boolean(a.isDefault)) ||
            a.name.localeCompare(b.name)
        ),
    }));
};

// The sample parameters of an example, as a request would carry them.
export const sampleText = (params) =>
  Object.entries(params || {})
    .map(([k, v]) => `${k}=${Array.isArray(v) || typeof v === 'object' ? JSON.stringify(v) : v}`)
    .join('  ');

// What a parameter takes, in a line: its kind, whether it may be left out,
// a closed set or a range, and the hint the backend gives.
export const paramTakes = (p) => {
  const parts = [p.type];
  if (p.required === false) parts.push('optional');
  if (p.choices?.length) parts.push(p.choices.join(' | '));
  if (p.min != null && p.max != null) parts.push(`${p.min} to ${p.max}`);
  return parts.join(', ') + (p.hint ? ` (${p.hint})` : '');
};

const named = (list, key, make) => {
  let found = list.find((x) => x[key.name] === key.value);
  if (!found) {
    found = make();
    list.push(found);
  }
  return found;
};

// Drivers that run the same commands for an action share one block, so a
// capability built on the Linux base reads as one block and its exceptions.
export const capabilityIndex = (drivers) => {
  const caps = [];
  for (const d of groupDrivers(drivers).flatMap((g) => g.drivers)) {
    for (const cap of d.capabilities || []) {
      const entry = named(caps, { name: 'id', value: cap.id }, () => ({
        id: cap.id,
        label: cap.label || cap.id,
        family: cap.family || null,
        description: cap.description || '',
        universal: Boolean(cap.universal),
        drivers: [],
        actions: [],
        reads: [],
      }));
      entry.drivers.push({ name: d.name, type: d.type, isDefault: Boolean(d.isDefault) });
      for (const m of cap.methods || []) {
        const action = named(entry.actions, { name: 'name', value: m.name }, () => ({
          name: m.name,
          label: m.label || '',
          params: m.params || [],
          sample: null,
          drivers: [],
          blocks: [],
          bare: [],
        }));
        action.drivers.push(d.name);
        // A set the driver decides is told on its own page, not as everybody's.
        action.params = action.params.map((p) => {
          const here = (m.params || []).find((x) => x.name === p.name);
          const same =
            here && JSON.stringify(here.choices || []) === JSON.stringify(p.choices || []);
          return same ? p : { ...p, choices: undefined };
        });
        if (!m.example) {
          action.bare.push(d.name);
          continue;
        }
        const commands = m.example.commands || [];
        const block = named(
          action.blocks,
          { name: 'key', value: JSON.stringify(commands) },
          () => ({
            key: JSON.stringify(commands),
            drivers: [],
            commands,
            params: m.example.params || {},
          })
        );
        block.drivers.push(d.name);
      }
      for (const r of cap.inspections || []) {
        const read = named(entry.reads, { name: 'id', value: r.id }, () => ({
          id: r.id,
          label: r.label || r.id,
          columns: r.columns || [],
          drivers: [],
        }));
        read.drivers.push(d.name);
      }
    }
  }
  // A driver that names its interfaces its own way has its own sample: the
  // action shows the one most drivers share, and a block says when its is another.
  for (const action of caps.flatMap((c) => c.actions)) {
    const count = (text) =>
      action.blocks
        .filter((b) => sampleText(b.params) === text)
        .reduce((n, b) => n + b.drivers.length, 0);
    const [most] = action.blocks
      .slice()
      .sort((x, y) => count(sampleText(y.params)) - count(sampleText(x.params)));
    action.sample = most ? most.params : null;
    for (const b of action.blocks) b.ownSample = sampleText(b.params) !== sampleText(action.sample);
  }
  return caps;
};

// Capabilities under their family, in the order the API lists the families
// and by label inside each; one that names no known family goes last.
export const groupCapabilities = (caps, families) => {
  const groups = (families || []).map((f) => ({ key: f.id, title: f.label, capabilities: [] }));
  for (const cap of caps || []) {
    const family = cap.family?.id ? cap.family : { id: 'other', label: 'Other' };
    named(groups, { name: 'key', value: family.id }, () => ({
      key: family.id,
      title: family.label || family.id,
      capabilities: [],
    })).capabilities.push(cap);
  }
  for (const g of groups) {
    g.capabilities.sort((a, b) => (a.label || a.id).localeCompare(b.label || b.id));
  }
  const last = (g) => Number(g.key === 'other');
  return groups.filter((g) => g.capabilities.length > 0).sort((a, b) => last(a) - last(b));
};
