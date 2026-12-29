// What a driver is called on the palette. The rule takes the kind of node off
// its name, the rest are spelled as their makers do.
const NAMES = {
  HostDriver: 'Linux',
  OpenVSwitchDriver: 'Open vSwitch',
  FreeRtrRouterDriver: 'freeRtr',
  XRDRouterDriver: 'Cisco XRd',
};

export const driverLabel = (name) =>
  NAMES[name] || name.replace(/Driver$/, '').replace(/(.)(Router|Switch|Host|Controller)$/, '$1');

// A command as one line to type and back. A line runs in a shell, which is what
// most nodes want. Any other command is written as the JSON list it is.
export const commandText = (command) => {
  if (!command?.length) return '';
  if (command.length === 3 && command[0] === 'sh' && command[1] === '-c') return command[2];
  return JSON.stringify(command);
};

export const commandOf = (text) => {
  const line = text.trim();
  if (!line) return [];
  if (line.startsWith('[')) {
    try {
      const list = JSON.parse(line);
      if (Array.isArray(list) && list.every((part) => typeof part === 'string')) return list;
    } catch {
      /* a shell line that starts with a bracket, as [ -f x ] */
    }
  }
  return ['sh', '-c', line];
};
