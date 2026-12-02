#!/usr/bin/env node
// Records Node.js results of the JavaScript string functions that internal/js reproduces:
// decodeURIComponent, decodeURI, encodeURI, encodeURIComponent and toLowerCase.
//
//   node scripts/fixtures/js/export.mjs > internal/js/testdata/node.json
//
// Strings are written as arrays of UTF-16 code units so that lone surrogates survive JSON.

const units = (s) => Array.from({ length: s.length }, (_, i) => s.charCodeAt(i))
const run = (fn, s) => {
  try {
    return units(fn(s))
  } catch (e) {
    return e.name
  }
}

// A small deterministic generator (mulberry32) so the inputs are the same on every run.
let seed = 42
const rand = () => {
  seed |= 0
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const pick = (a) => a[Math.floor(rand() * a.length)]

const pieces = [
  'a', 'Z', '0', '%', '%2', '%25', '%2F', '%2f', '%3A', '%23', '%41', '%C3%A9', '%c3%a9', '%C3', '%A9',
  '%E2%82%AC', '%F0%9F%98%80', '%F0%9F%98', '%ED%A0%80', '%C0%80', '%EF%BF%BD', '%F4%90%80%80', '%FF',
  '%80', '%E2%82', '%G1', ' ', '/', '?', '#', '&', '=', '+', ';', ',', '@', '$', ':', '[', ']', "'", '(',
  ')', '*', '!', '~', '-', '_', '.', 'é', 'É', '€', '😀', 'İ', 'Σ', 'ΑΣ', 'ΑΣ.', 'ΑΣΑ', 'Ω', 'ß', 'ẞ',
  '́', '\ud800', '\udc00', '\t', '\n', '\u0000', '\u007f', 'Ǆ', 'ǅ', 'Ⅻ', 'Ⓐ', '𐐀', '🄰', 'ﬀ',
]
const inputs = new Set(['', 'abc', 'ABC', '%', '%%', '%41%42', 'ΣΑΣ', 'aΣ', 'aΣb', "a'Σ", 'İstanbul'])
for (const p of pieces) inputs.add(p)
for (let i = 0; i < 3000; i++) {
  let s = ''
  const n = 1 + Math.floor(rand() * 6)
  for (let j = 0; j < n; j++) s += pick(pieces)
  inputs.add(s)
}

const cases = [...inputs].map((s) => ({
  input: units(s),
  decodeURIComponent: run(decodeURIComponent, s),
  decodeURI: run(decodeURI, s),
  encodeURI: run(encodeURI, s),
  encodeURIComponent: run(encodeURIComponent, s),
  toLowerCase: run((x) => x.toLowerCase(), s),
}))
process.stdout.write(JSON.stringify({ node: process.version, unicode: process.versions.unicode, cases }) + '\n')
