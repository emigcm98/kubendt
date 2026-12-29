import { commandOf, commandText, driverLabel } from './names';

test('a driver is called by what it runs', () => {
  expect(
    ['HostDriver', 'LinuxSwitchDriver', 'FRRRouterDriver', 'FaucetControllerDriver'].map(
      driverLabel
    )
  ).toEqual(['Linux', 'Linux', 'FRR', 'Faucet']);
  expect(driverLabel('OpenVSwitchDriver')).toBe('Open vSwitch');
});

test('a command is a shell line, or the list it is', () => {
  for (const command of [[], ['sh', '-c', 'ip a && sleep 1'], ['nginx', '-g', 'daemon off;']]) {
    expect(commandOf(commandText(command))).toEqual(command);
  }
  expect(commandOf('[ -f /ready ]')).toEqual(['sh', '-c', '[ -f /ready ]']);
});
