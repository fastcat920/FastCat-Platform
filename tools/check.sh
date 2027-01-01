#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
python3 tools/design-system.py --check
go mod verify
go mod tidy -diff
go vet ./...
go test -race -count=1 -timeout=20m ./...
if go list -deps -mod=readonly ./... | grep -E 'github\.com/(fastcat920/|[Mm]eta[Cc]ubex/mihomo|xtls/xray-core|sagernet/sing-box)'; then
  echo "Legacy code dependency" >&2
  exit 1
fi
if grep -Eq '(^replace|=> )' go.mod; then echo 'Local module replacement detected' >&2; exit 1; fi
if [[ -n "$(gofmt -l api cmd internal network sdk apps/desktop)" ]]; then echo "Run gofmt" >&2; exit 1; fi
go build -mod=readonly -trimpath ./...
