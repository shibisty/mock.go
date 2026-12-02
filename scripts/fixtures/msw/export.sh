#!/usr/bin/env bash
# Records MSW and @msw/url behaviour into testdata/msw/.
#
#   scripts/fixtures/msw/export.sh [work-dir]
#
# Clones the pinned versions (scripts/fixtures/versions.sh), runs their own test suites with
# a recorder attached (record.setup.ts, url-record.setup.ts) and finalizes the records.
# Needs git, Node.js >= 22.12 and pnpm. Takes a few minutes.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
raw="$work/raw"
rm -rf "$raw" # recorders append
mkdir -p "$raw"
export VITE_CONFIG_NATIVE_IGNORE_WARNING=true

clone() { # url tag dir
  if [ ! -d "$3/.git" ]; then
    git clone --quiet --depth 1 --branch "$2" "$1" "$3"
  fi
}

record_config() { # dir
  cat > "$1/vitest.record.config.ts" <<'EOF'
import { mergeConfig } from 'vitest/config'
import base from './vitest.config.ts'

export default mergeConfig(base, {
  test: { setupFiles: ['./.mockgo/record.setup.ts'] },
})
EOF
}

# --- @msw/url -------------------------------------------------------------------------
clone "$MSW_URL_REPO" "$MSW_URL_TAG" "$work/msw-url"
(
  cd "$work/msw-url"
  pnpm install --frozen-lockfile --silent
  mkdir -p .mockgo
  cp "$here/../shared/encode.ts" .mockgo/encode.ts
  cp "$here/url-record.setup.ts" .mockgo/record.setup.ts
  record_config .
  MOCKGO_OUT="$raw" npx vitest run -c vitest.record.config.ts \
    --reporter=default --reporter=json --outputFile.json="$raw/url-report.json" || true
)

# --- msw ------------------------------------------------------------------------------
clone "$MSW_REPO" "$MSW_TAG" "$work/msw"
(
  cd "$work/msw"
  pnpm install --frozen-lockfile --silent
  pnpm build >/dev/null
  mkdir -p .mockgo
  cp "$here/../shared/encode.ts" .mockgo/encode.ts
  cp "$here/record.setup.ts" .mockgo/record.setup.ts
  record_config .
  # Tests that need the internet fail offline; their records are dropped by finalize.mjs.
  MSW_ROOT="$PWD" MOCKGO_OUT="$raw" npx vitest run -c vitest.record.config.ts \
    --project=unit --project=node \
    --reporter=default --reporter=json --outputFile.json="$raw/msw-report.json" || true
)

node "$here/finalize.mjs" "$raw" "$repo/testdata/msw" "$raw/url-report.json" "$raw/msw-report.json"

# The GraphQL parser (internal/graphql) against the graphql-js version msw resolves.
GRAPHQL_MODULE="$(cd "$work/msw" && node -p "require('path').dirname(require.resolve('graphql'))")" \
  node "$here/../js/graphql.mjs" > "$repo/internal/graphql/testdata/parse.json"

cat > "$repo/testdata/msw/SOURCE" <<EOF
msw $MSW_TAG $(git -C "$work/msw" rev-parse HEAD)
@msw/url $MSW_URL_TAG $(git -C "$work/msw-url" rev-parse HEAD)
recorded by scripts/fixtures/msw/export.sh
EOF
echo "fixtures written to testdata/msw (work dir: $work)"
