#!/usr/bin/env bash
# Records @msw/data into testdata/data/.
#
#   scripts/fixtures/data/export.sh [work-dir]
#
# Clones the pinned @msw/data (scripts/fixtures/versions.sh), installs it with its
# lockfile and builds it, then records: mutative's patches for random draft changes
# (mutative.mjs), random collection scenarios with their results, errors, hook events and
# records (collections.mjs), and V8's sort order with @msw/data's comparator (sort.mjs).
# Needs git, Node.js (22) and pnpm (corepack). Recording takes a few seconds.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
if [ ! -d "$work/data/.git" ]; then
  git clone --quiet --depth 1 --branch "$MSW_DATA_TAG" "$MSW_DATA_REPO" "$work/data"
fi
(
  cd "$work/data"
  pnpm install --frozen-lockfile --silent
  pnpm build >/dev/null
)

mkdir -p "$repo/testdata/data"
node "$here/mutative.mjs" "$work/data" > "$repo/testdata/data/mutative.jsonl"
# Schema validation errors are logged by @msw/data: they are not part of the records.
node "$here/collections.mjs" "$work/data" 2>/dev/null > "$repo/testdata/data/collections.jsonl"
node "$here/sort.mjs" > "$repo/testdata/data/sort.jsonl"

cat > "$repo/testdata/data/SOURCE" <<EOS
@msw/data $MSW_DATA_TAG $(git -C "$work/data" rev-parse HEAD)
mutative $(node -p "require('$work/data/node_modules/mutative/package.json').version"), zod $(node -p "require('$work/data/node_modules/zod/package.json').version"), Node.js $(node --version)
mutative.jsonl, collections.jsonl and sort.jsonl recorded by scripts/fixtures/data/export.sh
EOS
echo "fixtures written to testdata/data (work dir: $work)"
