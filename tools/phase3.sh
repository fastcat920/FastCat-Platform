#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?use the local fcp_lab database}"
bash tools/phase2.sh
bash tools/test-network-stages.sh --verify-log build/control-validation.log
for name in Enrollment ManagedPaths MachineIsolation ActiveEntranceRecovery AutoRecoveryRace RouteArchive MachineArchive OperationalHosts; do
  grep -q -- "--- PASS: Test$name " build/control-validation.log
done
go test -race -count=3 -timeout=120s ./network/... ./internal/install ./internal/racing ./internal/maintenance
for arch in arm64 amd64; do
 CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -mod=readonly -o "build/linux-$arch/" ./cmd/fastcat
done
bash tools/test-node-ports.sh
bash tools/test-node-package.sh
bash tools/linux-lab.sh
if [[ ${FCP_VERIFY_MANAGED_INSTALL:-0} == 1 ]]; then
  bash tools/test-managed-linux.sh
fi
echo 'Stage 3 local checks passed'
