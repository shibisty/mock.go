#!/usr/bin/env bash
# Runs google-auth-library (package.json here) through its sign-in flows against
# `mock google signin` and records each step and the requests it sent in
# testdata/google/signin.jsonl (signin.mjs).
#
#   scripts/fixtures/google/signin.sh [work-dir]
#
# testdata/google/openid-configuration.json is Google's
# https://accounts.google.com/.well-known/openid-configuration, read on 2026-12-02; this
# script does not fetch it (Google's hosts may be out of reach).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
cp "$here/package.json" "$work/"
(cd "$work" && npm install --silent --no-audit --no-fund)
(cd "$repo" && go build ${GOFLAGS_EXTRA:-} -o "$work/mock" ./cmd/mock)

port=4790
"$work/mock" google signin -p "$port" -v silent &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
for _ in $(seq 100); do (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break; sleep 0.1; done
node "$here/signin.mjs" "$work/node_modules" "http://127.0.0.1:$port" > "$repo/testdata/google/signin.jsonl"

sed -i '/^signin.jsonl /d' "$repo/testdata/google/SOURCE"
echo "signin.jsonl recorded by scripts/fixtures/google/signin.sh: google-auth-library $(node -p "require('$work/node_modules/google-auth-library/package.json').version") against mock google signin; openid-configuration.json: Google's, read 2026-12-02" >> "$repo/testdata/google/SOURCE"
node -e '
const lines = require("fs").readFileSync(process.argv[1], "utf8").trim().split("\n").map(JSON.parse).filter(l => l.step);
console.log(`${lines.filter(l => l.ok).length} of ${lines.length} google-auth-library steps passed`);
for (const l of lines.filter(l => !l.ok)) console.log("  failed:", l.step, l.error);
' "$repo/testdata/google/signin.jsonl"
