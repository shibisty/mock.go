// Converts Discovery documents with APIs-guru's google-discovery-to-swagger (as its
// test/discovery2swagger does: strict mode, JSON.stringify(openapi, null, 2)) and prints
// one line per document: the file, the converter's error or the sha256 and length of the
// result.
//
//   node discovery.cjs <google-discovery-to-swagger dir> <discovery doc>... > out.jsonl
'use strict';
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

const [dir, ...files] = process.argv.slice(2);
const converter = require(path.resolve(dir, 'src/index.js'));
converter.setStrict(true);

for (const file of files) {
  const rel = file.split(path.sep).slice(-3).join('/');
  let line;
  try {
    const out = JSON.stringify(converter.convert(JSON.parse(fs.readFileSync(file, 'utf8'))), null, 2);
    line = { file: rel, sha256: crypto.createHash('sha256').update(out).digest('hex'), length: Buffer.byteLength(out) };
  } catch (e) {
    line = { file: rel, error: String(e && e.message) };
  }
  process.stdout.write(JSON.stringify(line) + '\n');
}
