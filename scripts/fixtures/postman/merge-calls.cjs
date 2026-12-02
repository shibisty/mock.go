// Records the json-schema-merge-allof calls openapi-to-postmanv2 makes while converting
// the given documents: the schema (with its resolved allOf) and the merged schema or the
// error. Repeated calls are written once.
//
//   node merge-calls.cjs <node_modules> < list   (lines: name<TAB>file)
'use strict';
const path = require('path'), fs = require('fs');
const nm = process.argv[2];
const mPath = require.resolve(path.join(nm, 'json-schema-merge-allof'));
const merge = require(mPath);
const seen = new Set();
function wrapper(schema, options) {
  let text;
  try { text = JSON.stringify(schema); } catch (e) { return merge(schema, options); }
  let res, err;
  try { res = merge(schema, options); } catch (e) { err = String(e && e.message); }
  const line = JSON.stringify({ schema: text, result: err === undefined ? JSON.stringify(res) : undefined, error: err });
  if (text.length < 100000 && !seen.has(line)) {
    seen.add(line);
    process.stdout.write(line + '\n');
  }
  if (err !== undefined) throw new Error(err);
  return res;
}
Object.assign(wrapper, merge);
require.cache[mPath].exports = wrapper;
const C = require(path.join(nm, 'openapi-to-postmanv2'));
console.log = console.warn = console.error = () => {};
const lines = fs.readFileSync(0, 'utf8').trim().split('\n');
(async () => {
  for (const l of lines) {
    const file = l.split('\t')[1];
    await new Promise(r => {
      try { C.convertV2({ type: 'string', data: fs.readFileSync(file, 'utf8') }, {}, () => r()); } catch (x) { r(); }
    });
  }
})();
