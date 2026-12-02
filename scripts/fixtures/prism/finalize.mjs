#!/usr/bin/env node
// Makes Prism recordings stable: node finalize.mjs <raw.jsonl> <out.jsonl>
//
// - proxy-mode cases are dropped: they forward to http://httpbin.org, so their answers
//   depend on a third-party service (and on network access while recording);
// - the request's Host header and the curl target use a fixed authority, 127.0.0.1:4010,
//   as in the harness, instead of the recorder's random port;
// - headers that describe the transport or the moment, not Prism's behaviour, are dropped:
//   Date, Connection, Keep-Alive, Transfer-Encoding.
// - curl's random multipart boundary is replaced with a fixed one;
// - cases whose answer is generated at random are marked "dynamic": Prism started with
//   -d/--dynamic, or the request asks for it (Prefer: dynamic=true, ?__dynamic=true).
//   Their bodies differ on every run; the Go replay checks them against the schema.

import { readFileSync, writeFileSync } from 'node:fs'

const [input, output] = process.argv.slice(2)
const volatile = new Set(['date', 'connection', 'keep-alive', 'transfer-encoding'])

function fixBoundary(ex) {
  const type = ex.request.headers.find(([k]) => k.toLowerCase() === 'content-type')?.[1] ?? ''
  const m = /boundary=([^;\s]+)/.exec(type)
  if (!m) return ex
  const fixed = '-'.repeat(24) + 'mockgo' + '0'.repeat(16)
  return JSON.parse(JSON.stringify(ex).split(m[1]).join(fixed))
}

function isDynamic(r) {
  if (r.server.includes('-d') || r.server.includes('--dynamic')) return true
  return r.exchanges.some(
    ({ request }) =>
      /[?&]__dynamic=true(&|$)/.test(request.target) ||
      request.headers.some(([k, v]) => k.toLowerCase() === 'prefer' && /dynamic=true/.test(v)),
  )
}

const out = []
let dropped = 0
for (const line of readFileSync(input, 'utf8').split('\n')) {
  if (!line) continue
  const r = JSON.parse(line)
  if (r.server[0] === 'proxy') {
    dropped++
    continue
  }
  delete r.curl
  r.exchanges = r.exchanges.map(fixBoundary)
  r.dynamic = isDynamic(r)
  for (const ex of r.exchanges) {
    ex.request.headers = ex.request.headers.map(([k, v]) =>
      k.toLowerCase() === 'host' ? [k, v.replace(/^127\.0\.0\.1:\d+$/, '127.0.0.1:4010')] : [k, v],
    )
    if (ex.response) {
      ex.response.headers = ex.response.headers.filter(([k]) => !volatile.has(k.toLowerCase()))
    }
  }
  out.push(r)
}
out.sort((a, b) => (a.file < b.file ? -1 : a.file > b.file ? 1 : 0))
writeFileSync(output, out.map((r) => JSON.stringify(r)).join('\n') + '\n')
console.error(`${out.length} cases (${dropped} proxy-mode cases dropped)`)
