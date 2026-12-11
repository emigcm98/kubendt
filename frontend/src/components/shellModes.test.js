import { preferredShellMode } from './shellModes';

const SH = { mode: 'sh', label: 'pod shell (sh)' };
const SERIAL = { mode: 'serial', label: 'serial console (attach)' };
const TOOLBOX = { mode: 'toolbox', label: 'network tools (toolbox)' };

test('a double-click opens the node, never its toolbox', () => {
  expect(preferredShellMode([SH, TOOLBOX])).toBe('sh');
  expect(preferredShellMode([SH, SERIAL, TOOLBOX])).toBe('serial');
  expect(preferredShellMode([])).toBe('sh');
  expect(preferredShellMode()).toBe('sh');
});

test("a driver's own console goes first", () => {
  const vtysh = { mode: 'vtysh', label: 'vtysh console' };
  const vyos = { mode: 'vyos', label: 'VyOS CLI (ssh)' };
  expect(preferredShellMode([SH, vtysh, TOOLBOX])).toBe('vtysh');
  expect(preferredShellMode([SH, SERIAL, vyos])).toBe('vyos');
});
