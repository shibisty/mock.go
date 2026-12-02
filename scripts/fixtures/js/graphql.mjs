#!/usr/bin/env node
// Records graphql-js parse() results for internal/graphql: the definitions of each document
// (kind, operation type and name) or the syntax error message and position.
//
//   GRAPHQL_MODULE=<graphql package dir> node scripts/fixtures/js/graphql.mjs > internal/graphql/testdata/parse.json
//
// scripts/fixtures/msw/export.sh runs it with the graphql-js version msw resolves (17.0.2).
//
// The inputs are hand-written documents plus random mutations of them, so that the error
// paths of the lexer and the parser are covered too. Strings are written as arrays of
// UTF-16 code units so that lone surrogates survive JSON.

import { createRequire } from 'node:module'
const require = createRequire(import.meta.url)
const { parse } = require(process.env.GRAPHQL_MODULE || 'graphql')

const ch = (...codes) => String.fromCharCode(...codes)
const units = (s) => Array.from({ length: s.length }, (_, i) => s.charCodeAt(i))

const documents = [
  'query GetUser { user { id } }',
  'mutation Login { user { id } }',
  'subscription OnCommentAdded { comment { id } }',
  '{ user { id } }',
  'query { anonymous }',
  '\n  query GetUser($id: ID!, $n: Int = 10) @live {\n    user(id: $id) { ...UserFields ... on Admin { level } ... @include(if: true) { x } }\n  }\n  fragment UserFields on User { firstName lastName }\n',
  'query A { a } mutation B { b } subscription C { c }',
  'query Q($list: [[Int!]]! = [[1, 2], [3]], $obj: In = {a: 1, b: "x", c: [true, false, null], d: ENUM}) { f(a: 1.5e10, b: -0, c: """block\n  string""") }',
  '"description" query Described { a }',
  '"""block description""" type User implements Node & Entity @key(fields: "id") { "field doc" id(arg: Int = 1 @deprecated): ID! @deprecated(reason: "no") }',
  'schema @dir { query: Query mutation: Mutation subscription: Subscription }',
  'scalar Date @specifiedBy(url: "x")',
  'interface Node implements Base { id: ID! }',
  'union SearchResult @u = | User | Post',
  'enum Color { RED "green doc" GREEN @x BLUE }',
  'input UserInput { name: String = "x" @d, age: Int! }',
  'directive @auth(requires: Role = ADMIN) repeatable on OBJECT | FIELD_DEFINITION',
  'directive @x on | QUERY | DIRECTIVE_DEFINITION',
  'extend schema @a', 'extend schema { query: Q }', 'extend scalar S @a', 'extend type T implements I',
  'extend type T @a', 'extend type T { f: Int }', 'extend interface I { f: Int }', 'extend union U = A',
  'extend enum E { A }', 'extend input I { a: Int }', 'extend directive @d @a',
  // Errors.
  'query GetUser() { user {{}', 'mutation Login() { user { {}', '', '   ', '# only a comment', 'query', 'query Q',
  'query Q {', 'query Q { }', 'query Q { a: }', 'query Q { a(b) }', "query Q { a(b: 'x') }", 'query Q { a(b: "x) }',
  'query Q { a(b: "x\n") }', 'query Q { a(b: "\\q") }', 'query Q { a(b: "\\u12") }', 'query Q { a(b: "\\u{110000}") }',
  'query Q { a(b: "\\u{1F600}") }', 'query Q { a(b: "\\uD83D\\uDE00") }', 'query Q { a(b: "\\uD83D\\u0041") }',
  'query Q { a(b: "\\uDE00") }', 'query Q { a(b: "\\u{}") }', 'query Q { a(b: "\\u{FFFFFFFFF}") }',
  'query Q { a(b: 01) }', 'query Q { a(b: 1.) }', 'query Q { a(b: 1e) }', 'query Q { a(b: 1.5a) }', 'query Q { a(b: .5) }',
  'query Q { a(b: ..) }', 'query Q { a(b: -) }', 'query Q { a(b: 0x1) }', 'query Q { a(b: 1.2.3) }', 'query Q { a(b: 12e+) }',
  'query Q($a: Int = $b) { a }', 'query Q($a: Int = [$b]) { a }', 'query Q($a: Int = $) { a }', 'query Q { a(b: $) }',
  'query Q { ...on }', 'fragment on on T { a }', 'fragment F T { a }', 'fragment F on { a }', 'query Q { ... }',
  'notAKeyword { a }', '"desc" { a }', '"desc" extend type T @a', '"desc" notakeyword', 'extend', 'extend foo',
  'extend type T', 'extend schema', 'extend scalar S', 'extend union U', 'extend enum E', 'extend input I',
  'extend directive @d', 'enum E { true }', 'enum E { null }', 'directive @d on NOWHERE', 'directive @d',
  'directive @d repeatable', 'type T { f(a): Int }', 'type T { f Int }', 'schema { foo: Q }', 'query Q { a } }',
  'query Q { a } garbage', 'query Q { a @ }', 'query Q { a(b: {c}) }', 'query Q { a(b: [1, 2) }', 'query Q { a(b: true false) }',
  'query Q { a(b: """unterminated) }', 'query Q { a(b: """has \\""" escaped""") }', 'query Q { a(b: """\r\n  x\r  y\n""") }',
  'query Q { a } ' + ch(0x7f), 'query Q { a } ' + ch(0x1), 'query Q { a } ' + ch(0xe9), 'query Q { a } ' + ch(0xd83d, 0xde00),
  'query Q { a } ' + ch(0xd83d), 'query Q { a } ' + ch(0xdc00), 'query Q { a(b: "' + ch(0xd83d) + '") }',
  'query Q { a(b: "' + ch(0xd83d, 0xde00) + ch(0xe9) + '") }', 'query Q { a(b: """' + ch(0xdfff) + '""") }',
  'query Q { a # comment ' + ch(0xd83d, 0xde00) + ch(0xd800) + '\n }', ch(0xfeff) + 'query Q { a }', 'query Q {\r\n a\r b\n}',
  'query Q { a } "', 'query Q { a } """', 'query Q { a } \'', 'query Q { a } ?', 'query Q { a } "\\"', 'query Q { a(b: "\\u{12345678}") }',
  'query Q { a(b: "\\u{D800}") }', 'query Q { a(b: "\\u{1}") }', 'query Q { a(b: "\\uZZZZ") }', 'query Q { a(b: "a\\/b\\b\\f\\n\\r\\t\\"\\\\") }',
  'query Q { alias: field(arg: "v") @dir(a: 1) { sub } }', 'subscription { s }', 'mutation { m }', 'query Q($v: [Int]!) { a }',
  'query Q($v: [Int) { a }', 'query Q($v: Int!!) { a }', 'query Q($v: Int @d(a: $x)) { a }', 'query Q("var doc" $v: Int) { a }',
  'type T implements & A & B { a: Int }', 'type T implements A B { a: Int }', 'union U = A | | B', 'input I { a: Int = $v }',
  'fragment F on T @d { a ...G }', 'query Q { a { ... on T { b } ...F @d } }', 'query Q { a(b: -12.5E-3, c: 0, d: -0.0) }',
]

// A small deterministic generator (mulberry32) so the mutations are the same on every run.
let seed = 7
const rand = () => {
  seed |= 0
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const pieces = ['{', '}', '(', ')', '[', ']', ':', '$', '!', '@', '...', '..', '.', '=', '|', '&', '"', '"""', '#', '\n', ' ', ',',
  'query', 'on', 'fragment', 'type', 'extend', '1', '-', 'e', '0', '1.5', 'x', '\\', '\\u', ch(0xd800), ch(0xe9), "'"]
const mutated = []
for (let i = 0; i < 1500; i++) {
  const base = documents[Math.floor(rand() * 30)]
  let s = base
  const edits = 1 + Math.floor(rand() * 3)
  for (let j = 0; j < edits; j++) {
    const at = Math.floor(rand() * (s.length + 1))
    const op = rand()
    if (op < 0.4) s = s.slice(0, at) + s.slice(at + 1 + Math.floor(rand() * 3))
    else s = s.slice(0, at) + pieces[Math.floor(rand() * pieces.length)] + s.slice(at)
  }
  mutated.push(s)
}

const results = [...documents, ...mutated].map((source) => {
  try {
    const doc = parse(source, { noLocation: true })
    return {
      source: units(source),
      definitions: doc.definitions.map((d) => ({ kind: d.kind, operation: d.operation ?? '', name: d.name?.value ?? '' })),
    }
  } catch (e) {
    return { source: units(source), error: e.message, position: e.positions?.[0] ?? -1 }
  }
})
process.stdout.write(JSON.stringify(results) + '\n')
