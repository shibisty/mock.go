#!/usr/bin/env bash
# Records APIs-guru's google-discovery-to-swagger on every Discovery document of
# google-api-go-client (testdata/google/discovery.jsonl: a sha256 per document, or its
# error) and on edge cases (testdata/google/discovery-cases.jsonl), then checks
# mock/google/discovery against both.
#
#   scripts/fixtures/google/discovery.sh [work-dir]
#
# Needs git, Node.js, npm and Go.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
conv="$work/google-discovery-to-swagger"
if [ ! -d "$conv" ]; then
  git clone -q https://github.com/APIs-guru/google-discovery-to-swagger.git "$conv"
fi
git -C "$conv" checkout -q "$GOOGLE_DISCOVERY_TO_SWAGGER_COMMIT"
(cd "$conv" && npm ci --silent --no-audit --no-fund --omit=dev)

docs="$work/google-api-go-client"
if [ ! -d "$docs" ]; then
  git clone -q --depth 1 --branch "$GOOGLE_API_GO_CLIENT_VERSION" --filter=blob:none --sparse \
    https://github.com/googleapis/google-api-go-client.git "$docs"
  git -C "$docs" sparse-checkout set --no-cone '/*/*/*-api.json' '/LICENSE'
fi

mkdir -p "$repo/testdata/google"
(cd "$docs" && LC_ALL=C node "$here/discovery.cjs" "$conv" $(LC_ALL=C ls */*/*-api.json)) > "$repo/testdata/google/discovery.jsonl"
node "$here/discovery-cases.cjs" "$conv" > "$repo/testdata/google/discovery-cases.jsonl"

sed -i '/^google-discovery-to-swagger \|^discovery.jsonl, /d' "$repo/testdata/google/SOURCE"
cat >> "$repo/testdata/google/SOURCE" <<EOS
google-discovery-to-swagger $(git -C "$conv" rev-parse --short HEAD) (master), lodash $(node -p "require('$conv/node_modules/lodash/package.json').version"), jsonpath $(node -p "require('$conv/node_modules/jsonpath/package.json').version"), mime-db $(node -p "require('$conv/node_modules/mime-db/package.json').version"), Node.js $(node --version) (ICU $(node -p process.versions.icu)); Discovery documents of google-api-go-client $GOOGLE_API_GO_CLIENT_VERSION
discovery.jsonl, discovery-cases.jsonl recorded by scripts/fixtures/google/discovery.sh
EOS

(cd "$repo" && GOOGLE_DISCOVERY_DIR="$docs" go test ${GOFLAGS_EXTRA:-} -count=1 -run 'TestCorpus|TestCases' -v ./google/discovery/ | grep -E 'documents|^(ok|FAIL|---)')
