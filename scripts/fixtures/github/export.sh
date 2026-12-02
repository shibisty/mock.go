#!/usr/bin/env bash
# Records @octokit/fixtures-server's answers into testdata/github/ and copies the
# scenarios of @octokit/fixtures into presets/github/scenarios.
#
#   scripts/fixtures/github/export.sh [work-dir]
#
# Installs the pinned @octokit/fixtures-server from npm (with the @octokit/fixtures it
# pins), then plays every scenario and the server's error cases against it (record.mjs,
# NODE_ENV=production as a deployed server runs). Needs Node.js and npm.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
(cd "$work" && [ -f package.json ] || npm init -y >/dev/null)
(cd "$work" && npm install --silent --no-audit --no-fund "@octokit/fixtures-server@$OCTOKIT_FIXTURES_SERVER_VERSION")

scenarios="$work/node_modules/@octokit/fixtures/scenarios/api.github.com"
rm -rf "$repo/presets/github/scenarios"
mkdir -p "$repo/presets/github/scenarios"
for d in "$scenarios"/*/; do
  cp "$d/normalized-fixture.json" "$repo/presets/github/scenarios/$(basename "$d").json"
done

mkdir -p "$repo/testdata/github"
NODE_ENV=production node "$here/record.mjs" "$work/node_modules" 2>/dev/null > "$repo/testdata/github/exchanges.jsonl"
cat > "$repo/testdata/github/SOURCE" <<EOS
@octokit/fixtures-server $(node -p "require('$work/node_modules/@octokit/fixtures-server/package.json').version"), @octokit/fixtures $(node -p "require('$work/node_modules/@octokit/fixtures/package.json').version"), nock $(node -p "require('$work/node_modules/nock/package.json').version"), express $(node -p "require('$work/node_modules/express/package.json').version"), Node.js $(node --version)
exchanges.jsonl recorded by scripts/fixtures/github/export.sh
EOS
echo "$(wc -l < "$repo/testdata/github/exchanges.jsonl") exchanges"
