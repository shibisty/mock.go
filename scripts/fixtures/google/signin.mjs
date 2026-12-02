// Runs Google's own auth library (google-auth-library) through its sign-in flows
// against `mock google signin`, with its default endpoints: its HTTP calls to Google's
// hosts are sent to the mock instead. Prints one line per step (what was checked, and
// the request the library sent), then one line per HTTP exchange.
//
//   node signin.mjs <node_modules> <mock base URL> > out.jsonl
import { createRequire } from 'node:module';
import crypto from 'node:crypto';

const [nodeModules, base] = process.argv.slice(2);
const require = createRequire(nodeModules + '/');
const { OAuth2Client, JWT } = require('google-auth-library');

const hosts = ['accounts.google.com', 'oauth2.googleapis.com', 'openidconnect.googleapis.com', 'www.googleapis.com'];
const exchanges = [];
async function fetchImplementation(input, init = {}) {
  const u = new URL(typeof input === 'string' || input instanceof URL ? input : input.url);
  if (!hosts.includes(u.hostname)) throw new Error('unexpected host ' + u.hostname);
  const target = base.replace(/\/$/, '') + u.pathname + u.search;
  const res = await fetch(target, { ...init, redirect: 'manual' });
  const body = init.body === undefined ? null : String(init.body);
  // Tokens are left out of the recording, in the body and in the URL.
  const mask = t => t.replace(/(assertion|code|refresh_token|code_verifier|token|access_token|id_token)=[^&]+/g, '$1=…');
  exchanges.push({ method: (init.method || 'GET').toUpperCase(), url: mask(u.href), contentType: new Headers(init.headers).get('content-type'), body: body && mask(body), status: res.status });
  return res;
}
const transporterOptions = { fetchImplementation };

const clientId = '1234987819200-mock.apps.googleusercontent.com';
const redirectUri = 'http://localhost:8080/callback';
const steps = [];
async function step(name, fn) {
  try {
    const detail = await fn();
    steps.push({ step: name, ok: true, detail: detail ?? null });
  } catch (e) {
    steps.push({ step: name, ok: false, error: String(e && (e.message || e)) });
  }
}
const assert = (c, m) => { if (!c) throw new Error(m); };

const client = new OAuth2Client({ clientId, clientSecret: 'secret', redirectUri, transporterOptions });
let code, verifier, tokens, idPayload;

await step('openid-configuration', async () => {
  const res = await client.transporter.request({ url: 'https://accounts.google.com/.well-known/openid-configuration' });
  assert(res.data.issuer === 'https://accounts.google.com', 'issuer');
  return Object.keys(res.data);
});

await step('authorization: generateAuthUrl and the redirect', async () => {
  const pkce = await client.generateCodeVerifierAsync();
  verifier = pkce.codeVerifier;
  const url = client.generateAuthUrl({ access_type: 'offline', scope: ['openid', 'email', 'profile'], state: 'st-1', nonce: 'n-0394852', code_challenge_method: 'S256', code_challenge: pkce.codeChallenge, prompt: 'consent' });
  assert(url.startsWith('https://accounts.google.com/o/oauth2/v2/auth?'), url);
  const res = await fetchImplementation(url);
  assert(res.status === 302, 'status ' + res.status);
  const loc = new URL(res.headers.get('location'));
  assert(loc.origin + loc.pathname === redirectUri, 'redirect ' + loc);
  code = loc.searchParams.get('code');
  assert(code && loc.searchParams.get('state') === 'st-1' && loc.searchParams.get('iss') === 'https://accounts.google.com', 'params ' + loc.search);
  return { params: [...loc.searchParams.keys()], scope: loc.searchParams.get('scope') };
});

await step('getToken: code exchange with PKCE', async () => {
  const r = await client.getToken({ code, codeVerifier: verifier });
  tokens = r.tokens;
  assert(tokens.access_token && tokens.refresh_token && tokens.id_token && tokens.expiry_date > Date.now() && tokens.token_type === 'Bearer', JSON.stringify(Object.keys(tokens)));
  return Object.keys(tokens).sort();
});

await step('getToken: the code again is invalid_grant', async () => {
  try { await client.getToken({ code, codeVerifier: verifier }); } catch (e) { assert(/invalid_grant/.test(e.message), e.message); return e.message; }
  throw new Error('accepted twice');
});

await step('verifyIdToken (Google certificates)', async () => {
  const ticket = await client.verifyIdToken({ idToken: tokens.id_token, audience: clientId });
  idPayload = ticket.getPayload();
  assert(idPayload.iss === 'https://accounts.google.com' && idPayload.nonce === 'n-0394852' && idPayload.email && idPayload.email_verified === true && idPayload.at_hash, JSON.stringify(idPayload));
  return Object.keys(idPayload);
});

await step('verifyIdToken: another audience is rejected', async () => {
  try { await client.verifyIdToken({ idToken: tokens.id_token, audience: 'other.apps.googleusercontent.com' }); } catch (e) { return e.message.split(':')[0]; }
  throw new Error('accepted');
});

await step('ID token against the JWK set', async () => {
  const res = await client.transporter.request({ url: 'https://www.googleapis.com/oauth2/v3/certs' });
  const [h, p, s] = tokens.id_token.split('.');
  const kid = JSON.parse(Buffer.from(h, 'base64url')).kid;
  const jwk = res.data.keys.find(k => k.kid === kid);
  assert(jwk, 'no key ' + kid);
  const ok = crypto.verify('RSA-SHA256', Buffer.from(h + '.' + p), crypto.createPublicKey({ key: jwk, format: 'jwk' }), Buffer.from(s, 'base64url'));
  assert(ok, 'signature');
  return { keys: res.data.keys.length, members: Object.keys(jwk), cacheControl: res.headers.get('cache-control') };
});

await step('getTokenInfo', async () => {
  const info = await client.getTokenInfo(tokens.access_token);
  assert(info.aud === clientId && info.email === idPayload.email && info.scopes.includes('openid') && info.expiry_date > Date.now(), JSON.stringify(info));
  return Object.keys(info).sort();
});

await step('userinfo (OpenID Connect)', async () => {
  client.setCredentials(tokens);
  const res = await client.request({ url: 'https://openidconnect.googleapis.com/v1/userinfo' });
  assert(res.data.sub === idPayload.sub && res.data.email === idPayload.email, JSON.stringify(res.data));
  return Object.keys(res.data);
});

await step('userinfo (oauth2 v2)', async () => {
  const res = await client.request({ url: 'https://www.googleapis.com/oauth2/v2/userinfo' });
  assert(res.data.id === idPayload.sub && res.data.verified_email === true, JSON.stringify(res.data));
  return Object.keys(res.data);
});

await step('refresh: getAccessToken with an expired access token', async () => {
  client.setCredentials({ refresh_token: tokens.refresh_token, access_token: 'expired', expiry_date: Date.now() - 1000 });
  const r = await client.getAccessToken();
  assert(r.token && r.token !== tokens.access_token, 'no new token');
  assert(client.credentials.id_token, 'no id_token on refresh');
  return Object.keys(client.credentials).sort();
});

await step('revokeToken, then tokeninfo fails', async () => {
  await client.revokeToken(tokens.access_token);
  try { await client.getTokenInfo(tokens.access_token); } catch (e) { return e.message; }
  throw new Error('still valid');
});

await step('refresh with an unknown token is invalid_grant', async () => {
  const c = new OAuth2Client({ clientId, clientSecret: 'secret', transporterOptions });
  c.setCredentials({ refresh_token: '1//nope' });
  try { await c.getAccessToken(); } catch (e) { assert(/invalid_grant/.test(e.message), e.message); return e.message; }
  throw new Error('accepted');
});

const { privateKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
const key = privateKey.export({ type: 'pkcs8', format: 'pem' });
const sa = 'mock-sa@mock-project.iam.gserviceaccount.com';

await step('service account: access token (JWT bearer)', async () => {
  const jwt = new JWT({ email: sa, key, scopes: ['https://www.googleapis.com/auth/cloud-platform'], transporterOptions });
  const t = await jwt.authorize();
  assert(t.access_token && t.token_type === 'Bearer' && t.expiry_date > Date.now(), JSON.stringify(t));
  const info = await client.getTokenInfo(t.access_token);
  assert(info.email === sa, JSON.stringify(info));
  return Object.keys(t).sort();
});

await step('service account: ID token (target_audience)', async () => {
  const jwt = new JWT({ email: sa, key, transporterOptions });
  const idToken = await jwt.fetchIdToken('https://my-service.example.com');
  const ticket = await client.verifyIdToken({ idToken, audience: 'https://my-service.example.com' });
  assert(ticket.getPayload().email === sa, JSON.stringify(ticket.getPayload()));
  return Object.keys(ticket.getPayload());
});

await step('service account: no scope is invalid_scope', async () => {
  const jwt = new JWT({ email: sa, key, transporterOptions });
  try { await jwt.authorize(); } catch (e) { assert(/invalid_scope/.test(e.message), e.message); return e.message; }
  throw new Error('accepted');
});

for (const s of steps) process.stdout.write(JSON.stringify(s) + '\n');
for (const x of exchanges) process.stdout.write(JSON.stringify({ exchange: x }) + '\n');
process.exitCode = steps.every(s => s.ok) ? 0 : 1;
