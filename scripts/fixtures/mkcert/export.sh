#!/usr/bin/env bash
# Records mkcert's behaviour in the scenarios of testdata/mkcert/scenarios.json into
# testdata/mkcert/mkcert.jsonl, for TestMkcertRecordings (cmd/mock): output, exit codes, the
# files written and what the certificates in them say.
#
#   scripts/fixtures/mkcert/export.sh [work-dir]
#
# Builds mkcert at MKCERT_VERSION from its repository and certinfo from this one. Needs Go,
# git, python3, bash and openssl (for the CSR scenarios).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../.." && pwd)"
. "$repo/scripts/fixtures/versions.sh"

work="${1:-$(mktemp -d)}"
mkdir -p "$work"
if [ ! -d "$work/mkcert" ]; then
	git clone --quiet --depth 1 --branch "$MKCERT_VERSION" https://github.com/FiloSottile/mkcert "$work/mkcert"
fi
MKCERT="${MKCERT:-}"
if [ -z "$MKCERT" ]; then
	(cd "$work/mkcert" && GOFLAGS=-mod=mod go build -o "$work/mkcert-bin" .)
	MKCERT="$work/mkcert-bin"
fi
(cd "$repo" && go build ${GOFLAGS_EXTRA:-} -o "$work/certinfo" ./scripts/fixtures/mkcert/certinfo)

python3 "$here/record.py" "$MKCERT" -- "$work/certinfo" "$repo/testdata/mkcert/scenarios.json" "$repo/testdata/mkcert/mkcert.jsonl"
cat > "$repo/testdata/mkcert/SOURCE" <<EOS
mkcert $MKCERT_VERSION ($(cd "$work/mkcert" && git rev-parse --short HEAD)), $(go version | cut -d' ' -f3), OpenSSL $(openssl version | cut -d' ' -f2)
mkcert.jsonl recorded by scripts/fixtures/mkcert/export.sh
EOS
echo "fixtures written to testdata/mkcert (work dir: $work)"
