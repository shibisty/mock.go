#!/usr/bin/env bash
# Records Postman's own libraries into testdata/postman/:
#   sdk.jsonl, sdk-corpus.jsonl  — postman-collection's toJSON of collections, its URL
#                                  parsing (sdk.cjs);
#   openapi-to-postman.jsonl     — openapi-to-postmanv2's convertV2 on its test data
#                                  (openapi-to-postman.cjs), the small specifications in
#                                  openapi-to-postman-specs.tar.gz;
#   jsf-calls.jsonl.gz,          — the json-schema-faker and json-schema-merge-allof calls
#   merge-calls.jsonl.gz           it makes (jsf-calls.cjs, merge-calls.cjs).
#
#   scripts/fixtures/postman/export.sh [work-dir]
#
# Needs git, Node.js and npm. The corpus tests read $work/corpus (POSTMAN_SDK_CORPUS).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
cd "$work"
[ -f package.json ] || npm init -y >/dev/null
npm install --silent --no-audit --no-fund "openapi-to-postmanv2@$OPENAPI_TO_POSTMAN_VERSION" "postman-collection@$POSTMAN_COLLECTION_VERSION" "seedrandom@$SEEDRANDOM_VERSION"
[ -d o2p ] || git clone -q --depth 1 --branch "v$OPENAPI_TO_POSTMAN_VERSION" https://github.com/postmanlabs/openapi-to-postman.git o2p
[ -d pmc ] || git clone -q --depth 1 --branch "v$POSTMAN_COLLECTION_VERSION" https://github.com/postmanlabs/postman-collection.git pmc

out="$repo/testdata/postman"
mkdir -p "$out"

# openapi-to-postmanv2 on its own test data and on scripts/fixtures/postman/specs (every
# file, every option set).
rm -rf specs && mkdir specs && cp -R o2p/test/data/. specs/ && mkdir specs/mock.go && cp "$here"/specs/* specs/mock.go/
find specs -type f \( -name '*.json' -o -name '*.yaml' -o -name '*.yml' \) | LC_ALL=C sort |
  awk '{n=$0; sub("^specs/","",n); print n"\t"$0}' > specs.tsv
node "$here/openapi-to-postman.cjs" "$work/node_modules" < specs.tsv > "$out/openapi-to-postman.jsonl"

# The json-schema-faker and json-schema-merge-allof calls it makes, for the ports' tests.
node "$here/jsf-calls.cjs" "$work/node_modules" < specs.tsv | gzip -n -9 > "$out/jsf-calls.jsonl.gz"
node "$here/merge-calls.cjs" "$work/node_modules" < specs.tsv | gzip -n -9 > "$out/merge-calls.jsonl.gz"

# The specifications under 100 KB go into an archive the tests convert without the clone.
(cd specs && cut -f1 "$work/specs.tsv" | while read -r f; do
  [ "$(wc -c < "$f")" -lt 102400 ] && printf '%s\n' "$f"; done) > specs-small.list
tar -C specs --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - -T specs-small.list |
  gzip -n -9 > "$out/openapi-to-postman-specs.tar.gz"
cp o2p/LICENSE.md "$out/LICENSE.openapi-to-postman"

# The collections it makes become the SDK corpus.
rm -rf corpus && mkdir corpus
node -e '
const C = require(process.argv[1] + "/openapi-to-postmanv2"), fs = require("fs");
console.log = console.error = console.warn = () => {};
const lines = fs.readFileSync(0, "utf8").trim().split("\n");
(async () => { for (const l of lines) { const [name, file] = l.split("\t");
  await new Promise(r => { try { C.convertV2({ type: "string", data: fs.readFileSync(file, "utf8") }, {}, (e, res) => {
    if (!e && res.result) fs.writeFileSync("corpus/" + name.replace(/\//g, "__") + ".json", JSON.stringify(res.output[0].data)); r(); }); } catch (x) { r(); } });
} })();' "$work/node_modules" < specs.tsv

(find o2p/test/data pmc/test pmc/examples -name '*.json' -print0 | xargs -0 grep -l 'schema.getpostman.com'; ls pmc/examples/*.json) |
  LC_ALL=C sort -u > collections.list
node "$here/sdk.cjs" "$work/node_modules" "$work/pmc" < collections.list > "$out/sdk.jsonl"
ls corpus/*.json | LC_ALL=C sort | node "$here/sdk.cjs" "$work/node_modules" "$work/pmc" |
  node -e 'require("fs").readFileSync(0,"utf8").trim().split("\n").map(JSON.parse).filter(r => r.kind === "collection")
    .forEach(r => { delete r.input; delete r.output; console.log(JSON.stringify(r)); })' > "$out/sdk-corpus.jsonl"

cat > "$out/SOURCE" <<EOS
openapi-to-postmanv2 $OPENAPI_TO_POSTMAN_VERSION, postman-collection $(node -p "require('$work/node_modules/postman-collection/package.json').version"), postman-url-encoder $(node -p "require('$work/node_modules/postman-url-encoder/package.json').version"), Node.js $(node --version)
recorded by scripts/fixtures/postman/export.sh
EOS
echo "corpus: $work/corpus"
