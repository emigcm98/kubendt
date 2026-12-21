// Where the provider's sign-in stands, from its own settings: off, short of
// a value, or offered, and who decides the roles then.
const NEEDED = [
  'KUBENDT_OIDC_ISSUER',
  'KUBENDT_OIDC_CLIENT_ID',
  'KUBENDT_OIDC_CLIENT_SECRET',
  'KUBENDT_OIDC_REDIRECT_URL',
];
export const signInNote = (entries) => {
  const by = Object.fromEntries(entries.map((e) => [e.key, e]));
  const has = (key) => (by[key]?.secret ? by[key].set : Boolean(by[key]?.value));
  if (by.KUBENDT_OIDC_ENABLED?.value !== 'true') {
    return 'Off: accounts sign in with a password.';
  }
  const missing = NEEDED.filter((key) => !has(key)).map((key) => by[key]?.label.toLowerCase());
  if (missing.length) return `On, but not offered yet: it lacks the ${missing.join(', ')}.`;
  const roles = has('KUBENDT_OIDC_ADMIN_GROUP')
    ? "the provider's groups decide who is an admin"
    : 'roles are kept in KubeNDT';
  return `Offered on the login page, next to the passwords, and ${roles}.`;
};
