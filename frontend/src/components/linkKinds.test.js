import {
  kindText,
  labelOfKind,
  legendEntries,
  linkPoints,
  pathOf,
  speedText,
  strokeOfKind,
} from './linkKinds';

const KINDS = [
  { name: 'ethernet', label: 'Ethernet', rate: '10mbit', stroke: 'solid' },
  { name: 'gigabitethernet', label: 'GigabitEthernet', rate: '1gbit', stroke: 'solid' },
  { name: 'serial', label: 'Serial', rate: '1544kbit', stroke: 'serial' },
  { name: 'radio', label: 'Radio', stroke: 'wireless' },
  { name: 'wifi', label: 'Wi-Fi', stroke: 'wireless' },
  { name: 'laser', label: 'Laser', stroke: 'beam' },
];

test('a kind draws with the stroke the registry gives it, anything else plain', () => {
  expect(strokeOfKind(KINDS, 'serial')).toBe('serial');
  expect(strokeOfKind(KINDS, 'wifi')).toBe('wireless');
  expect(strokeOfKind(KINDS, 'ethernet')).toBe('solid');
  expect(strokeOfKind(KINDS, 'laser')).toBe('solid');
  expect(strokeOfKind(KINDS, 'coax')).toBe('solid');
  expect(strokeOfKind([], 'serial')).toBe('solid');
  expect(strokeOfKind(undefined, undefined)).toBe('solid');
});

test('a serial link has a bolt in its middle and still ends where it must', () => {
  const a = { x: 0, y: 0 };
  const b = { x: 200, y: 0 };
  expect(linkPoints(a, b, 'solid')).toEqual([a, b]);
  expect(linkPoints(a, b, 'wireless')).toEqual([a, b]);
  const bolt = linkPoints(a, b, 'serial');
  expect(bolt).toHaveLength(4);
  expect(bolt[0]).toBe(a);
  expect(bolt[3]).toBe(b);
  // It goes past the middle on one side and comes back on the other, steep.
  expect(bolt[1].x).toBeGreaterThan(100);
  expect(bolt[2].x).toBeLessThan(100);
  expect(Math.sign(bolt[1].y)).toBe(-Math.sign(bolt[2].y));
  expect((bolt[1].x + bolt[2].x) / 2).toBeCloseTo(100);
  expect(Math.abs(bolt[1].y - bolt[2].y)).toBeGreaterThan(bolt[1].x - bolt[2].x);
});

test('the bolt shrinks on a short cable and leaves the middle to a name', () => {
  const short = linkPoints({ x: 0, y: 0 }, { x: 20, y: 0 }, 'serial');
  expect(Math.abs(short[1].y)).toBeLessThanOrEqual(2);
  expect(short[1].x - short[2].x).toBeLessThanOrEqual(5);
  const named = linkPoints({ x: 0, y: 0 }, { x: 200, y: 0 }, 'serial', true);
  expect(named[1].x).toBeLessThan(100);
  const none = { x: 5, y: 5 };
  expect(linkPoints(none, { ...none }, 'serial')).toHaveLength(2);
});

test('the path of the points', () => {
  expect(
    pathOf([
      { x: 0, y: 0 },
      { x: 1.234, y: 2 },
    ])
  ).toBe('M0.00,0.00 L1.23,2.00');
});

test('a speed in tc units as people read it', () => {
  expect(speedText('1544kbit')).toBe('1.544 Mbit/s');
  expect(speedText('100mbit')).toBe('100 Mbit/s');
  expect(speedText('1gbit')).toBe('1 Gbit/s');
  expect(speedText('10gbit')).toBe('10 Gbit/s');
  expect(speedText('64kbit')).toBe('64 kbit/s');
  expect(speedText('')).toBe('');
  expect(speedText('fast')).toBe('fast');
});

test('a kind worded for a panel', () => {
  expect(kindText(KINDS, 'serial')).toBe('Serial, 1.544 Mbit/s');
  expect(kindText(KINDS, 'radio')).toBe('Radio');
  expect(kindText(KINDS, 'coax')).toBe('coax');
  expect(kindText(KINDS, '')).toBe('Default, cluster speed');
  expect(kindText(KINDS, null)).toBe('Default, cluster speed');
  expect(labelOfKind(KINDS, 'wifi')).toBe('Wi-Fi');
  expect(labelOfKind([], 'wifi')).toBe('wifi');
});

test('the legend names the strokes in use that are not the plain one', () => {
  const edge = (kind) => ({ data: { kind } });
  expect(legendEntries(KINDS, [edge('ethernet'), edge(null), edge('gigabitethernet')])).toEqual([]);
  expect(legendEntries(KINDS, [edge('wifi'), edge('serial'), edge('radio'), edge('wifi')])).toEqual(
    [
      { stroke: 'serial', label: 'Serial' },
      { stroke: 'wireless', label: 'Radio, Wi-Fi' },
    ]
  );
  expect(legendEntries(KINDS, [edge('wifi')])).toEqual([{ stroke: 'wireless', label: 'Wi-Fi' }]);
  expect(legendEntries([], [edge('serial')])).toEqual([]);
});
