#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?use the local fcp_lab database}"
mkdir -p build
bash tools/check.sh
# These four checks require isolated legacy fixtures and run in tests/migration/lab.sh.
go test -v -race -skip '^TestFCBoard(PHPReference|LegacySubscription|RealNode|HandoffRestore)$' -count=2 -timeout=30m ./internal/control | tee build/control-validation.log
if grep -q 'SKIP' build/control-validation.log; then echo 'Integration tests skipped' >&2; exit 1; fi
for name in RegistrationRace Authz TwoDevices DisconnectedExpiry SpoolAndPeriod QuotaAndRevocation ProofBindsBodyAndPath; do
  grep -q -- "--- PASS: Test$name " build/control-validation.log
done
for arch in arm64 amd64; do
  mkdir -p "build/linux-$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -mod=readonly -o "build/linux-$arch/" ./cmd/server ./cmd/agent
done
