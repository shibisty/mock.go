// Records @octokit/fixtures-server's answers: every scenario of @octokit/fixtures played
// in order, and the server's error cases.
//
//   node record.mjs <node_modules dir> > exchanges.jsonl
//
// The server runs as its CLI runs it (express, cors, /ping, the middleware). The fixture
// ids it makes up at random are recorded with each exchange ("id"), and the headers the
// client actually sent ("sent").
import { createRequire } from 'node:module'
import http from 'node:http'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const modules = path.resolve(process.argv[2])
const require = createRequire(path.join(modules, 'x.js'))
const imp = name => import(pathToFileURL(require.resolve(name)).href)
const express = (await imp('express')).default
const cors = (await imp('cors')).default
const fixtureServerMiddleware = (await import(pathToFileURL(path.join(modules, '@octokit/fixtures-server/index.js')).href)).default
const globToFixtures = (await import(pathToFileURL(path.join(modules, '@octokit/fixtures-server/lib/glob-to-fixtures.js')).href)).default

const scenariosDir = path.join(modules, '@octokit/fixtures/scenarios')
const fixtures = globToFixtures(path.join(scenariosDir, '**/normalized-fixture.json'))
const port = 3000
const app = express()
app.use(cors())
app.get('/ping', (request, response) => { response.json({ ok: true }) })
app.use(fixtureServerMiddleware({ port, fixturesUrl: `http://localhost:${port}`, logLevel: 'silent', ttl: 60000, fixtures }))
const server = app.listen(port)
await new Promise(r => server.once('listening', r))

const base = `http://localhost:${port}`
const skip = new Set(['date', 'connection', 'keep-alive', 'transfer-encoding'])
let ids = []

// node:http sends only the given headers (and host, connection, content-length).
function send(method, url, headers, body) {
  return new Promise((resolve, reject) => {
    const req = http.request(base + url, { method, headers: body === undefined ? headers : { ...headers, 'content-length': Buffer.byteLength(body) }, agent: false }, res => {
      const chunks = []
      res.on('data', c => chunks.push(c))
      res.on('end', () => resolve({ status: res.statusCode, rawHeaders: res.rawHeaders, buf: Buffer.concat(chunks), sent: req.getRawHeaderNames().map(n => [n.toLowerCase(), String(req.getHeader(n))]) }))
    })
    req.on('error', reject)
    req.end(body)
  })
}

async function exchange(name, method, url, headers = {}, body) {
  const res = await send(method, url.replace('{id}', ids[ids.length - 1] ?? ''), headers, body)
  const buf = res.buf
  const out = {}
  for (let i = 0; i < res.rawHeaders.length; i += 2) {
    const k = res.rawHeaders[i].toLowerCase()
    if (!skip.has(k)) out[k] = res.rawHeaders[i + 1]
  }
  const text = buf.toString('utf8')
  const binary = !Buffer.from(text, 'utf8').equals(buf)
  process.stdout.write(JSON.stringify({
    name,
    id: ids[ids.length - 1] ?? null,
    request: { method, url, headers: Object.fromEntries(res.sent), body: body === undefined ? null : body },
    response: { status: res.status, headers: out, body: binary ? null : text, bodyHex: binary ? buf.toString('hex') : null },
  }) + '\n')
  return text
}

async function load(name, scenario) {
  const res = await send('POST', '/fixtures', { 'content-type': 'application/json' }, JSON.stringify({ scenario }))
  const id = JSON.parse(res.buf.toString()).id
  ids.push(id)
  // Recorded after the fact, with its own id.
  const out = {}
  for (let i = 0; i < res.rawHeaders.length; i += 2) {
    const k = res.rawHeaders[i].toLowerCase()
    if (!skip.has(k)) out[k] = res.rawHeaders[i + 1]
  }
  process.stdout.write(JSON.stringify({
    name, id,
    request: { method: 'POST', url: '/fixtures', headers: Object.fromEntries(res.sent), body: JSON.stringify({ scenario }) },
    response: { status: res.status, headers: out, body: res.buf.toString(), bodyHex: null },
  }) + '\n')
}

function request(fx) {
  const host = new URL(fx.scope).hostname
  const headers = {}
  for (const [k, v] of Object.entries(fx.reqheaders)) if (k !== 'host' && k !== 'content-length') headers[k] = v
  let body
  if (fx.body !== '' && fx.body !== undefined) body = typeof fx.body === 'string' ? fx.body : JSON.stringify(fx.body)
  return { url: `/${host}/{id}${fx.path}`, method: fx.method.toUpperCase(), headers, body }
}

await exchange('ping', 'GET', '/ping')
for (const scenario of Object.keys(fixtures).sort()) {
  await load(`${scenario}: load`, scenario)
  for (const [i, fx] of fixtures[scenario].entries()) {
    const r = request(fx)
    await exchange(`${scenario}: ${i}`, r.method, r.url, r.headers, r.body)
  }
}

// Errors.
const repo = fixtures['get-repository'][0]
const r0 = request(repo)
await exchange('unknown scenario', 'POST', '/fixtures', { 'content-type': 'application/json' }, JSON.stringify({ scenario: 'nope' }))
await exchange('invalid json', 'POST', '/fixtures', { 'content-type': 'application/json' }, '{')
await exchange('unknown route', 'GET', '/nope')
await exchange('preflight', 'OPTIONS', '/fixtures', { origin: 'http://example.com', 'access-control-request-method': 'POST', 'access-control-request-headers': 'content-type' })
await load('error-cases: load', 'get-repository')
await exchange('error-cases: no accept', 'GET', r0.url, { authorization: r0.headers.authorization })
await exchange('error-cases: unknown fixture', 'GET', '/api.github.com/nope123/repos/octokit-fixture-org/hello-world', r0.headers)
await exchange('error-cases: wrong path', 'GET', '/api.github.com/{id}/repos/octokit-fixture-org/nope', r0.headers)
await exchange('error-cases: wrong method', 'DELETE', r0.url, r0.headers)
await exchange('error-cases: wrong header', 'GET', r0.url, { ...r0.headers, authorization: 'token 0000000000000000000000000000000000000002' })
await exchange('error-cases: query', 'GET', r0.url + '?foo=bar', r0.headers)
await exchange('error-cases: then right', 'GET', r0.url, r0.headers)
await exchange('error-cases: consumed', 'GET', r0.url, r0.headers)
await load('error-cases: load create-file', 'create-file')
const cf = request(fixtures['create-file'][0])
await exchange('error-cases: wrong body', cf.method, cf.url, cf.headers, JSON.stringify({ message: 'x' }))
await exchange('error-cases: right body', cf.method, cf.url, cf.headers, cf.body)
server.close()
setTimeout(() => process.exit(0), 100)
