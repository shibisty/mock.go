#!/usr/bin/env node
// Turns raw MSW recordings into stable fixtures for testdata/msw/.
//
//   node finalize.mjs <raw-dir> <out-dir> <vitest-report.json>...
//
// - drops records of tests that failed while recording (network tests, tests that the
//   recorder's extra event listeners disturb), so fixtures only hold passing behaviour;
// - drops calls recorded outside a test (module initialisation);
// - replaces MSW's random request ids with per-test sequence numbers;
// - replaces the ephemeral ports of the tests' own HTTP servers (30000 and up on
//   127.0.0.1, localhost, [::1]) with 40001, 40002, ... per test, and the values of "date"
//   headers with a fixed date, since both change on every run;
// - likewise replaces random values with per-test sequence numbers: UUIDs, multipart
//   boundaries, and the checkout path in stack traces (with "/msw/");
// - orders records by test, then by the moment of the call ("order", taken synchronously
//   before any asynchronous body reading), so a re-export of
//   the same versions produces the same files although Vitest runs files in parallel.

import { readFileSync, writeFileSync, mkdirSync, existsSync } from 'node:fs'
import { join } from 'node:path'

const [rawDir, outDir, ...reports] = process.argv.slice(2)

const failed = new Set()
for (const report of reports) {
  const json = JSON.parse(readFileSync(report, 'utf8'))
  for (const file of json.testResults ?? []) {
    for (const t of file.assertionResults ?? []) {
      if (t.status !== 'passed') failed.add(t.fullName)
    }
    if (file.status !== 'passed' && (file.assertionResults ?? []).length === 0) {
      failed.add(`${file.name}`)
    }
  }
}

// Tests whose recordings differ between runs for reasons of their own.
const unstable = new Map([
  [
    'test/protocols/http/request/body/body-arraybuffer.node.test.ts > reads array buffer request body as array buffer',
    'sends the whole ArrayBuffer behind a pooled Node.js Buffer, which holds unrelated memory',
  ],
])

function testName(test) {
  // "<file> > <describe> > <test>" — the report's fullName is "<describe> <test>".
  const i = test.indexOf(' > ')
  return i < 0 ? test : test.slice(i + 3).split(' > ').join(' ')
}

function load(file) {
  const path = join(rawDir, file)
  if (!existsSync(path)) return []
  return readFileSync(path, 'utf8')
    .split('\n')
    .filter(Boolean)
    .map((line, seq) => ({ ...JSON.parse(line), seq }))
}

function finalize(records) {
  const kept = records.filter(
    (r) => r.test && !r.test.endsWith(' > ') && !failed.has(testName(r.test)) && !unstable.has(r.test),
  )
  const byTest = new Map()
  for (const r of kept) {
    if (!byTest.has(r.test)) byTest.set(r.test, [])
    byTest.get(r.test).push(r)
  }
  const out = []
  for (const test of [...byTest.keys()].sort()) {
    const ids = new Map()
    const ports = new Map()
    const uuids = new Map()
    const boundaries = new Map()
    const seq = (map, key, make) => {
      if (!map.has(key)) map.set(key, make(map.size + 1))
      return map.get(key)
    }
    const stable = (r) =>
      JSON.parse(
        JSON.stringify(r)
          .replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, (m) =>
            seq(uuids, m.toLowerCase(), (n) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`),
          )
          .replace(/(formdata-undici-)(\d{12})/g, (m, prefix, digits) =>
            seq(boundaries, digits, (n) => prefix + String(n).padStart(12, '0')),
          )
          .replace(/(axios-[\d.]+-boundary-)([\w-]{25})/g, (m, prefix, id) =>
            seq(boundaries, id, (n) => prefix + String(n).padStart(25, '0')),
          )
          .replace(/(?:[A-Za-z]:)?(?:\/|\\\\)[^"\s()]*?(?:\/|\\\\)msw(\/|\\\\)(src|test|lib|node_modules)\b/g, '/msw/$2')
          .replace(/(127\.0\.0\.1|localhost|\[::1\]):(\d{5})\b/g, (m, host, port) => {
            if (Number(port) < 30000) return m
            if (!ports.has(port)) ports.set(port, 40000 + ports.size + 1)
            return `${host}:${ports.get(port)}`
          })
          .replace(/\["date","[^"]*"\]/gi, '["date","Thu, 01 Jan 1970 00:00:00 GMT"]'),
      )
    for (const r of byTest.get(test).sort((a, b) => (a.order ?? a.seq) - (b.order ?? b.seq))) {
      delete r.seq
      delete r.order
      if (r.requestId != null) {
        if (!ids.has(r.requestId)) ids.set(r.requestId, ids.size + 1)
        r.requestId = ids.get(r.requestId)
      }
      out.push(stable(r))
    }
  }
  return { out, dropped: records.length - kept.length }
}

mkdirSync(outDir, { recursive: true })
for (const name of ['calls.jsonl', 'exchanges.jsonl', 'url-calls.jsonl']) {
  const records = load(name)
  if (records.length === 0) continue
  const { out, dropped } = finalize(records)
  writeFileSync(join(outDir, name), out.map((r) => JSON.stringify(r)).join('\n') + '\n')
  console.error(`${name}: ${out.length} records (${dropped} dropped)`)
}
console.error(`tests excluded as failed: ${failed.size}`)
