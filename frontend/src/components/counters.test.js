import { countersRates } from './counters';

const read = (at, uptime, uid, rx, tx = 0) => ({
  at,
  uptime_ms: uptime,
  pod_uid: uid,
  interfaces: { eth1: { rx_bytes: rx, tx_bytes: tx, rx_packets: rx / 100, tx_packets: tx / 100 } },
});

test('the rate runs on the clock read with the counters, not on when the read came back', () => {
  // 5 s apart on the node, 6.2 s apart at the backend: the exec took longer once.
  const r = countersRates(read(1000, 50000, 'a', 0), read(7200, 55000, 'a', 625000), 'eth1');
  expect(r.rxBits).toBe(1e6);
  expect(r.rxPackets).toBe(1250);
});

test('a backend that sends no clock falls back on its own', () => {
  const r = countersRates(read(1000, 0, '', 0), read(6000, 0, '', 625000), 'eth1');
  expect(r.rxBits).toBe(1e6);
});

test('two reads of different pods, or counters that went back, give no rate', () => {
  expect(
    countersRates(read(1000, 50000, 'a', 9000), read(6000, 99000, 'b', 100), 'eth1')
  ).toBeNull();
  expect(
    countersRates(read(1000, 50000, 'a', 9000), read(6000, 55000, 'a', 100), 'eth1')
  ).toBeNull();
  expect(countersRates(read(1000, 50000, 'a', 0), read(6000, 55000, 'a', 10), 'eth2')).toBeNull();
});
