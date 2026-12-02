#!/usr/bin/env bash
# Records stripe-mock's answers to stripe-python's test suite into testdata/stripe/.
#
#   scripts/fixtures/stripe/export.sh [work-dir]
#
# Builds the pinned stripe-mock (its dependencies are vendored), clones the stripe-python
# release of the same API version, and runs its test suite (pytest) against stripe-mock
# through a recording proxy (record.mjs). The exchanges are deduplicated and sorted.
# Needs git, Go, Node.js and Python 3 with venv; pip installs stripe-python's test
# dependencies.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$here/../versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
[ -d "$work/stripe-mock/.git" ] || git clone --quiet --depth 1 --branch "$STRIPE_MOCK_TAG" "$STRIPE_MOCK_REPO" "$work/stripe-mock"
[ -d "$work/stripe-python/.git" ] || git clone --quiet --depth 1 --branch "$STRIPE_PYTHON_TAG" "$STRIPE_PYTHON_REPO" "$work/stripe-python"
(cd "$work/stripe-mock" && go build -mod=vendor -o "$work/stripe-mock-bin" .)
python3 -m venv "$work/venv"
"$work/venv/bin/pip" install -q -r "$work/stripe-python/deps/test-requirements.txt" -e "$work/stripe-python"

port_mock=12411 port_proxy=12412
"$work/stripe-mock-bin" -http-port "$port_mock" > "$work/stripe-mock.log" 2>&1 &
mock_pid=$!
rm -f "$work/exchanges.jsonl"
node "$here/record.mjs" "$port_proxy" "$port_mock" "$work/exchanges.jsonl" 2> "$work/proxy.log" &
proxy_pid=$!
trap 'kill $mock_pid $proxy_pid 2>/dev/null || true' EXIT
sleep 2
# The two live HTTPS tests need the internet; their requests do not reach stripe-mock.
(cd "$work/stripe-python" && STRIPE_MOCK_PORT=$port_proxy "$work/venv/bin/python" -m pytest -q -n 4 -p no:cacheprovider) | tail -n 3 || true

mkdir -p "$repo/testdata/stripe"
python3 - "$work/exchanges.jsonl" "$repo/testdata/stripe/exchanges.jsonl" <<'PY'
import json, sys
seen = {}
for line in open(sys.argv[1]):
    r = json.loads(line)
    k = json.dumps(r['request'], sort_keys=True)
    seen.setdefault(k, line)
with open(sys.argv[2], 'w') as out:
    for k in sorted(seen):
        out.write(seen[k])
print(len(seen), 'exchanges')
PY
cat > "$repo/testdata/stripe/SOURCE" <<EOS
stripe-mock $STRIPE_MOCK_TAG $(git -C "$work/stripe-mock" rev-parse HEAD)
stripe-python $STRIPE_PYTHON_TAG $(git -C "$work/stripe-python" rev-parse HEAD), API version $(sed -n 's/.*CURRENT = "\(.*\)"/\1/p' "$work/stripe-python/stripe/_api_version.py"), Python $("$work/venv/bin/python" --version | cut -d' ' -f2), Node.js $(node --version)
exchanges.jsonl recorded by scripts/fixtures/stripe/export.sh
EOS
