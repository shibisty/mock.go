// Records oauth2-mock-server's HTTP answers: testdata/oauth2/exchanges.jsonl.
//
//   node record.mjs <oauth2-mock-server-checkout> > exchanges.jsonl
//
// Every scenario sets up an issuer and its service (endpoints, trailing slash, issuer URL,
// keys from testdata/oauth2/keys) and sends requests in order; the answer to each is
// recorded: status, headers (but Date, Connection and Keep-Alive) and body. The clock is
// fixed and randomUUID counts, so tokens signed with RS256 or EdDSA keys are the same in
// every run. "{code}" in a request is the code of the last authorization redirect.
import { createRequire, syncBuiltinESMExports } from 'node:module'
import crypto from 'node:crypto'
import http from 'node:http'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(process.argv[2])
const here = path.dirname(fileURLToPath(import.meta.url))
const keysDir = path.join(here, '../../../testdata/oauth2/keys')

const NOW = 1700000000123
Date.now = () => NOW
let uuidCounter = 0
crypto.randomUUID = () => `00000000-0000-4000-8000-${String(++uuidCounter).padStart(12, '0')}`
syncBuiltinESMExports()

const { OAuth2Issuer, OAuth2Service } = await import(path.join(root, 'dist/index.mjs'))

const key = (name) => JSON.parse(fs.readFileSync(path.join(keysDir, `test-${name}-key.json`), 'utf8'))
const b64 = (s) => Buffer.from(s).toString('base64url')
const basic = (s) => 'Basic ' + Buffer.from(s).toString('base64')
const form = { 'content-type': 'application/x-www-form-urlencoded' }
const json = { 'content-type': 'application/json' }
const assertionOf = (payload) => `${b64('{"alg":"none"}')}.${b64(payload)}.sig`
const S256 = (v) => crypto.createHash('sha256').update(v).digest('base64url')
const verifier = 'dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk'

const get = (p, headers = {}) => ({ method: 'GET', path: p, headers })
const post = (p, body, headers = form) => ({ method: 'POST', path: p, headers, body })

const standard = [
  get('/.well-known/openid-configuration'),
  get('/.well-known/openid-configuration/'),
  get('/.well-known/openid-configuration?x=1'),
  get('/jwks'),
  post('/token', 'grant_type=client_credentials&scope=urn%3Aread'),
  post('/token', 'grant_type=client_credentials&aud=api&scope=a+b'),
  post('/token', 'grant_type=client_credentials&aud=one&aud=two'),
  post('/token', 'grant_type=client_credentials'),
  post('/token', JSON.stringify({ grant_type: 'client_credentials', aud: ['x', 'y'], scope: 's' }), json),
  post('/token', JSON.stringify({ grant_type: 'client_credentials', extra: { a: 1 } }), { 'content-type': 'application/json; charset=utf-8' }),
  post('/token', 'grant_type=password&username=alice&password=x&scope=openid'),
  post('/token', 'grant_type=password&username=a&username=b'),
  post('/token', 'grant_type=password'),
  post('/token', 'grant_type=authorization_code&code=abc&redirect_uri=http%3A%2F%2Fexample.com', { ...form, authorization: basic('client:secret') }),
  post('/token', 'grant_type=authorization_code&code=abc&client_id=my-client'),
  post('/token', 'grant_type=authorization_code&scope=x&client_id=a&client_id=b'),
  post('/token', 'grant_type=refresh_token&refresh_token=r', { ...form, authorization: 'basic   ' + Buffer.from('cli:p:q').toString('base64') + '  ' }),
  post('/token', 'grant_type=refresh_token&scope=custom', { ...form, authorization: 'Basic nocolon' }),
  post('/token', 'grant_type=refresh_token', { ...form, authorization: 'Bearer x' }),
  post('/token', 'grant_type=refresh_token', { ...form, authorization: basic('a\nb:c') }),
  post('/token', 'grant_type=refresh_token', { ...form, authorization: basic('ab:c\nd') }),
  post('/token', 'grant_type=refresh_token', { ...form, authorization: 'Basic ' + Buffer.from('ü:x').toString('base64url') }),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=${assertionOf('{"sub":"svc","x":1}')}&scope=s`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=${b64('{}')}.${b64('{"sub":"two-part"}')}`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=nodots`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=a.${b64('{bad')}`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=a.${b64('[1]')}`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=a.${b64('{"sub":1}')}`),
  post('/token', `grant_type=${encodeURIComponent('urn:ietf:params:oauth:grant-type:jwt-bearer')}&assertion=a&assertion=b`),
  post('/token', 'grant_type=unknown'),
  post('/token', 'scope=x'),
  post('/token', 'grant_type=client_credentials&scope=a&scope=b'),
  post('/token', 'grant_type=authorization_code&code=a&code=b'),
  post('/token', 'grant_type=client_credentials&aud=a&aud='),
  post('/token', 'grant_type=a&grant_type=b'),
  post('/token', JSON.stringify({ grant_type: 'client_credentials', aud: [1] }), json),
  post('/token', JSON.stringify({ grant_type: 5 }), json),
  post('/token', JSON.stringify({ grant_type: 'client_credentials', scope: null }), json),
  post('/token', JSON.stringify(['grant_type']), json),
  post('/token', '"text"', json),
  post('/token', '{bad', json),
  post('/token', 'grant_type=client_credentials', { 'content-type': 'text/plain' }),
  post('/token', 'grant_type=client_credentials', {}),
  post('/token/', 'grant_type=client_credentials'),
  post('/token?x=1', 'grant_type=client_credentials'),
  get('/token'),
  get('/authorize?response_type=code&redirect_uri=http%3A%2F%2Fexample.com%2Fcallback&state=xyz&nonce=n-0S6'),
  post('/token', 'grant_type=authorization_code&code={code}&client_id=c'),
  post('/token', 'grant_type=authorization_code&code={code}&client_id=c'),
  get('/authorize?response_type=code&redirect_uri=http%3A%2F%2Fexample.com%2Fcb%3Fa%3D1%26code%3Dold%23frag&nonce='),
  post('/token', 'grant_type=authorization_code&code={code}'),
  get('/authorize?response_type=code&redirect_uri=https%3A%2F%2Fexample.com&state=a%20b%26c%3D%C3%BC%2B'),
  get('/authorize?response_type=token&redirect_uri=http%3A%2F%2Fexample.com&state=s'),
  get('/authorize?redirect_uri=http%3A%2F%2Fexample.com'),
  get('/authorize?response_type=code'),
  get('/authorize?response_type=code&redirect_uri=not-a-url'),
  get('/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&state=1&state=2'),
  get('/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&redirect_uri=http%3A%2F%2Fb'),
  get('/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&nonce=1&nonce=2'),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=${S256(verifier)}&code_challenge_method=S256`),
  post('/token', `grant_type=authorization_code&code={code}&code_verifier=${verifier}`),
  post('/token', `grant_type=authorization_code&code={code}&code_verifier=${verifier}`),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=${verifier}`),
  post('/token', `grant_type=authorization_code&code={code}&code_verifier=${verifier}`),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=${verifier}&code_challenge_method=plain`),
  post('/token', `grant_type=authorization_code&code={code}&code_verifier=${verifier.slice(1)}x`),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=${verifier}`),
  post('/token', 'grant_type=authorization_code&code={code}&code_verifier=short'),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=${verifier}&code_challenge_method=S512`),
  get(`/authorize?response_type=code&redirect_uri=http%3A%2F%2Fa&code_challenge=&code_challenge_method=S512`),
  post('/token', `grant_type=authorization_code&code=never-issued&code_verifier=${verifier}`),
  post('/token', `grant_type=client_credentials&code_verifier=${verifier}`),
  get('/userinfo'),
  get('/userinfo/'),
  post('/userinfo', ''),
  post('/revoke', 'token=x'),
  post('/introspect', 'token=x'),
  get('/endsession'),
  get('/endsession?post_logout_redirect_uri='),
  get('/endsession?post_logout_redirect_uri=http%3A%2F%2Fexample.com%2Fbye&state=s1'),
  get('/endsession?post_logout_redirect_uri=http%3A%2F%2Fexample.com%2F%3Fstate%3Dold&state='),
  get('/endsession?post_logout_redirect_uri=a&post_logout_redirect_uri=b'),
  get('/endsession?post_logout_redirect_uri=bad'),
  get('/endsession?post_logout_redirect_uri=http%3A%2F%2Fx&state=a&state=b'),
  { method: 'OPTIONS', path: '/token', headers: {} },
  { method: 'OPTIONS', path: '/nowhere', headers: {} },
  get('/nowhere'),
  { method: 'DELETE', path: '/token', headers: {} },
  { method: 'PUT', path: '/jwks', headers: {} },
  get('//jwks'),
  get('/./jwks'),
  get('/a/../jwks'),
  get('/%6Awks'),
  get('/JWKS'),
]

const scenarios = [
  { name: 'rs256', keys: ['rs256'], issuer: 'http://issuer.test', requests: standard },
  { name: 'eddsa', keys: ['eddsa'], issuer: 'https://login.example.com/realms/x/', requests: standard.slice(0, 30) },
  { name: 'rotation', keys: ['rs256', 'eddsa', 'ed25519'], issuer: 'http://issuer.test', requests: standard.slice(4, 16) },
  { name: 'es256', keys: ['es256'], issuer: 'http://issuer.test', requests: standard.slice(3, 12) },
  { name: 'trailing slash', keys: ['rs256'], issuer: 'http://issuer.test', trailingSlash: true, requests: standard.slice(0, 6) },
  { name: 'no trailing slash', keys: ['rs256'], issuer: 'http://issuer.test///', trailingSlash: false, requests: standard.slice(0, 6) },
  { name: 'no issuer', keys: ['rs256'], requests: standard.slice(0, 16) },
  { name: 'no keys', keys: [], issuer: 'http://issuer.test', requests: standard.slice(0, 16) },
  {
    name: 'custom endpoints',
    keys: ['rs256'],
    issuer: 'http://issuer.test/',
    endpoints: { token: '/oauth/token/', jwks: '/keys', authorize: '/auth', endSession: '/logout', introspect: '/introspect' },
    requests: [
      get('/.well-known/openid-configuration'),
      get('/keys'),
      get('/jwks'),
      post('/oauth/token', 'grant_type=client_credentials'),
      post('/token', 'grant_type=client_credentials'),
      get('/auth?response_type=code&redirect_uri=http%3A%2F%2Fa'),
      get('/logout'),
    ],
  },
]

function send(port, req) {
  return new Promise((resolve, reject) => {
    const r = http.request({ host: '127.0.0.1', port, method: req.method, path: req.path, headers: req.headers }, (res) => {
      const chunks = []
      res.on('data', (c) => chunks.push(c))
      res.on('end', () => {
        const headers = {}
        for (const [k, v] of Object.entries(res.headers)) {
          if (['date', 'connection', 'keep-alive'].includes(k)) continue
          headers[k] = v
        }
        resolve({ status: res.statusCode, headers, body: Buffer.concat(chunks).toString('utf8') })
      })
    })
    r.on('error', reject)
    if (req.body !== undefined) r.write(req.body)
    r.end()
  })
}

const originalError = console.error
console.error = () => {}
for (const sc of scenarios) {
  uuidCounter = 0
  const issuer = new OAuth2Issuer(sc.trailingSlash)
  for (const k of sc.keys) await issuer.keys.add(key(k))
  if (sc.issuer) issuer.url = sc.issuer
  const service = new OAuth2Service(issuer, sc.endpoints)
  const server = http.createServer(service.requestHandler)
  await new Promise((r) => server.listen(0, '127.0.0.1', r))
  const port = server.address().port
  let code = ''
  const exchanges = []
  for (const req of sc.requests) {
    const r = { ...req, path: req.path.replaceAll('{code}', code), body: req.body?.replaceAll('{code}', code) }
    const res = await send(port, r)
    if (res.headers.location) {
      try {
        code = new URL(res.headers.location).searchParams.get('code') ?? code
      } catch {}
    }
    exchanges.push({ request: r, response: res })
  }
  await new Promise((r) => server.close(r))
  process.stdout.write(JSON.stringify({ name: sc.name, keys: sc.keys, issuer: sc.issuer, trailingSlash: sc.trailingSlash, endpoints: sc.endpoints, now: NOW, exchanges }) + '\n')
}
console.error = originalError
