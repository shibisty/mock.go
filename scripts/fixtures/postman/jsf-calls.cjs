// Records the json-schema-faker calls openapi-to-postmanv2 makes while converting the
// given documents (with the default options and with parametersResolution Example): the
// schema, the faker options in force, a per-call seed, and the result. Each call runs on
// its own seedrandom sequence; calls with reuseIdenticalSubSchemas (whose sub-schema
// sharing JSON cannot carry) and schemas of 4000 characters or more are left out, and
// repeated (schema, options) pairs are written once.
//
//   node jsf-calls.cjs <node_modules> < list   (lines: name<TAB>file)
'use strict';
const path = require('path'), fs = require('fs');
const nm = process.argv[2];
const seedrandom = require(path.join(nm, 'seedrandom'));
let random = Math.random;
Math.random = () => random();
const RealDate = Date, now = RealDate.UTC(2026, 0, 1);
global.Date = class extends RealDate {
  constructor(...a) { if (a.length) super(...a); else super(now); }
  static now() { return now; }
};
const jsfPath = require.resolve(path.join(nm, 'openapi-to-postmanv2/assets/json-schema-faker.js'));
const jsf = require(jsfPath);
let n = 0;
const seen = new Set();
function wrapper(schema, refs, cache) {
  const opts = {};
  for (const k of ['useExamplesValue', 'defaultMinItems', 'defaultMaxItems', 'reuseIdenticalSubSchemas', 'maxItems']) opts[k] = jsf.option(k);
  let text;
  try { text = JSON.stringify(schema); } catch (e) { return jsf(schema, refs, cache); }
  const seed = 'jsf' + (n++);
  const saved = random;
  random = seedrandom(seed);
  let res, err;
  try { res = jsf(schema, refs, new Map()); } catch (e) { err = String(e && e.message); }
  random = saved;
  const key = text + JSON.stringify(opts);
  if (!opts.reuseIdenticalSubSchemas && text.length < 4000 && !seen.has(key)) {
    seen.add(key);
    const out = JSON.stringify(res);
    process.stdout.write(JSON.stringify({ seed, opts, schema: text, result: err === undefined ? (out === undefined ? '<undefined>' : out) : undefined, error: err }) + '\n');
  }
  if (err !== undefined) throw new Error(err);
  return res;
}
Object.assign(wrapper, jsf);
require.cache[jsfPath].exports = wrapper;
const C = require(path.join(nm, 'openapi-to-postmanv2'));
console.log = console.warn = console.error = () => {};
const lines = fs.readFileSync(0, 'utf8').trim().split('\n');
(async () => {
  for (const l of lines) {
    const file = l.split('\t')[1];
    for (const options of [{}, { parametersResolution: 'Example' }]) {
      await new Promise(r => {
        try { C.convertV2({ type: 'string', data: fs.readFileSync(file, 'utf8') }, options, () => r()); } catch (x) { r(); }
      });
    }
  }
})();
