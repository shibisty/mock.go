// Records what postman-collection (Postman's Collection SDK) makes of collections and
// URLs: one line per case.
//
//   node sdk.cjs <node_modules> <postman-collection checkout> < collections.list > out.jsonl
//
// collections.list: one collection file per line. Collections: the JSON of
// new Collection(input).toJSON(), every UUID written as "<uuid>" (whole when small, else
// its SHA-256 and length). URLs (the SDK's own test fixtures and the literals of its URL
// tests): new Url(input).toJSON() and toString().
'use strict';
const path = require('path');
const fs = require('fs');
const crypto = require('crypto');

const [nodeModules, checkout] = process.argv.slice(2);
const sdk = require(path.join(nodeModules, 'postman-collection'));
const uuid = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g;
const SMALL = 20000;
const out = rec => process.stdout.write(JSON.stringify(rec) + '\n');

for (const file of fs.readFileSync(0, 'utf8').split('\n').filter(Boolean)) {
  const input = fs.readFileSync(file, 'utf8');
  let rec = { kind: 'collection', name: path.relative(process.cwd(), file) };
  try {
    const text = JSON.stringify(new sdk.Collection(JSON.parse(input)).toJSON()).replace(uuid, '<uuid>');
    rec.sha256 = crypto.createHash('sha256').update(text).digest('hex');
    rec.length = Buffer.byteLength(text);
    if (input.length < SMALL) {
      rec.input = input;
      rec.output = text;
    }
  } catch (e) {
    rec.error = String(e && e.message);
  }
  out(rec);
}

const fixtures = require(path.join(checkout, 'test/fixtures'));
const urls = [...fixtures.rawUrls];
const literal = /'((?:[^'\\\n]|\\.)*)'/g;
const source = fs.readFileSync(path.join(checkout, 'test/unit/url.test.js'), 'utf8');
for (const m of source.matchAll(literal)) {
  const s = m[1].replace(/\\'/g, "'").replace(/\\\\/g, '\\');
  if (/[/:?#{]/.test(s) && s.length < 300 && !urls.includes(s)) urls.push(s);
}
for (const input of urls) {
  try {
    const u = new sdk.Url(typeof input === 'string' ? input : JSON.parse(JSON.stringify(input)));
    out({ kind: 'url', input, json: JSON.stringify(u.toJSON()), string: u.toString() });
  } catch (e) {
    out({ kind: 'url', input, error: String(e && e.message) });
  }
}
for (const q of fixtures.rawQueryStrings) {
  out({ kind: 'query', input: q, json: JSON.stringify(sdk.QueryParam.parse(q)) });
}
