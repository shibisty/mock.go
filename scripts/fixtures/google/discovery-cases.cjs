// Edge cases for google-discovery-to-swagger (each a small Discovery document) and
// ICU's localeCompare on ASCII keys; prints testdata/google/discovery-cases.jsonl.
//
//   node discovery-cases.cjs <google-discovery-to-swagger dir>
'use strict';
const path = require('path');
const converter = require(path.resolve(process.argv[2], 'src/index.js'));
converter.setStrict(true);

const base = () => ({
  kind: 'discovery#restDescription', discoveryVersion: 'v1', protocol: 'rest',
  id: 'demo:v1', name: 'demo', version: 'v1', title: 'Demo API', description: 'A demo.',
  ownerDomain: 'google.com', ownerName: 'Google', rootUrl: 'https://demo.googleapis.com/',
  servicePath: '', documentationLink: ' https://developers.google.com/demo ',
  parameters: {
    '$.xgafv': { type: 'string', location: 'query', enum: ['1', '2'], description: 'V1 error format.' },
    alt: { type: 'string', location: 'query', default: 'json', enum: ['json', 'media', 'proto'] },
    'a[]b': { type: 'string', location: 'query' },
    'x y/z w': { type: 'boolean', location: 'query' },
  },
  auth: { oauth2: { scopes: { 'https://www.googleapis.com/auth/demo': { description: 'See demo' }, 'https://www.googleapis.com/auth/other': {} } } },
  schemas: {
    Thing: {
      id: 'Thing', type: 'object', description: 'A thing.',
      properties: {
        name: { type: 'string', required: true, annotations: { required: ['demo.things.create'] } },
        size: { type: 'integer', format: 'int32', minimum: '0', maximum: '100', default: '7' },
        on: { type: 'boolean', default: 'true' },
        off: { type: 'boolean', default: 'false' },
        kind: { type: 'string', enum: ['alpha', 'beta'], enumDescriptions: ['A', 'B'], default: 'KIND_ALPHA' },
        parent: { $ref: 'Thing' },
        ext: { $ref: 'https://example.com/other.json' },
        items: { type: 'array', items: { $ref: 'Item' } },
        map: { type: 'object', additionalProperties: { type: 'string', default: 'x' } },
        default: { type: 'string' },
        id: { type: 'string', description: 'kept: an object' },
        notes: { type: 'string', annotations: { required: ['a'], other: true } },
        '10': { type: 'string' },
        '2': { type: 'number', default: 1.5 },
        Zeta: { type: 'string' }, zeta: { type: 'string' }, 'z-eta': { type: 'string' }, z_eta: { type: 'string' },
      },
    },
    Item: { id: 'Item', type: ['string', { $ref: 'Thing' }], extends: 'Thing', disallow: 'null', divisibleBy: 2, dependencies: { a: 'b', c: ['d'] } },
    Any: { type: 'any', disallow: ['string', { type: 'number' }], extends: [{ $ref: 'Thing' }] },
    Req: { type: 'object', required: true, properties: { a: { type: 'string', required: false } } },
    Enum: { type: 'string', enum: ['A'], default: 'X_Y' },
    Deep: { type: 'object', properties: { inner: { type: 'object', properties: { leaf: { type: 'integer', minimum: '-5', maximum: 'x10' } } } } },
  },
  methods: {
    ping: { id: 'demo.ping', path: 'v1/ping', httpMethod: 'GET', description: 'Ping.' },
  },
  resources: {
    things: {
      methods: {
        get: {
          id: 'demo.things.get', path: 'v1/{+name}', httpMethod: 'GET', parameterOrder: ['name', 'name'],
          parameters: {
            name: { type: 'string', location: 'path', required: true, pattern: '^things/[^/]+$' },
            view: { type: 'string', location: 'query', enum: ['BASIC', 'FULL'], default: 'BASIC' },
            fields: { type: 'string', location: 'query', repeated: true },
            ids: { type: 'integer', location: 'path', repeated: true, minimum: '1', maximum: '9' },
            alpha: { type: 'number', location: 'query' },
          },
          response: { $ref: 'Thing' }, scopes: ['https://www.googleapis.com/auth/demo', 'https://www.googleapis.com/auth/other'],
        },
        create: {
          id: 'demo.things.create', path: 'v1/things', httpMethod: 'POST', request: { $ref: 'Thing' }, response: { $ref: 'Thing' },
          supportsMediaUpload: true, mediaUpload: { accept: ['image/*', 'image/png', '*/*', 'text/plain'], maxSize: '10MB' },
        },
        upload: {
          id: 'demo.things.upload', path: 'v1/things:upload', httpMethod: 'PUT', request: { $ref: 'Thing', parameterName: 'thing' },
          supportsMediaUpload: true, mediaUpload: { accept: ['message/*'] },
        },
      },
      resources: {
        parts: {
          methods: {
            get: { id: 'demo.things.parts.get', path: 'v1/{+name}', httpMethod: 'DELETE', parameters: { name: { type: 'string', location: 'path' } } },
            list: { id: 'demo.things.parts.list', path: 'v1/{name}/parts', httpMethod: 'GET' },
          },
        },
      },
    },
    others: {
      methods: {
        get: { id: 'demo.others.get', path: 'v1/{+name}', httpMethod: 'GET', description: 'Other get.', parameters: { name: { type: 'string', location: 'path', description: 'Other name.' } } },
        x: { id: 'demo.others.x', path: '/v1/{other}', httpMethod: 'PATCH' },
      },
    },
    empty: {},
  },
});

const cases = [];
const add = (name, mutate) => { const d = base(); const r = mutate(d); cases.push([name, r === undefined ? d : r]); };
add('full', () => {});
add('minimal', d => ({ kind: d.kind, discoveryVersion: 'v1', protocol: 'rest', servicePath: '/svc/' }));
add('no rootUrl, no auth, no schemas', d => { delete d.rootUrl; delete d.auth; delete d.schemas; delete d.documentationLink; d.servicePath = 'demo/v1/'; });
add('rootUrl with port and user', d => { d.rootUrl = 'http://user@localhost:8080/base/'; });
add('no discoveryVersion', d => { delete d.discoveryVersion; });
add('discoveryVersion v2', d => { d.discoveryVersion = 'v2'; });
add('rpc protocol', d => { d.protocol = 'rpc'; });
add('no servicePath', d => { delete d.servicePath; });
add('auth with apiKey', d => { d.auth.apiKey = {}; });
add('auth not oauth2', d => { d.auth = { saml: {} }; });
add('parameter in header', d => { d.parameters.h = { type: 'string', location: 'header' }; });
add('parameter of type object', d => { d.parameters.o = { type: 'object', location: 'query' }; });
add('parameter with $ref', d => { d.parameters.r = { $ref: 'Thing', location: 'query', type: 'string' }; });
add('parameter with properties', d => { d.parameters.p = { type: 'string', location: 'query', properties: {} }; });
add('parameter with additionalProperties', d => { d.parameters.p = { type: 'string', location: 'query', additionalProperties: {} }; });
add('parameter with annotations', d => { d.parameters.p = { type: 'string', location: 'query', annotations: {} }; });
add('unknown param in parameterOrder', d => { d.resources.things.methods.get.parameterOrder = ['nope']; });
add('request without $ref', d => { d.resources.things.methods.create.request = { type: 'object' }; });
add('default type mismatch', d => { d.schemas.Thing.properties.size.default = '7'; d.schemas.Thing.properties.size.type = 'array'; });
add('default number for string', d => { d.schemas.Thing.properties.x = { type: 'string', default: 5 }; });
add('ambiguous enum default', d => { d.schemas.Thing.properties.kind = { type: 'string', enum: ['a', 'ba'], default: 'XBA' }; });
add('null in schema', d => { d.schemas.Thing.properties.nul = null; });
add('object default', d => { d.schemas.Thing.properties.obj = { type: 'object', default: { a: 1 } }; });
add('array type default', d => { d.schemas.Thing.properties.arr = { type: ['string'], default: 'x' }; });
add('equivalent paths', d => { d.methods.a = { id: 'a', path: 'v1/{a}/x', httpMethod: 'GET' }; d.methods.b = { id: 'b', path: 'v1/{b}/x', httpMethod: 'POST' }; });
add('servicePath without slashes', d => { d.servicePath = 'svc'; });
add('scopes object on method', d => { d.resources.things.methods.get.scopes = { a: 'x' }; });

for (const [name, input] of cases) {
  const text = JSON.stringify(input);
  let line;
  try {
    line = { name, input: text, output: JSON.stringify(converter.convert(JSON.parse(text)), null, 2) };
  } catch (e) {
    line = { name, input: text, error: String(e && e.message) };
  }
  process.stdout.write(JSON.stringify(line) + '\n');
}

// localeCompare: random ASCII keys and Discovery-like names, in ICU's order.
let seed = 42;
const rnd = n => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; };
const chars = ' _-,;:!?.\'"()[]{}@*/\\&#%`^+<=>|~$0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ';
const keys = ['a', 'A', 'aa', 'aA', 'Aa', 'AA', 'a-b', 'a_b', 'ab', 'a.b', 'a1', 'a-1', '$ref', 'ref', '$.xgafv', 'alt', 'access_token', 'uploadType', 'upload_protocol', '10', '2', 'zeta', 'Zeta', 'z-eta', 'z_eta'];
for (let i = 0; i < 2000; i++) {
  let s = '';
  const len = 1 + rnd(6);
  for (let j = 0; j < len; j++) s += chars[rnd(chars.length)];
  keys.push(s);
}
process.stdout.write(JSON.stringify({ name: 'localeCompare', keys: [...new Set(keys)].sort((a, b) => a.localeCompare(b)) }) + '\n');
