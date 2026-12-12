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
        if (!m.example) {
          action.bare.push(d.name);
          continue;
        }
        if (!action.sample) action.sample = m.example.params || {};
        const commands = m.example.commands || [];
        const block = named(
          action.blocks,
          { name: 'key', value: JSON.stringify(commands) },
          () => ({
            key: JSON.stringify(commands),
            drivers: [],
            commands,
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
  return caps;
};

const typesTitle = (types) => {
  const labels = types.map(typeLabel);
  const rest = labels.slice(1).map((l) => l.toLowerCase());
  if (rest.length === 0) return labels[0];
  return `${[labels[0], ...rest.slice(0, -1)].join(', ')} and ${rest[rest.length - 1]}`;
};

// Capabilities by the node types whose drivers implement them, the widest
// group first, and what the platform runs on any node last.
export const groupCapabilities = (caps) => {
  const groups = [];
  for (const cap of caps || []) {
    const types = [...new Set(cap.drivers.map((d) => d.type))].sort(byTypeRank);
    const key = cap.universal ? '*' : types.join(' ');
    const group = named(groups, { name: 'key', value: key }, () => ({
      key,
      universal: cap.universal,
      types,
      title: cap.universal ? 'On every node' : typesTitle(types),
      capabilities: [],
    }));
    group.capabilities.push(cap);
  }
  for (const g of groups) g.capabilities.sort((a, b) => a.label.localeCompare(b.label));
  const ranks = (g) => g.types.map(typeRank).join(' ');
  return groups.sort(
    (a, b) =>
      Number(a.universal) - Number(b.universal) ||
      b.types.length - a.types.length ||
      ranks(a).localeCompare(ranks(b))
  );
};
