#!/usr/bin/env bash
# Records Prism's answers to openai-python's test suite into testdata/openai/, and copies
# the specification the OpenAI preset bundles.
#
#   scripts/fixtures/openai/export.sh [work-dir]
#
# Clones the pinned openai-python, installs @stoplight/prism-cli, runs `prism mock` on
# api_reference/openapi.transformed.yml and the API tests of openai-python
# (tests/api_resources) against it through a recording proxy (record.mjs). The exchanges
# are deduplicated and sorted. Needs git, Node.js, npm and Python 3 with venv.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
[ -d "$work/openai-python/.git" ] || git clone --quiet --depth 1 --branch "$OPENAI_PYTHON_TAG" "$OPENAI_PYTHON_REPO" "$work/openai-python"
spec="$work/openai-python/api_reference/openapi.transformed.yml"
gzip -9 -n -c "$spec" > "$repo/presets/openai/openapi.yml.gz"

(cd "$work" && [ -f package.json ] || npm init -y >/dev/null) && (cd "$work" && npm install --silent --no-audit --no-fund "@stoplight/prism-cli@$PRISM_CLI_VERSION")
python3 -m venv "$work/venv"
"$work/venv/bin/pip" install -q -e "$work/openai-python[aiohttp]" pytest pytest-asyncio pytest-xdist respx dirty-equals inline-snapshot time-machine nest_asyncio rich trio Pillow

port_prism=4511 port_proxy=4512
"$work/node_modules/.bin/prism" mock -h 127.0.0.1 -p "$port_prism" "$spec" > "$work/prism.log" 2>&1 &
prism_pid=$!
rm -f "$work/exchanges.jsonl"
node "$here/record.mjs" "$port_proxy" "$port_prism" "$work/exchanges.jsonl" 2> "$work/proxy.log" &
proxy_pid=$!
trap 'kill $prism_pid $proxy_pid 2>/dev/null || true' EXIT
until grep -q "Prism is listening" "$work/prism.log"; do sleep 1; done
# Tests written for Steady (OpenAI's own mock server) fail against Prism; their requests
# are recorded all the same.
(cd "$work/openai-python" && TEST_API_BASE_URL="http://127.0.0.1:$port_proxy" "$work/venv/bin/python" -m pytest -q -n 4 -p no:cacheprovider tests/api_resources) | tail -n 1 || true

mkdir -p "$repo/testdata/openai"
python3 - "$work/exchanges.jsonl" "$repo/testdata/openai/exchanges.jsonl" <<'PY'
import json, sys
seen = {}
for line in open(sys.argv[1]):
    r = json.loads(line)
    seen.setdefault(json.dumps(r['request'], sort_keys=True), line)
with open(sys.argv[2], 'w') as out:
    for k in sorted(seen):
        out.write(seen[k])
print(len(seen), 'exchanges')
PY
cat > "$repo/testdata/openai/SOURCE" <<EOS
openai-python $OPENAI_PYTHON_TAG $(git -C "$work/openai-python" rev-parse HEAD) (api_reference/openapi.transformed.yml, md5 $(md5sum "$spec" | cut -d' ' -f1))
@stoplight/prism-cli $PRISM_CLI_VERSION, Python $("$work/venv/bin/python" --version | cut -d' ' -f2), Node.js $(node --version)
exchanges.jsonl recorded by scripts/fixtures/openai/export.sh
EOS
