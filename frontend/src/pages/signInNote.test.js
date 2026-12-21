import { signInNote } from './signInNote';

const entry = (key, label, more) => ({ key, label, value: '', ...more });
const settings = (over = {}) =>
  [
    entry('KUBENDT_OIDC_ENABLED', 'Sign-in with a provider', { value: 'false' }),
    entry('KUBENDT_OIDC_ISSUER', 'Issuer address'),
    entry('KUBENDT_OIDC_CLIENT_ID', 'Client ID'),
    entry('KUBENDT_OIDC_CLIENT_SECRET', 'Client secret', { secret: true, set: false }),
    entry('KUBENDT_OIDC_REDIRECT_URL', 'Callback address'),
    entry('KUBENDT_OIDC_ADMIN_GROUP', 'Group of admins'),
  ].map((e) => ({ ...e, ...(over[e.key] || {}) }));

const ready = {
  KUBENDT_OIDC_ENABLED: { value: 'true' },
  KUBENDT_OIDC_ISSUER: { value: 'https://idp.example/application/o/kubendt/' },
  KUBENDT_OIDC_CLIENT_ID: { value: 'kubendt' },
  KUBENDT_OIDC_CLIENT_SECRET: { set: true },
  KUBENDT_OIDC_REDIRECT_URL: { value: 'https://kubendt.example/api/auth/sso/callback' },
};

describe('signInNote', () => {
  test('off until it is switched on', () => {
    expect(signInNote(settings())).toMatch(/^Off/);
  });

  test('on names what it still lacks, the secret by whether it is set', () => {
    const note = signInNote(settings({ ...ready, KUBENDT_OIDC_CLIENT_SECRET: { set: false } }));
    expect(note).toBe('On, but not offered yet: it lacks the client secret.');
  });

  test('offered says who decides the roles', () => {
    expect(signInNote(settings(ready))).toMatch(/roles are kept in KubeNDT/);
    expect(
      signInNote(settings({ ...ready, KUBENDT_OIDC_ADMIN_GROUP: { value: 'kubendt-admins' } }))
    ).toMatch(/the provider's groups decide who is an admin/);
  });
});
