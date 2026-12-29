import { imageEntry, imageKnown, imageNote, imageRef } from './images';

test('normalizes the registry, the library namespace and a missing tag', () => {
  expect(imageRef('alpine')).toEqual({ name: 'docker.io/library/alpine', version: ':latest' });
  expect(imageRef('docker.io/alpine:3.24.2')).toEqual({
    name: 'docker.io/library/alpine',
    version: ':3.24.2',
  });
  expect(imageRef('globocom/openvswitch@sha256:abc')).toEqual({
    name: 'docker.io/globocom/openvswitch',
    version: '@sha256:abc',
  });
  expect(imageRef('localhost:5000/kubendt/toolbox:1.8.0')).toEqual({
    name: 'localhost:5000/kubendt/toolbox',
    version: ':1.8.0',
  });
  expect(imageRef('localhost/vyos-router:dev')).toEqual({
    name: 'localhost/vyos-router',
    version: ':dev',
  });
});

test('matches the same name and tag, or the same digest, never a tag to a digest', () => {
  const known = [
    'quay.io/frrouting/frr:10.7.1',
    'globocom/openvswitch@sha256:abc',
    'alpine:3.24.2',
  ];
  expect(imageKnown(known, 'quay.io/frrouting/frr:10.7.1')).toBe(true);
  expect(imageKnown(known, 'quay.io/frrouting/frr:10.6.0')).toBe(false);
  expect(imageKnown(known, 'docker.io/library/alpine:3.24.2')).toBe(true);
  expect(imageKnown(known, 'alpine')).toBe(false);
  expect(imageKnown(known, 'docker.io/globocom/openvswitch@sha256:abc')).toBe(true);
  expect(imageKnown(known, 'globocom/openvswitch:latest')).toBe(false);
  expect(imageKnown([], 'alpine')).toBe(false);
});

test('an image built on site is known by its last name in any registry', () => {
  const known = ['localhost/vyos-router:dev', 'quay.io/frrouting/frr:10.7.1'];
  expect(imageKnown(known, 'registry.example.org/lab/vyos-router:dev')).toBe(true);
  expect(imageKnown(known, 'registry.example.org/lab/vyos-router:other')).toBe(false);
  expect(imageKnown(known, 'registry.example.org/lab/frr:10.7.1')).toBe(false);
});

test('says why a node would run an image its driver was not tried with', () => {
  const frr = { name: 'FRRRouterDriver', knownImages: ['quay.io/frrouting/frr:10.7.1'] };
  const vyos = { name: 'VyOSRouterDriver', knownImages: ['localhost/vyos-router:dev'] };
  const host = { name: 'HostDriver', knownImages: [] };
  const all = [frr, vyos, host];
  expect(imageNote('quay.io/frrouting/frr:10.7.1', frr, all)).toBe('');
  expect(imageNote('reg.example/vyos-router:dev', vyos, all)).toBe('');
  expect(imageNote('anything:1', host, all)).toBe('');
  expect(imageNote('quay.io/frrouting/frr:9.0', frr, all)).toMatch(/was tried with 10.7.1/);
  expect(imageNote('reg.example/vyos-router:dev', frr, all)).toMatch(/image of VyOSRouterDriver/);
  expect(imageNote('mystery:1', frr, all)).toMatch(/No driver was tried with it/);
  expect(imageEntry('reg.example/vyos-router:dev', all).drivers).toEqual(['VyOSRouterDriver']);
});
