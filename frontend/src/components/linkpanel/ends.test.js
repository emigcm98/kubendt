import { shapingText } from './ends';

test('a shaping in one line', () => {
  expect(
    shapingText({ qdisc: 'netem', delay: '10ms', jitter: '2ms', loss: '1%', rate: '5mbit' })
  ).toBe('delay 10ms ±2ms, loss 1%, rate 5mbit');
  expect(shapingText({ qdisc: 'tbf', rate: '2mbit' })).toBe('rate 2mbit');
  expect(shapingText({ qdisc: 'netem' })).toBe('netem');
});

test('a Gilbert-Elliott loss and a slot say so, alone too', () => {
  expect(
    shapingText({ qdisc: 'netem', loss_model: 'gemodel', gemodel: { p: '1%', r: '10%' } })
  ).toBe('bursty loss 1%');
  expect(shapingText({ qdisc: 'netem', slot: { min_delay: '20ms', packets: 4 } })).toBe(
    'slot 20ms'
  );
  expect(
    shapingText({
      qdisc: 'netem',
      delay: '5ms',
      loss_model: 'gemodel',
      gemodel: { p: '1%' },
      slot: { min_delay: '20ms' },
    })
  ).toBe('delay 5ms, bursty loss 1%, slot 20ms');
});
