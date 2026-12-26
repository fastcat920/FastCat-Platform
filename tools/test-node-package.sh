#!/bin/bash
# Local disposable release keys and zero external deployment targets.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
tmp=$(mktemp -d "$PWD/build/lab-package.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
openssl rand -hex 32 >"$tmp/key"
FCP_NODE_SEED="$tmp/key" bash tools/package-node.sh 0.2.0 7 "$tmp/dist"
if grep -Eq '@[A-Z0-9]+@' "$tmp/dist/install.sh";then echo 'Incomplete install template' >&2;exit 1;fi
bash -n "$tmp/dist/install.sh"
FCP_LAB_PACKAGE="$tmp/dist" go test -count=1 -tags packaged -run '^TestNodePackage$' -v ./cmd/server
