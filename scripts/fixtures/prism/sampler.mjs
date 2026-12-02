// Records @stoplight/json-schema-sampler (Prism's static example generator) on a set of
// schemas. Run from a Prism checkout with dependencies installed:
//
//   node sampler.mjs <prism-dir> > testdata/prism/sampler.jsonl
//
// Each line: {"name", "schema", "doc"?, "value"} or {"name", "schema", "error"}; a value of
// undefined is recorded as {"$undefined": true}.
import { createRequire } from 'node:module';
import path from 'node:path';

const require = createRequire(path.join(process.argv[2], 'packages/http/package.json'));
const sampler = require('@stoplight/json-schema-sampler');

const node = {
  type: 'object',
  properties: { name: { type: 'string' }, children: { type: 'array', items: { $ref: '#/definitions/node' } } },
};
const deep = (n) => (n === 0 ? { type: 'string' } : { type: 'object', properties: { next: deep(n - 1) } });
const wide = { type: 'object', properties: Object.fromEntries(Array.from({ length: 3000 }, (_, i) => [`p${i}`, { type: 'integer' }])) };

const cases = [
  ['string', { type: 'string' }],
  ['string minLength', { type: 'string', minLength: 15 }],
  ['string maxLength', { type: 'string', maxLength: 3 }],
  ['string minLength over maxLength', { type: 'string', minLength: 10, maxLength: 4 }],
  ['formats', {
    type: 'object',
    properties: Object.fromEntries(['email', 'idn-email', 'date-time', 'date', 'time', 'ipv4', 'ipv6', 'hostname', 'idn-hostname', 'iri', 'iri-reference', 'uri', 'uri-reference', 'uri-template', 'json-pointer', 'relative-json-pointer', 'regex', 'unknown'].map((f) => [f, { type: 'string', format: f }])),
  }],
  ['uuids by property name', { type: 'object', properties: { id: { type: 'string', format: 'uuid' }, userId: { type: 'string', format: 'uuid' }, 'émoji 😀': { type: 'string', format: 'uuid' } } }],
  ['top-level uuid', { type: 'string', format: 'uuid' }],
  ['array of uuids', { type: 'array', items: { type: 'string', format: 'uuid' } }],
  ['password', { type: 'string', format: 'password' }],
  ['password minLength', { type: 'string', format: 'password', minLength: 20 }],
  ['numbers', { type: 'object', properties: { a: { type: 'number' }, b: { type: 'integer', minimum: 3 }, c: { type: 'number', maximum: -2 }, d: { type: 'number', exclusiveMinimum: 4 }, e: { type: 'number', exclusiveMaximum: 4 }, f: { type: 'number', exclusiveMinimum: 1, exclusiveMaximum: 2 } } }],
  ['boolean and null', { type: 'array', items: [{ type: 'boolean' }, { type: 'null' }] }],
  ['type list', { type: ['integer', 'string'] }],
  ['empty type list', { type: [] }],
  ['inferred types', { type: 'object', properties: { a: { minimum: 2 }, b: { maxLength: 3 }, c: { items: { type: 'integer' } }, d: { properties: { x: { type: 'boolean' } } }, e: {} } }],
  ['example wins', { type: 'string', example: 'ex', default: 'def' }],
  ['default', { type: 'string', default: 'def', enum: ['a'] }],
  ['const', { const: { a: 1 }, enum: [2] }],
  ['enum', { enum: [null, 1] }],
  ['examples', { type: 'integer', examples: [7, 8] }],
  ['empty enum falls back to type', { type: 'integer', enum: [] }],
  ['arrays', { type: 'object', properties: { one: { type: 'array', items: { type: 'integer' } }, three: { type: 'array', minItems: 3, items: { type: 'string' } }, none: { type: 'array', maxItems: 0, items: {} }, noItems: { type: 'array' }, contains: { type: 'array', contains: { type: 'boolean' } } } }],
  ['tuple', { type: 'array', items: [{ type: 'integer' }, { type: 'string' }], minItems: 4 }],
  ['additionalProperties', { type: 'object', additionalProperties: { type: 'integer' } }],
  ['additionalProperties with properties', { type: 'object', properties: { a: { type: 'string' } }, additionalProperties: { type: 'boolean' } }],
  ['allOf objects', { allOf: [{ type: 'object', properties: { a: { type: 'string' } } }, { properties: { b: { type: 'integer' } } }, { properties: { a: { example: 'over' } } }] }],
  ['allOf without types', { allOf: [{ properties: { a: { type: 'string' } } }, { properties: { b: { type: 'integer' } } }] }],
  ['allOf scalars', { allOf: [{ type: 'integer' }, { minimum: 5 }] }],
  ['allOf conflicting types', { allOf: [{ type: 'string' }, { type: 'integer' }] }],
  ['allOf nested', { type: 'object', properties: { x: { allOf: [{ type: 'object', properties: { a: { type: 'integer' } } }, { type: 'object', properties: { b: { type: 'string', format: 'email' } } }] } } }],
  ['oneOf', { oneOf: [{ type: 'string' }, { type: 'integer' }] }],
  ['anyOf', { anyOf: [{ type: 'boolean' }, { type: 'string' }] }],
  ['oneOf and anyOf', { oneOf: [{ type: 'integer' }], anyOf: [{ type: 'string' }] }],
  ['if then', { if: { type: 'object', properties: { a: { type: 'string' } } }, then: { properties: { b: { type: 'integer' } } } }],
  ['if then in array items', { type: 'array', minItems: 2, items: { if: { type: 'string' }, then: { minLength: 9 } } }],
  ['readOnly kept', { type: 'object', properties: { a: { type: 'string', readOnly: true }, b: { type: 'string', writeOnly: true } } }],
  ['ref', { type: 'object', properties: { n: { $ref: '#/definitions/node' } }, definitions: { node } }, null],
  ['ref encoded', { $ref: '#/definitions/a%20b' , definitions: { 'a b': { type: 'integer', minimum: 4 } } }, null],
  ['self ref', { type: 'object', properties: { self: { $ref: '#' } } }, null],
  ['depth limit', deep(20)],
  ['too many properties', wide],
  ['boolean schemas', { type: 'object', properties: { t: true, f: false } }],
];

for (const [name, schema, docArg] of cases) {
  const doc = docArg === null ? schema : undefined;
  const line = { name, schema };
  try {
    const value = doc ? sampler.sample(schema, { ticks: 2500 }, doc) : sampler.sample(schema, { ticks: 2500 });
    line.value = value === undefined ? { $undefined: true } : value;
  } catch (e) {
    line.error = e instanceof sampler.SchemaSizeExceededError ? 'SchemaSizeExceededError' : String(e);
  }
  process.stdout.write(JSON.stringify(line) + '\n');
}
