// Calls every method of a bundled Google API through Google's own client
// (googleapis-common's Discovery: the client googleapis generates, built from the same
// Discovery document) against `mock google <api>`, and prints one line per method: the
// request the client sent and the answer.
//
//   node clients-api.mjs <node_modules> <discovery.json> <mock base URL> > out.jsonl
//
// Required parameters get a value that fits their type, enum and pattern; methods with a
// request body send {}; every call carries an OAuth 2 access token. Media is neither
// uploaded nor downloaded.
import { createRequire } from 'node:module';
import fs from 'node:fs';
import http from 'node:http';

const [nodeModules, docPath, base] = process.argv.slice(2);
const require = createRequire(nodeModules + '/');
const { Discovery } = require('googleapis-common');

const doc = JSON.parse(fs.readFileSync(docPath, 'utf8'));
const id = doc.id;
doc.rootUrl = base.replace(/\/?$/, '/');

// Record what the client really sends: a proxy between it and the mock.
const target = new URL(base);
let last = null;
const proxy = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', c => chunks.push(c));
  req.on('end', () => {
    const body = Buffer.concat(chunks).toString();
    const headers = {};
    for (const [k, v] of Object.entries(req.headers)) {
      if (['host', 'content-length', 'connection', 'user-agent', 'x-goog-api-client', 'accept-encoding', 'x-goog-api-version'].includes(k)) continue;
      headers[k] = v;
    }
    last = { method: req.method, url: req.url, headers, body: body || null };
    const up = http.request({ host: target.hostname, port: target.port, method: req.method, path: req.url, headers: req.headers }, r => {
      res.writeHead(r.statusCode, r.headers);
      r.pipe(res);
    });
    up.on('error', e => { res.writeHead(502); res.end(String(e)); });
    up.end(body);
  });
});
await new Promise(r => proxy.listen(0, '127.0.0.1', r));
doc.rootUrl = `http://127.0.0.1:${proxy.address().port}/`;

const api = new Discovery({}).makeEndpoint(doc)({ retry: false, headers: { Authorization: 'Bearer test-token' } });

function value(name, p) {
  if (p.enum) return p.enum.find(e => !/UNSPECIFIED/.test(e)) ?? p.enum[0];
  if (p.type === 'integer' || p.type === 'number') return p.minimum ?? '1';
  if (p.type === 'boolean') return true;
  if (p.pattern) {
    const m = /^\^(.*)\$$/.exec(p.pattern);
    if (m) return m[1].replace(/\[\^\/\]\+/g, 'x1').replace(/\.\*/g, 'x1').replace(/\\/g, '');
  }
  if (p.format === 'date-time' || p.format === 'google-datetime') return '2026-01-02T03:04:05Z';
  if (p.format === 'date') return '2026-01-02';
  return name.endsWith('Id') || name === 'id' ? 'x1' : 'x1';
}

const methods = [];
(function walk(r, path) {
  for (const [n, m] of Object.entries(r.methods || {})) methods.push([path.concat(n), m]);
  for (const [n, s] of Object.entries(r.resources || {})) walk(s, path.concat(n));
})(doc, []);

for (const [path, m] of methods) {
  let fn = api;
  for (const p of path) fn = fn[p];
  const params = {};
  for (const [name, p] of Object.entries(m.parameters || {})) {
    if (p.required) params[name] = value(name, p);
  }
  if (m.request) params.requestBody = {};
  last = null;
  let status, error = null, ok = false;
  try {
    const res = await fn(params);
    status = res.status;
    ok = true;
  } catch (e) {
    status = e.status ?? e.response?.status ?? null;
    error = e.message;
  }
  process.stdout.write(JSON.stringify({ api: id, method: m.id, request: last, status, ok, error }) + '\n');
}
proxy.close();
