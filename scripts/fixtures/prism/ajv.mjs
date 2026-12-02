// Records Prism's schema validation (validateAgainstSchema: Ajv 8 with Prism's options and
// formats) for a set of schema/data cases. Run from a Prism checkout with dependencies
// installed and packages/http built:
//
//   node ajv.mjs <prism-dir> > testdata/prism/ajv.jsonl
//
// Each line: {"name", "schema", "data", "coerce", "context", "prefix", "diagnostics", "coerced"}.
import { createRequire } from 'node:module';
import path from 'node:path';

const prismDir = process.argv[2];
const require = createRequire(path.join(prismDir, 'packages/http/package.json'));
const { validateAgainstSchema } = require('./dist/validator/validators/utils.js');

const D7 = 'http://json-schema.org/draft-07/schema#';
const D19 = 'https://json-schema.org/draft/2019-09/schema';
const D20 = 'https://json-schema.org/draft/2020-12/schema';

// [name, schema, data, options]
const cases = [
  // types
  ['type string ok', { type: 'string' }, 'a'],
  ['type string fail', { type: 'string' }, 1],
  ['type integer fail on float', { type: 'integer' }, 1.5],
  ['type integer ok', { type: 'integer' }, 2],
  ['type number fail', { type: 'number' }, '1'],
  ['type null', { type: 'null' }, 0],
  ['type array of types', { type: ['string', 'null'] }, 3],
  ['type object fail on array', { type: 'object' }, []],
  ['type array fail on object', { type: 'array' }, {}],
  ['type boolean fail', { type: 'boolean' }, 'true'],
  ['type with rules: error after enum', { type: 'string', minLength: 2, enum: ['ab'] }, 3],
  ['type without type rules: error before enum', { type: 'string', enum: ['ab'] }, 3],
  ['type object with properties on string', { type: 'object', properties: { a: { type: 'string' } }, required: ['a'] }, 'x'],
  ['type integer with minimum', { type: 'integer', minimum: 3 }, 1.5],
  ['nullable', { type: 'string', nullable: true }, null],
  // numbers
  ['minimum', { minimum: 5 }, 4],
  ['maximum', { maximum: 5 }, 6],
  ['exclusiveMinimum', { exclusiveMinimum: 100 }, 100],
  ['exclusiveMaximum', { exclusiveMaximum: 1.5 }, 2],
  ['multipleOf', { multipleOf: 3 }, 7],
  ['multipleOf float ok', { multipleOf: 0.5 }, 2.5],
  ['multipleOf float fail', { multipleOf: 0.01 }, 0.075],
  ['number keywords order', { type: 'number', minimum: 10, multipleOf: 3, maximum: 1 }, 5],
  ['minimum ignores strings', { minimum: 5 }, 'x'],
  // strings
  ['minLength', { minLength: 3 }, 'ab'],
  ['maxLength', { maxLength: 2 }, 'abc'],
  ['maxLength unicode', { maxLength: 2 }, '😀😀'],
  ['pattern', { pattern: '^[A-Z]+$' }, 'abc'],
  ['pattern ok', { pattern: '\\d{3}' }, 'a123'],
  ['pattern escaped slash', { pattern: '^[\\w\\d+\\/=]*$' }, 'a b'],
  ['string keywords order', { type: 'string', pattern: '^a', minLength: 5, maxLength: 1 }, 'bcd'],
  // formats
  ['format date ok', { format: 'date' }, '2020-02-29'],
  ['format date fail', { format: 'date' }, '2019-02-29'],
  ['format time', { format: 'time' }, '25:00:00'],
  ['format date-time ok', { format: 'date-time' }, '2019-08-24T14:15:22Z'],
  ['format date-time offset', { format: 'date-time' }, '2019-08-24T14:15:22+0200'],
  ['format date-time fail', { format: 'date-time' }, '2019-08-24 14:15'],
  ['format email', { format: 'email' }, 'no-at-sign'],
  ['format email ok', { format: 'email' }, 'a.b@example.com'],
  ['format uri', { format: 'uri' }, 'example.com'],
  ['format uri ok', { format: 'uri' }, 'https://example.com/a?b#c'],
  ['format uri-reference', { format: 'uri-reference' }, '../a b'],
  ['format uuid', { format: 'uuid' }, '1234'],
  ['format uuid ok', { format: 'uuid' }, '123e4567-e89b-12d3-a456-426614174000'],
  ['format ipv4', { format: 'ipv4' }, '256.1.1.1'],
  ['format ipv6', { format: 'ipv6' }, '::1'],
  ['format hostname', { format: 'hostname' }, '-bad.example'],
  ['format hostname ok', { format: 'hostname' }, 'example.com'],
  ['format byte', { format: 'byte' }, 'abc!'],
  ['format byte ok', { format: 'byte' }, 'aGVsbG8='],
  ['format int32 on number', { format: 'int32' }, 2147483648],
  ['format int32 on string', { format: 'int32' }, 'x'],
  ['format int64 float', { format: 'int64' }, 1.5],
  ['format duration', { format: 'duration' }, 'P1DT'],
  ['format duration ok', { format: 'duration' }, 'P1DT2H'],
  ['format regex', { format: 'regex' }, '[a-'],
  ['format json-pointer', { format: 'json-pointer' }, 'a/b'],
  ['format unknown', { format: 'whatever' }, 'x'],
  ['format password', { format: 'password' }, ''],
  // arrays
  ['minItems', { minItems: 2 }, [1]],
  ['maxItems', { maxItems: 1 }, [1, 2]],
  ['uniqueItems', { uniqueItems: true }, [1, 2, 1]],
  ['uniqueItems objects', { uniqueItems: true }, [{ a: 1 }, { a: 1 }]],
  ['items', { items: { type: 'number' } }, [1, 'a', 'b']],
  ['items tuple and additionalItems false', { items: [{ type: 'string' }], additionalItems: false }, ['a', 1, 2]],
  ['items tuple additionalItems schema', { items: [{}], additionalItems: { type: 'string' } }, [1, 2, 'x', 3]],
  ['contains', { contains: { type: 'string' } }, [1, 2]],
  ['contains ok', { contains: { type: 'string' } }, [1, 'a']],
  ['array keywords order', { type: 'array', uniqueItems: true, items: { type: 'integer' }, minItems: 5, contains: { const: 9 } }, [1, 1, 'x']],
  // objects
  ['required', { required: ['a', 'b'] }, { b: 1 }],
  ['required all', { type: 'object', required: ['a', 'b', 'c'] }, {}],
  ['properties', { properties: { a: { type: 'string' }, b: { type: 'integer' } } }, { a: 1, b: 'x' }],
  ['nested properties path', { properties: { a: { properties: { 'b/c': { type: 'string' } } } } }, { a: { 'b/c': 1 } }],
  ['additionalProperties false', { properties: { a: {} }, additionalProperties: false }, { a: 1, b: 2, c: 3 }],
  ['additionalProperties schema', { properties: { a: {} }, additionalProperties: { type: 'string' } }, { a: 1, b: 2 }],
  ['patternProperties', { patternProperties: { '^x-': { type: 'string' } } }, { 'x-a': 1, y: 2 }],
  ['additionalProperties with patternProperties', { patternProperties: { '^x-': {} }, additionalProperties: false }, { 'x-a': 1, y: 2 }],
  ['minProperties', { minProperties: 2 }, { a: 1 }],
  ['maxProperties', { maxProperties: 1 }, { a: 1, b: 2 }],
  ['dependencies array', { dependencies: { a: ['b', 'c'] } }, { a: 1 }],
  ['dependencies single', { dependencies: { a: ['b'] } }, { a: 1 }],
  ['dependencies schema', { dependencies: { a: { required: ['z'] } } }, { a: 1 }],
  ['propertyNames', { propertyNames: { maxLength: 2 } }, { abc: 1, ab: 2 }],
  ['object keywords order', { type: 'object', properties: { a: { type: 'string' } }, required: ['b'], additionalProperties: false, minProperties: 3 }, { a: 1, c: 2 }],
  // combinators
  ['enum', { enum: ['open', 'close'] }, 'x'],
  ['enum with null and numbers', { enum: [1, null, 'a'] }, 2],
  ['enum objects', { enum: [{ a: 1 }] }, { a: 1 }],
  ['const', { const: 'x' }, 'y'],
  ['const object', { const: { a: [1] } }, { a: [1] }],
  ['anyOf', { anyOf: [{ type: 'string' }, { minimum: 5 }] }, 1],
  ['anyOf ok', { anyOf: [{ type: 'string' }, { minimum: 5 }] }, 6],
  ['oneOf none', { oneOf: [{ type: 'string' }, { type: 'boolean' }] }, 1],
  ['oneOf two', { oneOf: [{ type: 'number' }, { minimum: 0 }] }, 1],
  ['oneOf ok', { oneOf: [{ type: 'number' }, { type: 'string' }] }, 1],
  ['allOf', { allOf: [{ type: 'string' }, { minLength: 3 }] }, 'a'],
  ['not', { not: { type: 'string' } }, 'a'],
  ['not ok', { not: { type: 'string' } }, 1],
  ['if then', { if: { properties: { a: { const: 1 } } }, then: { required: ['b'] } }, { a: 1 }],
  ['if else', { if: { properties: { a: { const: 1 } } }, then: { required: ['b'] }, else: { required: ['c'] } }, { a: 2 }],
  ['if without then', { if: { type: 'string' } }, 1],
  ['ref to definitions', { definitions: { s: { type: 'string' } }, properties: { a: { $ref: '#/definitions/s' } } }, { a: 1 }],
  ['ref with siblings', { definitions: { s: { type: 'string' } }, properties: { a: { $ref: '#/definitions/s', maxLength: 1 } } }, { a: 'xyz' }],
  ['recursive ref', { properties: { child: { $ref: '#' }, v: { type: 'integer' } } }, { child: { child: { v: 'x' } } }],
  ['boolean schema false', { properties: { a: false } }, { a: 1 }],
  ['empty schema', {}, { anything: [1] }],
  ['annotations only', { description: 'd', title: 't', examples: [1] }, 5],
  ['many errors in order', { type: 'object', properties: { a: { type: 'string', enum: ['x'] }, b: { minimum: 3 } }, required: ['c', 'd'] }, { a: 1, b: 1 }],
  // compile failures: Prism validates nothing
  ['enum empty', { enum: [] }, 1],
  ['type invalid', { type: 'strin' }, 1],
  ['nullable without type', { nullable: true }, 1],
  ['missing ref', { $ref: '#/definitions/none' }, 1],
  ['minimum not a number', { minimum: '5' }, 1],
  ['invalid pattern', { pattern: '[' }, 'a'],
  ['id keyword', { id: 'x', type: 'string' }, 1],
  // coercion (parameters and form bodies)
  ['coerce number', { type: 'object', properties: { a: { type: 'number' } } }, { a: '12' }, { coerce: true }],
  ['coerce number fail', { type: 'object', properties: { a: { type: 'number' } } }, { a: '12x' }, { coerce: true }],
  ['coerce integer', { type: 'object', properties: { a: { type: 'integer', minimum: 20 } } }, { a: '12' }, { coerce: true }],
  ['coerce integer from float string', { type: 'object', properties: { a: { type: 'integer' } } }, { a: '1.5' }, { coerce: true }],
  ['coerce boolean', { type: 'object', properties: { a: { type: 'boolean' }, b: { type: 'boolean' } } }, { a: 'true', b: 'yes' }, { coerce: true }],
  ['coerce null', { type: 'object', properties: { a: { type: 'null' } } }, { a: '' }, { coerce: true }],
  ['coerce string from number', { type: 'object', properties: { a: { type: 'string' } } }, { a: 5 }, { coerce: true }],
  ['coerce union', { type: 'object', properties: { a: { type: ['integer', 'boolean'] } } }, { a: 'true' }, { coerce: true }],
  ['coerce array items', { type: 'object', properties: { a: { type: 'array', items: { type: 'integer' } } } }, { a: ['1', 'x'] }, { coerce: true }],
  ['coerce not array', { type: 'object', properties: { a: { type: 'array' } } }, { a: '1' }, { coerce: true }],
  ['coerce hex string', { type: 'object', properties: { a: { type: 'number' } } }, { a: '0x10' }, { coerce: true }],
  ['coerce then enum', { type: 'object', properties: { a: { type: 'integer', enum: [1, 2] } } }, { a: '3' }, { coerce: true }],
  // prefixes and contexts
  ['query prefix', { type: 'object', properties: { age: { type: 'number' } }, required: ['name'] }, { age: 'x' }, { coerce: true, prefix: 'query' }],
  ['response body prefix', { type: 'object', properties: { a: { type: 'string' } } }, { a: 1 }, { context: 'output', prefix: 'body' }],
  ['no prefix', { type: 'object', properties: { a: { type: 'string' } } }, { a: 1 }, { prefix: '' }],
  ['additional found message', { additionalProperties: false }, { x: 1 }, { prefix: 'body' }],
  // 2019-09 and 2020-12
  ['2019 minContains', { $schema: D19, contains: { const: 1 }, minContains: 2 }, [1, 2]],
  ['2019 maxContains', { $schema: D19, contains: { const: 1 }, maxContains: 1 }, [1, 1]],
  ['2019 dependentRequired', { $schema: D19, dependentRequired: { a: ['b'] } }, { a: 1 }],
  ['2019 dependentSchemas', { $schema: D19, dependentSchemas: { a: { required: ['c'] } } }, { a: 1 }],
  ['2019 unevaluatedProperties', { $schema: D19, properties: { a: {} }, unevaluatedProperties: false }, { a: 1, b: 2 }],
  ['2019 unevaluatedProperties allOf', { $schema: D19, allOf: [{ properties: { a: {} } }], unevaluatedProperties: false }, { a: 1, b: 2 }],
  ['2019 unevaluatedProperties anyOf', { $schema: D19, anyOf: [{ properties: { a: { type: 'string' } } }, { properties: { b: {} } }], unevaluatedProperties: false }, { a: 1, b: 2 }],
  ['2019 unevaluatedItems', { $schema: D19, items: [{}], unevaluatedItems: false }, [1, 2]],
  ['2020 prefixItems', { $schema: D20, prefixItems: [{ type: 'number' }], items: false }, ['a', 2]],
  ['2020 prefixItems items schema', { $schema: D20, prefixItems: [{}], items: { type: 'string' } }, [1, 2, 'a']],
  ['2020 contains enum', { $schema: D20, type: 'array', contains: { enum: ['a', 'b'] }, minContains: 3 }, ['a', 'b', 'c']],
  ['2020 unevaluatedProperties', { $schema: D20, properties: { a: {} }, unevaluatedProperties: { type: 'string' } }, { a: 1, b: 2 }],
  ['draft7 ignores minContains', { $schema: D7, contains: { const: 1 }, minContains: 2 }, [1, 2]],
  ['draft7 ignores unevaluated', { unevaluatedProperties: false }, { a: 1 }],
];

const ctx = { input: 0, output: 1 };
for (const [name, schema, data, opts = {}] of cases) {
  const coerce = !!opts.coerce;
  const context = opts.context || 'input';
  const prefix = opts.prefix === undefined ? 'body' : opts.prefix;
  const copy = JSON.parse(JSON.stringify(data));
  const res = validateAgainstSchema(copy, schema, coerce, ctx[context], prefix || undefined);
  const diagnostics = res._tag === 'Some' ? res.value : [];
  process.stdout.write(JSON.stringify({ name, schema, data, coerce, context, prefix, diagnostics, coerced: copy }) + '\n');
}
