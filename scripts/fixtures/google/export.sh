#!/usr/bin/env bash
# Records how Google's Node.js client libraries read mock/google's errors into
# testdata/google/clients.jsonl, the Discovery → OpenAPI converter's results
# (discovery.sh), and Google's client calling every method of the Google preset
# (apis.sh), and google-auth-library's sign-in flows against Google sign-in (signin.sh).
#
#   scripts/fixtures/google/export.sh [work-dir]
#
# Installs the pinned google-gax and googleapis-common (package.json here), writes the
# error responses of mock/google's cases (go test -run TestWriteClientCases) and records,
# for each, google-gax's parseHttpError and the error googleapis-common throws (record.mjs).
# Needs Go, Node.js (22) and npm.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
cp "$here/package.json" "$here/record.mjs" "$work/"
(cd "$work" && npm install --silent --no-audit --no-fund)

(cd "$repo" && MOCK_GOOGLE_CASES="$work/cases.jsonl" go test ${GOFLAGS_EXTRA:-} -count=1 -run '^TestWriteClientCases$' ./google/ >/dev/null)
mkdir -p "$repo/testdata/google"
node "$work/record.mjs" "$work/cases.jsonl" > "$repo/testdata/google/clients.jsonl"

cat > "$repo/testdata/google/SOURCE" <<EOS
google-gax $(node -p "require('$work/node_modules/google-gax/package.json').version"), googleapis-common $(node -p "require('$work/node_modules/googleapis-common/package.json').version"), gaxios $(node -p "require('$work/node_modules/gaxios/package.json').version"), proto3-json-serializer $(node -p "require('$work/node_modules/proto3-json-serializer/package.json').version"), Node.js $(node --version)
clients.jsonl recorded by scripts/fixtures/google/export.sh
EOS
GOFLAGS_EXTRA="${GOFLAGS_EXTRA:-}" bash "$here/discovery.sh" "$work/discovery"
GOFLAGS_EXTRA="${GOFLAGS_EXTRA:-}" bash "$here/apis.sh" "$work/apis"
GOFLAGS_EXTRA="${GOFLAGS_EXTRA:-}" bash "$here/signin.sh" "$work/signin"
echo "fixtures written to testdata/google (work dir: $work)"
