// Runs openapi-to-postmanv2's json-schema-faker (with the options it sets) on the schemas
// below, each on its own seedrandom sequence, and prints the results in jsf-calls.cjs's
// format: the cases cover keywords the converter's test data does not reach.
//
//   node jsf-cases.cjs <node_modules> > testdata/postman/jsf-cases.jsonl
'use strict';
const path = require('path');
const nm = process.argv[2];
const seedrandom = require(path.join(nm, 'seedrandom'));
let random = Math.random;
Math.random = () => random();
const RealDate = Date, now = RealDate.UTC(2026, 0, 1);
global.Date = class extends RealDate {
  constructor(...a) { if (a.length) super(...a); else super(now); }
  static now() { return now; }
};
require(path.join(nm, 'openapi-to-postmanv2/libV2/CollectionGeneration/schemaUtils.js'));
const jsf = require(path.join(nm, 'openapi-to-postmanv2/assets/json-schema-faker.js'));
const s = (o) => o;
const schemas = [
  { type: 'string', format: 'date-time' }, { type: 'string', format: 'date' }, { type: 'string', format: 'time' },
  { type: 'string', format: 'ipv4' }, { type: 'string', format: 'ipv6' }, { type: 'string', format: 'email' },
  { type: 'string', format: 'hostname' }, { type: 'string', format: 'uri' }, { type: 'string', format: 'uri-reference' },
  { type: 'string', format: 'uri-template' }, { type: 'string', format: 'json-pointer' }, { type: 'string', format: 'uuid' },
  { type: 'string', format: 'regex' }, { type: 'string', format: 'slug' }, { type: 'string', format: 'idn-email' },
  { type: 'string', format: 'unknown-format' }, { type: 'string', minLength: 10, maxLength: 12 },
  { type: 'string', pattern: '^[A-Z]{3}-\\d{2}(x|y)?\\s[^abc]\\w+$' }, { type: 'string', pattern: '[\\u00e0-\\u00ff]{3}' },
  { type: 'string', pattern: '(a)\\1[.]\\b\\B\\W\\D\\S' }, { type: 'string', pattern: '(?=x)(?!y)a{2,}b*c+' },
  { type: 'string', pattern: '\\x41\\u0042\\t\\n\\cA\\0' }, { type: 'string', pattern: '[\\w-][^\\s][\\d\\D]' },
  { type: 'string', pattern: '(' }, { type: 'string', pattern: 'a{2,3}?|b{,}|c{' }, { type: 'string', minLength: 3, pattern: 'a?' },
  { type: 'integer', minimum: 5, maximum: 10 }, { type: 'integer', exclusiveMinimum: true, minimum: 1, maximum: 3 },
  { type: 'integer', exclusiveMinimum: 4, exclusiveMaximum: 9 }, { type: 'number', multipleOf: 0.5, minimum: 1, maximum: 4 },
  { type: 'integer', multipleOf: 7, minimum: 10, maximum: 100 }, { type: 'number', minimum: 10, maximum: 1 },
  { type: 'integer', enum: [1, 5, 50, 500], maximum: 100 }, { type: 'string', enum: ['a', 'b', null], nullable: true },
  { type: 'boolean' }, { type: 'null' }, { type: ['string', 'integer'] }, { type: [] }, { type: 'weird' },
  { not: { type: 'string' } }, { type: 'object', not: { minimum: 3, maximum: 5, minLength: 1, maxLength: 4, required: ['a'] }, properties: { a: { type: 'string' } } },
  { not: { enum: [1, 2] } }, { enum: [1, 2, 3], oneOf: [{ minimum: 2 }, { maximum: 1 }] },
  { oneOf: [{ type: 'string' }, { type: 'integer' }] }, { anyOf: [{ type: 'boolean' }, { type: 'null' }] },
  { allOf: [{ type: 'object', properties: { a: { type: 'string' } } }, { properties: { b: { type: 'integer' } }, required: ['b'] }] },
  { allOf: [{ oneOf: [{ type: 'string' }] }] },
  { type: 'array', items: [{ type: 'string' }, { type: 'integer' }], additionalItems: { type: 'boolean' } },
  { type: 'array', items: { type: 'integer', minimum: 1, maximum: 3 }, uniqueItems: true, minItems: 3 },
  { type: 'array', minItems: 2 }, { type: 'array', additionalItems: { type: 'string' }, maxItems: 3 },
  { type: 'array', items: { type: 'string' }, maxItems: 0 }, { type: 'array', items: { type: 'string' }, minItems: 30 },
  { type: 'array', items: { type: 'object' } }, { type: 'array', items: true },
  { type: 'object', properties: { a: { type: 'string' } }, additionalProperties: { type: 'integer' } },
  { type: 'object', additionalProperties: true }, { type: 'object', additionalProperties: false, required: ['x'] },
  { type: 'object', additionalProperties: false, properties: { a: { type: 'string' }, b: { type: 'string' } } },
  { type: 'object', additionalProperties: false, maxProperties: 1, properties: { a: { type: 'string' }, b: { type: 'string' } } },
  { type: 'object', patternProperties: { '^x-[a-z]{2}$': { type: 'string' } }, minProperties: 2 },
  { type: 'object', properties: { 'x-ab': { type: 'integer' } }, patternProperties: { '^x-': { minimum: 3 } } },
  { type: 'object', properties: { a: { type: 'string' }, b: { type: 'string' } }, dependencies: { a: ['c'], b: { properties: { d: { type: 'integer' } } } } },
  { type: 'object', properties: { a: { type: 'string' } }, dependencies: { a: ['b'] } },
  { type: 'object', minProperties: 3, maxProperties: 4 }, { type: 'object', required: ['q', 'r'], additionalProperties: { type: 'string' } },
  { properties: { a: { type: 'string' } } }, { minimum: 3 }, { maxLength: 2 }, { items: { type: 'string' } },
  { type: 'string', default: 'dflt' }, { type: 'string', default: { type: 'string' } },
  { type: 'string', example: 'ex' }, { type: 'integer', example: 'not an integer' }, { type: 'array', items: { type: 'string' }, minItems: 5, example: ['a'] },
  { type: 'string', example: '{{var}}' }, { type: 'object', properties: { a: { type: 'integer' } }, example: { a: '{{v}}' } },
  { type: 'string', format: 'date-time', example: '2020-01-01T00:00:00' }, { type: 'string', pattern: '^[a-z]+$', example: 'ABC' },
  { type: 'object', properties: { id: { type: 'string' } }, example: { id: 'x', $schema: 'y' } },
  { $schema: 'http://json-schema.org/draft-07/schema#', type: 'string' }, { id: 'http://x/y', type: 'string' },
  { type: 'object', properties: { a: { $ref: '#/definitions/x' } }, definitions: { x: { type: 'string' } } },
  { type: 'object', properties: { a: { $ref: 'other.json' } } }, { $ref: '#' },
  { type: 'integer', 'x-autoIncrement': true, minimum: 10 }, { type: 'string', sequentialDate: 'hours' }, { type: 'string', sequentialDate: true },
  { type: 'string', jsonPath: '$.a' }, { type: 'object', properties: { pattern: { type: 'string' }, generate: { type: 'string' } } },
  { type: 'object', properties: { value: { type: 'string' } }, required: ['value'], items: { required: ['value'] } },
  { value: '<Circular reference to #/x detected>' }, { type: 'object', properties: { c: { value: '<Error>' } } },
  { type: 'object', properties: { list: { type: 'array', items: { type: 'object' } } }, required: ['list'] },
  { type: 'object', properties: { list: { type: 'array', items: { type: 'object' } } } },
];
const variants = [{ useExamplesValue: true }, { useExamplesValue: false }];
let n = 0;
for (const schema of schemas) {
  for (const v of variants) {
    jsf.option(Object.assign({ defaultMinItems: 2, defaultMaxItems: 2, reuseIdenticalSubSchemas: false }, v));
    const opts = {};
    for (const k of ['useExamplesValue', 'defaultMinItems', 'defaultMaxItems', 'reuseIdenticalSubSchemas', 'maxItems']) opts[k] = jsf.option(k);
    const seed = 'case' + (n++);
    random = seedrandom(seed);
    const text = JSON.stringify(schema);
    let res, err;
    try { res = jsf(JSON.parse(text), null, new Map()); } catch (e) { err = String(e && e.message); }
    const out = JSON.stringify(res);
    console.log(JSON.stringify({ seed, opts, schema: text, result: err === undefined ? (out === undefined ? '<undefined>' : out) : undefined, error: err }));
  }
}
