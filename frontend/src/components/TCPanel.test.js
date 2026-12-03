import { fromApi, toApi, validateNetem } from './TCPanel';

const netem = (over = {}) => ({ ...fromApi({ qdisc: 'netem', shaped: true }, undefined), ...over });

test('a netem leaves its queue to the platform unless a limit is given', () => {
  expect(netem().limit).toBe(0);
  expect(toApi(netem({ rate: { value: 2, unit: 'mbit' } }))).not.toHaveProperty('limit');
  expect(toApi(netem({ limit: 500 }))).toMatchObject({ limit: 500 });
  expect(validateNetem(netem())).toEqual([]);
  expect(validateNetem(netem({ limit: 2000000 }))).toHaveLength(1);
});

test('the limit comes from what was asked, not from the one tc shows', () => {
  const live = { qdisc: 'netem', shaped: true, rate: '2mbit', limit: 23 };
  // Asked without a limit: the 23 is the platform's, and stays automatic.
  expect(fromApi(live, { rate: '2mbit' }).limit).toBe(0);
  expect(fromApi(live, { rate: '2mbit', limit: 700 }).limit).toBe(700);
  // Shaped outside the history: tc's is all there is.
  expect(fromApi(live, undefined).limit).toBe(23);
});

test('a slot goes out as asked and comes back', () => {
  expect(toApi(netem())).not.toHaveProperty('slot');
  expect(toApi(netem({ slot: { min: 5, max: 0, packets: 0, bytes: 0 } })).slot).toEqual({
    min_delay: '5ms',
  });
  const full = { min: 5, max: 10, packets: 64, bytes: 100000 };
  expect(toApi(netem({ slot: full })).slot).toEqual({
    min_delay: '5ms',
    max_delay: '10ms',
    packets: 64,
    bytes: 100000,
  });
  const back = fromApi(
    { qdisc: 'netem', shaped: true, slot: { min_delay: '5ms', max_delay: '10ms', packets: 64 } },
    undefined
  );
  expect(back.slot).toEqual({ min: 5, max: 10, packets: 64, bytes: 0 });
});

test('what a slot may not be', () => {
  const bad = (slot) =>
    validateNetem(netem({ slot: { min: 0, max: 0, packets: 0, bytes: 0, ...slot } }));
  expect(bad({ min: 5 })).toEqual([]);
  expect(bad({ min: 20, max: 10 })).toEqual(['Slot max cannot be below Slot']);
  expect(bad({ packets: 4 })).toEqual(['A slot max or cap needs a non-zero Slot']);
  expect(bad({ min: 70000 })).toEqual(['Slot must be between 0 and 60000 ms']);
});
