import { podLogTailsText } from './podLogTails';

test('words the end of each pod log, the run before a restart first', () => {
  const text = podLogTailsText([
    { pod: 'web-0', restarts: 0, log: 'E: could not resolve' },
    { pod: 'db-0', restarts: 2, previous_log: 'first run', log: 'second run' },
  ]);
  expect(text).toBe(
    'web-0, the end of its log:\nE: could not resolve\n\n' +
      'db-0, restarted 2 times, the end of its log:\nfirst run\n(restarted)\nsecond run'
  );
});

test('nothing for a response without logs', () => {
  expect(podLogTailsText(undefined)).toBe('');
  expect(podLogTailsText([])).toBe('');
});
