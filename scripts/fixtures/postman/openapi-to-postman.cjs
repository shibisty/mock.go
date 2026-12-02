// Converts OpenAPI documents to Postman collections with Postman's own converter
// (openapi-to-postmanv2, convertV2 — the path Postman's import takes) and prints one
// line per document and option set: the collection's SHA-256 and length (JSON.stringify,
// with every UUID written as "<uuid>"), or the error; with --full, the collection itself.
//
// The converter fakes example data with Math.random. Each conversion gets its own
// seedrandom (ARC4) sequence, seeded with "<name> <option set>", so the output is
// reproducible and the Go port can consume the same numbers in the same order. Fake
// date-times count back from the current time, which is fixed at 2026-01-01T00:00:00Z.
//
//   node openapi-to-postman.cjs <node_modules> [--full] < list   (lines: name<TAB>file)
'use strict';
const path = require('path');
const fs = require('fs');
const crypto = require('crypto');

const nodeModules = process.argv[2];
const full = process.argv.includes('--full');
const seedrandom = require(path.join(nodeModules, 'seedrandom'));
// json-schema-faker keeps a reference to Math.random from the time it is loaded, so the
// function is replaced before that and forwards to the current sequence.
let random = Math.random;
Math.random = () => random();
const RealDate = Date;
const now = RealDate.UTC(2026, 0, 1);
global.Date = class extends RealDate {
  constructor(...args) { if (args.length) super(...args); else super(now); }
  static now() { return now; }
};
const Converter = require(path.join(nodeModules, 'openapi-to-postmanv2'));

const optionSets = {
  default: {},
  tags: { folderStrategy: 'Tags' },
  example: { parametersResolution: 'Example' },
  plain: { requestNameSource: 'URL', schemaFaker: false, includeAuthInfoInExample: false },
  all: {
    folderStrategy: 'Tags', nestedFolderHierarchy: true, includeWebhooks: true, includeDeprecated: false,
    enableOptionalParameters: false, keepImplicitHeaders: true, alwaysInheritAuthentication: true,
    indentCharacter: 'Tab', preferredRequestBodyType: 'x-www-form-urlencoded', parametersResolution: 'Example',
  },
};
const uuid = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g;

// The converter logs schema faking problems to the console; they are not output.
console.log = () => {};
console.warn = () => {};
console.error = () => {};

const lines = fs.readFileSync(0, 'utf8').split('\n').filter(Boolean);
(async () => {
  for (const line of lines) {
    const [name, file] = line.split('\t');
    const data = fs.readFileSync(file, 'utf8');
    for (const [set, options] of Object.entries(optionSets)) {
      random = seedrandom(name + ' ' + set);
      const rec = await new Promise(resolve => {
        try {
          Converter.convertV2({ type: 'string', data }, options, (err, res) => {
            if (err) return resolve({ error: String(err.message) });
            if (!res.result) return resolve({ error: String(res.reason) });
            const text = JSON.stringify(res.output[0].data).replace(uuid, '<uuid>');
            const out = { sha256: crypto.createHash('sha256').update(text).digest('hex'), length: Buffer.byteLength(text) };
            if (full) out.collection = text;
            resolve(out);
          });
        } catch (e) {
          resolve({ error: 'thrown: ' + String(e && e.message) });
        }
      });
      process.stdout.write(JSON.stringify({ name, options: set, ...rec }) + '\n');
    }
  }
})();
