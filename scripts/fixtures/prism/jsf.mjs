#!/usr/bin/env node
// Records json-schema-faker 0.5.8 as Prism runs it, for openapi's dynamic responses
// (internal/jsf).
//
//   node scripts/fixtures/prism/jsf.mjs <prism-dir> <jsf-0.5.8-dir> > testdata/prism/jsf.jsonl
//
// Inputs: every schema of json-schema-faker's own test suite (tests/schema/**/*.json) and
// the Prism-style cases below. Each one is generated with two seeds in two modes:
//
//   - "prism": Prism's generate() (stripWriteOnlyProperties, its json-schema-faker options,
//     seedrandom(seed), sortSchemaAlphabetically);
//   - "jsf": JSONSchemaFaker.generate() with json-schema-faker's defaults plus the test's
//     "set" options, and random = seedrandom(seed).
//
// Math.random is replaced by the same seeded generator (json-schema-faker calls it for
// decimal multipleOf and "not" values) and faker is seeded with 42 before each case, so a
// recording is reproducible; Prism itself seeds neither.
//
// Each line: {"mode", "seed", "name", "schema", "set", "refs", "value"} or "error" instead of
// "value". Values are JSON with tagged specials: {"$undefined":1}, {"$number":"NaN"},
// {"$date":"…"}.

import { createRequire } from 'node:module'
import fs from 'node:fs'
import path from 'node:path'

const [prismDir, jsfDir] = process.argv.slice(2).map((p) => path.resolve(p))
const require = createRequire(path.join(prismDir, 'packages/http/package.json'))
const jsf = require('json-schema-faker').JSONSchemaFaker
const seedrandom = require('seedrandom')
const { faker } = require('@faker-js/faker')
const prism = require(path.join(prismDir, 'packages/http/dist/mocker/generator/JSONSchema.js'))

// Follow the generator Prism installs, so Math.random is the same stream.
const option = jsf.option
jsf.option = function (name, value) {
  if (name === 'random' && typeof value === 'function') Math.random = value
  return option.apply(this, arguments)
}
jsf.option.getDefaults = option.getDefaults

const encode = (v) => {
  if (v === undefined) return { $undefined: 1 }
  if (typeof v === 'number') {
    if (Number.isNaN(v) || !Number.isFinite(v) || Object.is(v, -0)) return { $number: String(Object.is(v, -0) ? '-0' : v) }
    return v
  }
  if (typeof v === 'bigint') return { $bigint: String(v) }
  if (typeof v === 'function') return { $function: 1 }
  if (v instanceof Date) return { $date: Number.isNaN(v.getTime()) ? 'Invalid Date' : v.toISOString() }
  if (Array.isArray(v)) return v.map(encode)
  if (v && typeof v === 'object') {
    const out = {}
    for (const k of Object.keys(v)) out[k] = encode(v[k])
    return out
  }
  return v
}

const pick = (obj, key) => {
  const parts = key.split('.')
  let out = obj
  while (parts.length > 1) out = out[parts.shift()]
  return out && out[parts.shift()]
}

const cases = []
const walk = (dir) => {
  for (const name of fs.readdirSync(dir).sort()) {
    const file = path.join(dir, name)
    if (fs.statSync(file).isDirectory()) {
      if (name !== 'external-ref-files') walk(file)
      continue
    }
    if (!name.endsWith('.json')) continue
    const suites = JSON.parse(fs.readFileSync(file, 'utf8'))
    for (const suite of Array.isArray(suites) ? suites : [suites]) {
      if (suite.xdescription) continue
      for (const test of suite.tests) {
        if (test.xdescription || test.skip || test.require || test.online) continue
        const schema = typeof test.schema === 'string' ? pick(suite, test.schema) : test.schema
        if (!schema) continue
        const refs = (test.refs || []).map((r) => (typeof r === 'string' ? pick(suite, r) : r))
        const rel = path.relative(path.join(jsfDir, 'tests/schema'), file)
        cases.push({ name: `${rel} > ${suite.description} > ${test.description}`, schema, set: test.set, refs })
      }
    }
  }
}
walk(path.join(jsfDir, 'tests/schema'))

// Prism-style schemas: what OpenAPI documents put in responses.
const own = {
  'formats': { type: 'object', required: ['email', 'uuid', 'dateTime', 'date', 'time', 'uri', 'hostname', 'ipv4', 'ipv6', 'byte', 'unknown'], properties: {
    email: { type: 'string', format: 'email' }, uuid: { type: 'string', format: 'uuid' },
    dateTime: { type: 'string', format: 'date-time' }, date: { type: 'string', format: 'date' },
    time: { type: 'string', format: 'time' }, uri: { type: 'string', format: 'uri' },
    hostname: { type: 'string', format: 'hostname' }, ipv4: { type: 'string', format: 'ipv4' },
    ipv6: { type: 'string', format: 'ipv6' }, byte: { type: 'string', format: 'byte' }, unknown: { type: 'string', format: 'unknown' } } },
  'more formats': { type: 'array', minItems: 2, maxItems: 2, items: { type: 'object', properties: {
    a: { type: 'string', format: 'uri-reference' }, b: { type: 'string', format: 'uri-template' }, c: { type: 'string', format: 'json-pointer' },
    d: { type: 'string', format: 'slug' }, e: { type: 'string', format: 'duration' }, f: { type: 'string', format: 'regex' },
    g: { type: 'string', format: 'idn-email' }, h: { type: 'string', format: 'iri' }, i: { type: 'string', format: 'datetime' } } } },
  'faker': { type: 'object', properties: {
    name: { type: 'string', 'x-faker': 'person.fullName' }, city: { type: 'string', 'x-faker': 'location.city' },
    count: { type: 'integer', 'x-faker': { 'number.int': { min: 1, max: 9 } } }, word: { type: 'string', faker: 'lorem.word' },
    words: { type: 'string', 'x-faker': { 'lorem.words': 3 } }, price: { type: 'number', 'x-faker': 'commerce.price' },
    unknown: { type: 'string', 'x-faker': 'nothing.here' }, color: { 'x-faker': 'color.rgb' } } },
  'pet': { type: 'object', required: ['id', 'name'], properties: {
    id: { type: 'integer', format: 'int64', minimum: 1 }, name: { type: 'string', minLength: 3, maxLength: 12 },
    tag: { type: 'string', pattern: '^[a-z]{2,5}-\\d{3}$' }, status: { type: 'string', enum: ['available', 'pending', 'sold'] },
    price: { type: 'number', minimum: 0, maximum: 1000, multipleOf: 0.01 }, weight: { type: 'number', exclusiveMinimum: true, minimum: 0, maximum: 50 },
    tags: { type: 'array', items: { type: 'string' }, uniqueItems: true, maxItems: 4 },
    owner: { type: 'object', properties: { id: { type: 'integer' }, email: { type: 'string', format: 'email' } } },
    secret: { type: 'string', writeOnly: true }, created: { type: 'string', format: 'date-time', readOnly: true } } },
  'nullable and type lists': { type: 'object', properties: { a: { type: ['string', 'null'] }, b: { type: ['integer', 'boolean'] }, c: { type: 'null' } } },
  'compositions': { type: 'object', properties: {
    one: { oneOf: [{ type: 'string', minLength: 2 }, { type: 'integer', minimum: 5, maximum: 9 }] },
    any: { anyOf: [{ type: 'object', required: ['x'], properties: { x: { type: 'string' } } }, { type: 'object', required: ['y'], properties: { y: { type: 'number' } } }] },
    all: { allOf: [{ type: 'object', properties: { a: { type: 'string' } }, required: ['a'] }, { properties: { b: { type: 'boolean' } }, required: ['b'] }] },
    not: { not: { type: 'string' } } } },
  'refs into the bundle': { type: 'object', properties: { pet: { $ref: '#/__bundled__/Pet' }, list: { type: 'array', items: { $ref: '#/__bundled__/Pet' } } } },
  'circular': { $ref: '#/__bundled__/Node' },
  'additional properties': { type: 'object', additionalProperties: { type: 'integer', minimum: 0, maximum: 3 }, minProperties: 2, maxProperties: 4 },
  'pattern properties': { type: 'object', patternProperties: { '^x-[a-z]+$': { type: 'string' } }, additionalProperties: false, minProperties: 1 },
  'untyped': { description: 'anything', properties: { a: { type: 'string' } } },
  'empty': {},
  'strings': { type: 'array', minItems: 6, maxItems: 6, items: { type: 'string', minLength: 30, maxLength: 40 } },
  'patterns': { type: 'object', required: ['a', 'b', 'c', 'd', 'e', 'f'], properties: {
    a: { type: 'string', pattern: '[A-Z]{3}\\d{2,}' }, b: { type: 'string', pattern: '(foo|bar)+baz?' }, c: { type: 'string', pattern: '^\\w+@\\S+\\.[a-z]{2,}$' },
    d: { type: 'string', pattern: '[^a-z0-9]{4}' }, e: { type: 'string', pattern: '(\\d)-\\1' }, f: { type: 'string', pattern: '\\u00e9[\\x41-\\x43]\\cJ.' } } },
  'numbers': { type: 'array', minItems: 5, maxItems: 5, items: { type: 'object', properties: {
    i: { type: 'integer', minimum: -5, maximum: 5 }, m: { type: 'integer', multipleOf: 7 }, n: { type: 'number' },
    x: { type: 'number', exclusiveMaximum: true, maximum: 1, minimum: 0 }, d: { type: 'number', multipleOf: 0.5 }, e: { type: 'number', multipleOf: 1e-3 } } } },
  'examples and defaults': { type: 'object', properties: { a: { type: 'string', example: 'ex' }, b: { type: 'integer', default: 7 }, c: { type: 'string', examples: ['p', 'q'] } } },
  'contains': { type: 'array', items: { type: 'integer' }, contains: { const: 42 }, minItems: 3 },
  'dependencies': { type: 'object', properties: { a: { type: 'string' }, b: { type: 'string' } }, dependencies: { a: ['b'] } },
}
// Options and keywords the suite above leaves out, generated in "jsf" mode with "set".
const extra = [
  ['not enum', { type: 'object', required: ['a', 'b', 'c'], properties: { a: { not: { enum: [1, 2] } }, b: { not: { type: 'string' } }, c: { not: { minimum: 3, maximum: 9 }, type: 'integer' } } }],
  ['not object', { type: 'object', not: { type: 'object', required: ['x'] }, properties: { x: { type: 'string' } } }],
  ['sequentialDate', { type: 'array', minItems: 4, maxItems: 4, items: { type: 'string', sequentialDate: 'hours' } }],
  ['sequentialDate days', { type: 'array', minItems: 3, maxItems: 3, items: { type: 'string', 'x-sequentialDate': true } }],
  ['sequentialDate bad', { type: 'string', sequentialDate: 'fortnights' }],
  ['autoIncrement', { type: 'array', minItems: 4, maxItems: 4, items: { type: 'integer', autoIncrement: true, minimum: 10 } }],
  ['autoIncrement offset', { type: 'array', minItems: 3, maxItems: 3, items: { type: 'integer', autoIncrement: { initialOffset: 500 } } }],
  ['template', { type: 'object', required: ['a', 'b'], properties: { a: { type: 'string', const: 'x' }, b: { template: 'value #{a}!' } } }],
  ['tuple and additionalItems', { type: 'array', items: [{ type: 'string' }, { type: 'integer' }], additionalItems: { type: 'boolean' } }],
  ['additionalItems only', { type: 'array', additionalItems: { type: 'boolean' }, minItems: 2 }],
  ['contains', { type: 'array', minItems: 4, maxItems: 4, items: { type: 'string' }, contains: { type: 'integer' } }],
  ['unique impossible', { type: 'array', minItems: 5, items: { type: 'boolean' }, uniqueItems: true }],
  ['dependencies oneOf', { type: 'object', required: ['kind'], properties: { kind: { enum: ['a', 'b'] } }, dependencies: { kind: { oneOf: [{ properties: { kind: { enum: ['a'] }, x: { type: 'string' } } }, { properties: { kind: { enum: ['b'] }, y: { type: 'integer' } } }] } } }],
  ['dependencies schema', { type: 'object', required: ['a'], properties: { a: { type: 'string' } }, dependencies: { a: { properties: { b: { type: 'integer' } }, required: ['b'] } } }],
  ['pattern properties fill', { type: 'object', patternProperties: { '^p_\\d$': { type: 'integer' } }, minProperties: 3 }],
  ['ref depth', { $ref: '#/definitions/tree', definitions: { tree: { type: 'object', required: ['kids'], properties: { kids: { type: 'array', minItems: 1, maxItems: 2, items: { $ref: '#/definitions/tree' } } } } } }],
  ['ref hash', { type: 'object', required: ['self'], properties: { self: { $ref: '#' } } }],
  ['missing ref', { type: 'object', required: ['x'], properties: { x: { $ref: '#/definitions/nope' } } }],
  ['oneOf enum filter', { oneOf: [{ minimum: 0, maximum: 5 }, { minimum: 10, maximum: 20 }], enum: [1, 7, 12, 30] }],
  ['faker args', { type: 'object', required: ['a', 'b', 'c', 'd'], properties: { a: { type: 'string', faker: { 'helpers.arrayElement': [['x', 'y', 'z']] } }, b: { type: 'string', faker: { 'string.alpha': { length: 5 } } }, c: { faker: 'string.uuid' }, d: { type: 'string', faker: { 'lorem.sentence': [3] } } } }],
  ['faker template', { type: 'object', required: ['name', 'greeting'], properties: { name: { type: 'string', const: 'Ann' }, greeting: { type: 'string', faker: { 'helpers.fake': ['Hi #{name}'] } } } }],
  ['numbers more', { type: 'array', minItems: 6, maxItems: 6, items: { type: 'object', required: ['a', 'b', 'c', 'd'], properties: { a: { type: 'number', multipleOf: 0.25, minimum: 1, maximum: 3 }, b: { type: 'integer', multipleOf: 3, exclusiveMinimum: true, minimum: 3, maximum: 12 }, c: { type: 'number', multipleOf: 1e-7 }, d: { type: 'integer', minimum: 5, maximum: 4 } } } }],
  ['strings formats with lengths', { type: 'object', required: ['a', 'b', 'c', 'd'], properties: { a: { type: 'string', format: 'date-time', minLength: 30 }, b: { type: 'string', format: 'date', maxLength: 7 }, c: { type: 'string', format: 'time' }, d: { type: 'string', pattern: '^[a-c]{20,30}$', maxLength: 10 } } }],
]
const extraSets = [
  {},
  { requiredOnly: true },
  { alwaysFakeOptionals: true, fixedProbabilities: true },
  { optionalsProbability: 0.5 },
  { optionalsProbability: 0.5, fixedProbabilities: true },
  { useExamplesValue: true, useDefaultValue: true },
  { sortProperties: true },
  { pruneProperties: ['b'], omitNulls: true, ignoreProperties: ['c'] },
  { reuseProperties: true, fillProperties: false },
  { minItems: 2, maxItems: 3, minLength: 4, maxLength: 9 },
  { minDateTime: '2020-01-01T00:00:00.000Z', maxDateTime: '2020-12-31T00:00:00.000Z', refDepthMin: 1, refDepthMax: 2 },
  { failOnInvalidTypes: false, defaultInvalidTypeProduct: 'string', failOnInvalidFormat: false },
]
const props = { type: 'object', required: ['a'], properties: {
  a: { type: 'string', example: 'ex-a', default: 'def-a' }, b: { type: 'integer', examples: [5, 6], default: 7 },
  c: { type: 'string', format: 'unknown-format' }, d: { type: 'mystery' }, e: { type: 'null' }, f: { type: 'array', items: { type: 'string' } },
  g: { type: 'string', format: 'date-time' }, h: { $ref: '#/definitions/h' } }, definitions: { h: { type: 'object', properties: { h: { $ref: '#/definitions/h' } } } } }
for (const [name, schema] of extra) cases.push({ name: `extra > ${name}`, schema, jsfOnly: true })
extraSets.forEach((set, i) => cases.push({ name: `options > set ${i}`, schema: props, set, jsfOnly: true }))

const bundle = {
  Pet: { type: 'object', required: ['name'], properties: { name: { type: 'string' }, age: { type: 'integer', minimum: 0, maximum: 20 } } },
  Node: { type: 'object', properties: { value: { type: 'integer' }, next: { $ref: '#/__bundled__/Node' } } },
}
for (const [name, schema] of Object.entries(own)) cases.push({ name: `prism > ${name}`, schema, bundle })
for (const [name, schema] of Object.entries(own)) {
  cases.push({ name: `prism > ${name} (fillProperties=false)`, schema, bundle, prismSet: { fillProperties: false, useDefaultValue: true } })
}

const seeds = ['seed-1', '42']
const out = []
for (const c of cases) {
  for (const mode of ['prism', 'jsf']) {
    if (mode === 'jsf' && c.prismSet) continue
    if (mode === 'prism' && c.jsfOnly) continue
    for (const seed of seeds) {
      const record = { mode, seed, name: c.name, schema: c.schema }
      if (c.set) record.set = c.set
      if (c.prismSet) record.set = c.prismSet
      if (c.refs && c.refs.length) record.refs = c.refs
      if (c.bundle) record.bundle = c.bundle
      faker.seed(42)
      try {
        if (mode === 'prism') {
          // A fresh Prism process: json-schema-faker's defaults, then Prism's options.
          jsf.option(jsf.option.getDefaults())
          prism.resetGenerator()
          if (c.set) jsf.option(c.set)
          if (c.prismSet) jsf.option(c.prismSet)
          const resource = { method: 'get', path: '/x', responses: [] }
          const result = prism.generate(resource, c.bundle || {}, JSON.parse(JSON.stringify(c.schema)), seed)
          if (result._tag === 'Left') throw result.left
          else record.value = encode(result.right)
        } else {
          jsf.option(jsf.option.getDefaults())
          if (c.set) jsf.option(c.set)
          jsf.option('random', seedrandom(seed))
          const schema = JSON.parse(JSON.stringify(c.schema))
          record.value = encode(jsf.generate(c.bundle ? { ...schema, __bundled__: c.bundle } : schema, c.refs))
        }
      } catch (e) {
        // Stack frames (some messages embed a stack) depend on the machine.
        // json-schema-faker appends " in /path" after the stack when it rethrows.
        record.error = String(e && e.message).split('\n').map((l) => {
          if (!/^\s+at /.test(l)) return '\n' + l
          const m = / in (\/[^()]*)$/.exec(l)
          return m ? ' in ' + m[1] : ''
        }).join('').slice(1)
      }
      out.push(JSON.stringify(record))
    }
  }
}
// Units: randexp with json-schema-faker's settings, and the JavaScript number and date
// behaviour the port reimplements.
const patterns = ['[a-z]{3}', '\\d+', '(a|bc){2,4}', '[^\\W_]{5}', 'x*y+z?', '(\\w)\\1', '(?=a)b', '(?!a)b', '(?:ab)+', '[\\s\\S]{3}',
  '\\x41\\x4a', '\\u0041\\u00e9', '\\012\\0\\t', '\\cJ\\c?', '[\\b]', '\\\\n', '[a\\-z]', '[\\w-.]{4}', '[z-a]', '.{4}',
  '^(?:\\+?1[-. ]?)?\\(?\\d{3}\\)?[-. ]?\\d{3}[-. ]?\\d{4}$', 'a{2}b{1,}c{,3}', '{abc}', '\\bword\\B', '[^a-z]{3}', '[\\]]', '[]]',
  '(', ')', '[abc', 'a**', '*a', '(?<x>a)', 'a\\', '|', 'a|', '(a|)', '[\\D\\S]{2}', '\\9', '[a-\\d]', '[\\d-a]']
for (const p of patterns) {
  for (const seed of seeds) {
    jsf.option(jsf.option.getDefaults())
    jsf.option('random', seedrandom(seed))
    const rec = { unit: 'randexp', pattern: p, seed }
    try { rec.value = jsf.random.randexp(p) } catch (e) { rec.error = `${e.name}: ${e.message}` }
    out.push(JSON.stringify(rec))
  }
}
const rng = seedrandom('units')
const numbers = [0, 0.5, 1.5, 2.5, -2.5, 1.005, 123.456, 1e21, 1e-7, 0.000001, 5e-324, 123456789.123456789, -0.0001, 7]
for (let i = 0; i < 40; i++) numbers.push(rng() * Math.pow(10, Math.floor(rng() * 12) - 4))
for (const n of numbers) {
  for (const d of [0, 1, 2, 3, 7]) out.push(JSON.stringify({ unit: 'toFixed', n: encode(n), digits: d, value: n.toFixed(d) }))
  out.push(JSON.stringify({ unit: 'toExponential', n: encode(n), value: n.toExponential() }))
}
for (let i = 0; i < 200; i++) {
  const n = rng()
  out.push(JSON.stringify({ unit: 'radix36', n, value: n.toString(36) }))
}
const dates = ['2021-02-31', '2021-02-29T10:00:00Z', '2021-13-01', '2021-00-10', '2021-06-31 10:00:00.000Z', '1969-01-01 24:00:00.000Z',
  '1969-01-01 23:59:60.000Z', '1969-01-01 12:60:00.000Z', '+012345-01-01', '-000001-06-15T12:00:00Z', '2021-01-01T10:00Z', '2021-01-01T10Z', '2021',
  '2021-05', '1969-01-01 05:59:41.000', '2021-01-01T00:00:00.1234Z', '2021-01-01T00:00:00.Z', '2021-01-01T00:00:00+02:00', '2021-01-01T00:00:00-05:30',
  '1889-12-31T00:00:00.000Z', '0000-01-01T00:00:00Z', '9999-12-31T23:59:59.999Z', 'garbage', '']
for (const d of dates) {
  const t = new Date(d).getTime()
  out.push(JSON.stringify({ unit: 'date', input: d, value: Number.isNaN(t) ? null : new Date(t).toISOString() }))
}

process.stdout.write(out.join('\n') + '\n')
