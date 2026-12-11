// The shell modes the UI knows by name. Any other is a driver's own console.
export const TOOLBOX_SHELL = 'toolbox';
const GENERIC = ['sh', 'serial', TOOLBOX_SHELL];

// The shell a double-click opens, from the shells the node publishes: the
// driver's own console first (vtysh, the VyOS CLI), then the serial console,
// then the pod shell. Never the toolbox's, which is a tool.
export const preferredShellMode = (shells = []) => {
  const own = shells.find((s) => !GENERIC.includes(s.mode));
  if (own) return own.mode;
  if (shells.some((s) => s.mode === 'serial')) return 'serial';
  return 'sh';
};
