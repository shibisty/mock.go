#!/usr/bin/env bash
# Calls every method of every API of the Google preset through Google's own Node.js client
# (googleapis-common, from package.json here) against `mock google <api>`, and records
# the requests and answers in testdata/google/api-calls.jsonl.
#
#   scripts/fixtures/google/apis.sh [work-dir]
#
# Needs Go, Node.js and npm.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"

work="${1:-$(mktemp -d)}"
mkdir -p "$work/docs"
cp "$here/package.json" "$work/"
(cd "$work" && npm install --silent --no-audit --no-fund)
(cd "$repo" && go build ${GOFLAGS_EXTRA:-} -o "$work/mock" ./cmd/mock)

out="$repo/testdata/google/api-calls.jsonl"
: > "$out"
port=4710
for api in $("$work/mock" google --help 2>&1 | sed -n 's/.*one of: \([^;]*\);.*/\1/p' | tr -d ','); do
  name="${api%%:*}"; version="${api##*:}"
  gzip -dc "$repo/presets/google/discovery/$name.$version.json.gz" > "$work/docs/$api.json"
  "$work/mock" google -p "$port" -v silent "$api" &
  pid=$!
  for _ in $(seq 100); do (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break; sleep 0.1; done
  node "$here/clients-api.mjs" "$work/node_modules" "$work/docs/$api.json" "http://127.0.0.1:$port" >> "$out"
  kill "$pid"; wait "$pid" 2>/dev/null || true
  port=$((port + 1))
done
sed -i '/^api-calls.jsonl /d' "$repo/testdata/google/SOURCE"
echo "api-calls.jsonl recorded by scripts/fixtures/google/apis.sh: googleapis-common $(node -p "require('$work/node_modules/googleapis-common/package.json').version") against mock google" >> "$repo/testdata/google/SOURCE"
node -e '
const lines = require("fs").readFileSync(process.argv[1], "utf8").trim().split("\n").map(JSON.parse);
const ok = lines.filter(l => l.ok).length;
console.log(`${ok} of ${lines.length} methods answered through googleapis-common`);
for (const l of lines.filter(l => !l.ok)) console.log("  not ok:", l.method, l.status, l.error);
' "$out"
