// What a modify changes and what that does to the pods, in words. The modify
// and the pods are the ones the difference route answers.
import { listed } from './draft';

// How the panel calls the fields of a node and a link.
const WORDS = {
  env: 'variables',
  mounts: 'files',
  commands: 'start command',
  readiness: 'readiness check',
  nodeName: 'worker',
  privileged: 'privileges',
  expose: 'ports',
  mtu: 'MTU',
};
const wordOf = (field) => WORDS[field] || field;
const IDENTITY = new Set(['name', 'type', 'node', 'localIntf', 'peerNode', 'peerIntf']);

const fieldsOf = (update, also = []) =>
  [...also, ...Object.keys(update).filter((f) => !IDENTITY.has(f))].map(wordOf);

// Why a pod starts again, with the fields called as above.
const whyText = (why) =>
  why.replace(/^(the node changes: )(.*)$/, (_, says, fields) =>
    [says, fields.split(', ').map(wordOf).join(', ')].join('')
  );

const endsOf = (l) =>
  [
    [l.node, l.localIntf],
    [l.peerNode, l.peerIntf],
  ].map(([node, intf]) => `${node === 'external' ? l.peerLabel || node : node}:${intf}`);

const linkText = (l) => endsOf(l).join(' - ');
// Whichever end each side starts at.
const linkKey = (l) =>
  [`${l.node}:${l.localIntf}`, `${l.peerNode}:${l.peerIntf}`]
    .map((end) => end.replace(/^(.*)-0:/, '$1:'))
    .sort()
    .join(' ');

// What a group of the changes is called when it is the configuration.
const CONFIGURATION = 'Configuration taken away';

// The changes by kind, {what, items}, only the kinds there are. start is what
// the lab was drawn from, and removed the configuration that goes, a line each.
export const changesOf = (modify, start, removed = []) => {
  const { add = {}, delete: gone = {}, update = {}, scale = [], positions = {} } = modify || {};
  const replicas = new Map(start.draft.nodes.map((n) => [n.name, n.replicas || 1]));

  const nodes = new Map((update.nodes || []).map((n) => [n.name, fieldsOf(n)]));
  for (const s of scale) {
    const now = `${replicas.get(s.name)} to ${s.replicas} replicas`;
    nodes.set(s.name, [...(nodes.get(s.name) || []), now]);
  }

  // The same link with another address is deleted and made.
  const deleted = new Set((gone.links || []).map(linkKey));
  const again = (add.links || []).filter((l) => deleted.has(linkKey(l)));
  const kept = new Set(again.map(linkKey));

  const moved = Object.keys(positions).filter((id) => start.placed[id]).length;
  const drawn = (add.annotations?.length || 0) + (gone.annotations?.length || 0);

  return [
    ['New nodes', (add.nodes || []).map((n) => n.name)],
    ['Deleted nodes', gone.nodes || []],
    ['Changed nodes', [...nodes].map(([name, what]) => `${name} (${what.join(', ')})`)],
    ['New links', (add.links || []).filter((l) => !kept.has(linkKey(l))).map(linkText)],
    ['Deleted links', (gone.links || []).filter((l) => !kept.has(linkKey(l))).map(linkText)],
    ['Links made again', again.map(linkText)],
    [
      'Changed links',
      (update.links || []).map(
        (l) => `${linkText(l)} (${fieldsOf(l, 'name' in l ? ['name'] : []).join(', ')})`
      ),
    ],
    [CONFIGURATION, removed],
    [
      'Drawing',
      moved + drawn
        ? [
            listed([
              [moved, 'moved node'],
              [drawn, 'annotation'],
            ]),
          ]
        : [],
    ],
  ]
    .filter(([, items]) => items.length)
    .map(([what, items]) => ({ what, items }));
};

// The changes in one line.
export const changesLine = (changes) => {
  const count = (word) =>
    changes
      .filter((c) => c.what.toLowerCase().includes(word))
      .reduce((n, c) => n + c.items.length, 0);
  const [nodes, links] = [count('nodes'), count('links')];
  const rows = count(CONFIGURATION.toLowerCase());
  if (!nodes && !links && !rows) return 'Only the drawing changes.';
  const what = listed([
    [nodes, 'node'],
    [links, 'link'],
  ]);
  return [
    nodes + links ? `${what} ${nodes + links === 1 ? 'changes' : 'change'}.` : '',
    rows
      ? `${rows} ${rows === 1 ? 'action' : 'actions'} of the configuration ${rows === 1 ? 'goes' : 'go'}.`
      : '',
  ]
    .filter(Boolean)
    .join(' ');
};

// Why a pod starts again for the configuration taken away from it.
const BY_RESTART = 'configuration that goes with a restart';

// What happens to the pods that are there: the ones that start again, by why,
// and the ones that lose configuration. restarts is the pods that start again
// for what is taken away of theirs.
export const effectsOf = (pods, restarts = []) => {
  const again = new Map();
  for (const p of pods.filter((x) => x.change === 'recreated')) {
    const why = whyText(p.why);
    again.set(why, [...(again.get(why) || []), p.pod]);
  }
  if (restarts.length) again.set(BY_RESTART, restarts);
  return {
    again: [...again].map(([why, names]) => ({ why, pods: names })),
    lost: pods.filter((p) => p.forgets?.length && p.change !== 'deleted'),
  };
};
