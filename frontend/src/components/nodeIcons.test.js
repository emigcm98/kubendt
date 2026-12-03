import fs from 'fs';
import path from 'path';
import {
  NODE_ICONS,
  dotPlace,
  iconName,
  iconOf,
  labelDrop,
  labelRadii,
  specType,
} from './nodeIcons';

test('a node is drawn by the icon it names, its type otherwise', () => {
  expect(iconName({ type: 'host', icon: 'desktop' })).toBe('desktop');
  expect(iconName({ type: 'host' })).toBe('server');
  expect(iconName({ type: 'router' })).toBe('router');
  expect(iconName({ type: 'switch' })).toBe('switch');
  // a name a newer backend knows and this frontend does not
  expect(iconName({ type: 'host', icon: 'satellite' })).toBe('unknown');
  // the external network is the cloud whatever it names
  expect(iconName({ type: 'external', icon: 'desktop' })).toBe('external');
  expect(iconOf({ type: 'external' }).src).toBeTruthy();
  // before the node's spec is known
  expect(iconName(undefined)).toBe('server');
});

test('a tall drawing hangs its labels lower, a flat one raises its dot', () => {
  expect(labelDrop(NODE_ICONS.server)).toBe(1.5);
  expect(labelDrop(NODE_ICONS.switch)).toBe(1);
  expect(dotPlace(NODE_ICONS.switch, 64)).toEqual({ bottom: 64 / 5, right: 64 / 8 });
  expect(dotPlace(NODE_ICONS.router, 64)).toEqual({ bottom: 64 / 7, right: 64 / 10 });
  expect(labelRadii(NODE_ICONS.desktop, 64).v).toBeGreaterThan(labelRadii(NODE_ICONS.hub, 64).v);
});

// The picture export inlines every drawing in one document, where two that
// share an id would share a gradient.
test('no two node drawings share an id', () => {
  const dir = path.join(__dirname, '../assets/images/nodes');
  const seen = {};
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.svg'))) {
    const text = fs.readFileSync(path.join(dir, file), 'utf8');
    for (const [, id] of text.matchAll(/\bid="([^"]+)"/g)) {
      expect(seen[id] ? `${id} in ${seen[id]} and ${file}` : id).toBe(id);
      seen[id] = file;
    }
  }
});

test("a node named by its driver alone is drawn with the driver's type until the lab answers", () => {
  const types = { FRRRouterDriver: 'router', OpenVSwitchDriver: 'switch', HostDriver: 'host' };
  expect(specType({ driver: 'FRRRouterDriver' }, types)).toBe('router');
  expect(specType({ driver: 'OpenVSwitchDriver' }, types)).toBe('switch');
  expect(specType({ type: 'switch', driver: 'FRRRouterDriver' }, types)).toBe('switch');
  // the drivers not read yet, or one this list lacks
  expect(specType({ driver: 'FRRRouterDriver' }, {})).toBe('host');
  expect(
    specType({ driver: 'FaucetControllerDriver' }, { FaucetControllerDriver: 'controller' })
  ).toBe('host');
});

// The PDF export cannot draw a <use>: a drawing that reuses its own shape
// came out black there.
test('no node drawing reuses a shape with <use>', () => {
  const dir = path.join(__dirname, '../assets/images/nodes');
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.svg'))) {
    expect(`${file}: ${/<use\b/.test(fs.readFileSync(path.join(dir, file), 'utf8'))}`).toBe(
      `${file}: false`
    );
  }
});
