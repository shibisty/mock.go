#!/usr/bin/env bash
# Records Prism's test harness into testdata/prism/.
#
#   scripts/fixtures/prism/export.sh [work-dir]
#
# Clones the pinned Prism (scripts/fixtures/versions.sh), builds it, copies the harness spec
# files to testdata/prism/harness/ and records Prism's real answer to each one
# (record.mjs, then finalize.mjs); does the same for mock.go's own cases in specs/
# (extra.jsonl), records Prism's schema validation on the cases of ajv.mjs, its static
# sampler (sampler.mjs) and json-schema-faker as Prism runs it (jsf.mjs, with the schemas
# of json-schema-faker's own test suite).
# Needs git, Node.js and npm. Takes a few minutes.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
if [ ! -d "$work/prism/.git" ]; then
  git clone --quiet --depth 1 --branch "$PRISM_TAG" "$PRISM_REPO" "$work/prism"
fi
(
  cd "$work/prism"
  npm ci --no-audit --no-fund --silent
  npm run build --silent >/dev/null
)

rm -rf "$repo/testdata/prism/harness"
mkdir -p "$repo/testdata/prism"
cp -r "$work/prism/test-harness/specs" "$repo/testdata/prism/harness"

node "$here/record.mjs" "$work/prism" "$work/prism-raw.jsonl" "${JOBS:-8}"
node "$here/finalize.mjs" "$work/prism-raw.jsonl" "$repo/testdata/prism/recorded.jsonl"
node "$here/record.mjs" "$work/prism" "$work/prism-extra-raw.jsonl" "${JOBS:-8}" "$here/specs"
node "$here/finalize.mjs" "$work/prism-extra-raw.jsonl" "$repo/testdata/prism/extra.jsonl"
node "$here/ajv.mjs" "$work/prism" > "$repo/testdata/prism/ajv.jsonl"
node "$here/sampler.mjs" "$work/prism" > "$repo/testdata/prism/sampler.jsonl"
if [ ! -d "$work/json-schema-faker/.git" ]; then
  git clone --quiet --depth 1 --branch "$JSF_TAG" "$JSF_REPO" "$work/json-schema-faker"
fi
# Dates without a zone are local time: record in UTC, as the port reads them.
TZ=UTC node "$here/jsf.mjs" "$work/prism" "$work/json-schema-faker" > "$repo/testdata/prism/jsf.jsonl"

cat > "$repo/testdata/prism/SOURCE" <<EOF
prism $PRISM_TAG $(git -C "$work/prism" rev-parse HEAD)
harness/ is a copy of test-harness/specs (Apache-2.0, see NOTICE)
json-schema-faker $JSF_TAG $(git -C "$work/json-schema-faker" rev-parse HEAD)
recorded.jsonl, extra.jsonl, ajv.jsonl, sampler.jsonl and jsf.jsonl recorded by scripts/fixtures/prism/export.sh
EOF
echo "fixtures written to testdata/prism (work dir: $work)"
