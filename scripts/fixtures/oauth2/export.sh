#!/usr/bin/env bash
# Records oauth2-mock-server into testdata/oauth2/.
#
#   scripts/fixtures/oauth2/export.sh [work-dir]
#
# Clones the pinned oauth2-mock-server (scripts/fixtures/versions.sh), installs it with
# its lockfile and builds it, then runs scenarios against the server with a fixed clock
# and counter UUIDs (record.mjs): every request and response, tokens included. Also copies
# the upstream test keys. Needs git and Node.js (22). Recording takes a few seconds.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
src="$work/oauth2-mock-server"
if [ ! -d "$src/.git" ]; then
  git clone --quiet --depth 1 --branch "$OAUTH2_MOCK_SERVER_TAG" "$OAUTH2_MOCK_SERVER_REPO" "$src"
fi
(
  cd "$src"
  npm ci --silent
  npm run build --silent >/dev/null
)

mkdir -p "$repo/testdata/oauth2/keys"
cp "$src"/test/keys/test-*-key.json "$src"/test/keys/localhost-*.pem "$repo/testdata/oauth2/keys/"
node "$here/record.mjs" "$src" > "$repo/testdata/oauth2/exchanges.jsonl"

cat > "$repo/testdata/oauth2/SOURCE" <<EOS
oauth2-mock-server $OAUTH2_MOCK_SERVER_TAG $(git -C "$src" rev-parse HEAD)
jose $(node -p "require('$src/node_modules/jose/package.json').version"), basic-auth $(node -p "require('$src/node_modules/basic-auth/package.json').version"), Node.js $(node --version)
exchanges.jsonl recorded by scripts/fixtures/oauth2/export.sh; keys/ copied from test/keys
EOS
echo "fixtures written to testdata/oauth2 (work dir: $work)"
