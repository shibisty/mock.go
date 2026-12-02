// Runs json-schema-merge-allof with openapi-to-postmanv2's options on the schemas below and
// prints the results in merge-calls.cjs's format: cases the converter's test data does not
// reach.
//
//   node merge-cases.cjs <node_modules> > testdata/postman/merge-cases.jsonl
'use strict';
const path = require('path');
const _ = require(path.join(process.argv[2], 'lodash'));
const mergeAllOf = require(path.join(process.argv[2], 'json-schema-merge-allof'));
const options = () => ({
  ignoreAdditionalProperties: true,
  resolvers: {
    defaultResolver: (compacted) => compacted[0],
    enum: (values) => _.uniq(_.concat(...values)),
  },
});
const schemas = [
  { allOf: [{ type: ['string', 'null'] }, { type: ['null', 'string', 'integer'] }] },
  { allOf: [{ type: ['string'] }, { type: ['integer'] }] },
  { allOf: [{ type: 'string' }, { type: 'integer' }] },
  { allOf: [{ minimum: 1, maximum: 10, exclusiveMinimum: 0 }, { minimum: 3, maximum: 8, exclusiveMaximum: 9 }] },
  { allOf: [{ minLength: 1, maxLength: 9, minItems: 1, maxItems: 5, minProperties: 1, maxProperties: 3 }, { minLength: 2, maxLength: 4, minItems: 2, maxItems: 4, minProperties: 2, maxProperties: 2 }] },
  { allOf: [{ multipleOf: 0.5 }, { multipleOf: 0.75 }] }, { allOf: [{ multipleOf: 4 }, { multipleOf: 6 }] },
  { allOf: [{ pattern: '^a' }, { pattern: 'b$' }] }, { allOf: [{ not: { type: 'string' } }, { not: { type: 'integer' } }] },
  { allOf: [{ required: ['b', 'a'] }, { required: ['c', 'a'] }] }, { allOf: [{ enum: [1, 2] }, { enum: [2, 3] }] },
  { allOf: [{ uniqueItems: false }, { uniqueItems: true }] }, { allOf: [{ examples: [1, { a: 1 }] }, { examples: [{ a: 1 }, 2] }] },
  { allOf: [{ title: 'a', description: 'b', default: 1, $id: 'x' }, { title: 'c', description: 'd', default: 2, $id: 'y' }] },
  { allOf: [{ anyOf: [{ type: 'string' }, { type: 'integer' }] }, { anyOf: [{ minimum: 1 }, { minLength: 2 }] }] },
  { allOf: [{ oneOf: [{ type: 'string' }] }, { oneOf: [{ type: 'string', minLength: 1 }, { type: 'integer' }] }] },
  { allOf: [{ oneOf: [{ type: 'string' }, { type: 'integer' }] }] },
  { allOf: [{ items: { type: 'string' } }, { items: { minLength: 1 } }] },
  { allOf: [{ items: [{ type: 'string' }, { type: 'integer' }] }, { items: [{ minLength: 1 }], additionalItems: false }] },
  { allOf: [{ items: [{ type: 'string' }], additionalItems: { type: 'integer' } }, { items: { minimum: 1 } }] },
  { allOf: [{ additionalProperties: false, properties: { a: { type: 'string' } } }, { properties: { b: { type: 'integer' } }, additionalProperties: { type: 'string' } }] },
  { allOf: [{ patternProperties: { '^x': { type: 'string' } } }, { patternProperties: { '^x': { minLength: 1 }, '^y': { type: 'integer' } } }] },
  { allOf: [{ properties: { a: false } }, { additionalProperties: false, properties: { a: { type: 'string' } } }] },
  { allOf: [{ dependencies: { a: ['b'] } }, { dependencies: { a: ['c'], d: { required: ['e'] } } }] },
  { allOf: [{ dependencies: { a: ['b'] } }, { dependencies: { a: { required: ['c'] } } }] },
  { allOf: [{ definitions: { x: { type: 'string' } } }, { definitions: { x: { minLength: 1 }, y: { type: 'integer' } } }] },
  { allOf: [{ propertyNames: { minLength: 1 } }, { propertyNames: { maxLength: 9 } }, { contains: { type: 'string' } }, { contains: { minLength: 2 } }] },
  { allOf: [{ allOf: [{ type: 'object' }, { properties: { a: { type: 'string' } } }] }, { required: ['a'] }] },
  { allOf: [true, { type: 'string' }] }, { allOf: [false, { type: 'string' }] }, { allOf: [true] },
  { allOf: [{ 'x-ext': 1, nullable: true }, { 'x-ext': 2, readOnly: true }] },
  { allOf: [{ type: 'object' }, null] }, { allOf: 'oops' },
  { allOf: [{ additionalProperties: 5 }, { additionalProperties: { type: 'string' } }] },
];
for (const schema of schemas) {
  const text = JSON.stringify(schema);
  let res, err;
  try { res = mergeAllOf(JSON.parse(text), options()); } catch (e) { err = String(e && e.message); }
  console.log(JSON.stringify({ schema: text, result: err === undefined ? JSON.stringify(res) : undefined, error: err }));
}
