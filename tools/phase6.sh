#!/bin/bash
# Local gates only. A pass cannot authorize changes outside this environment.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?isolated local database required}"
bash tools/phase5.sh
test "$(grep -c -- '--- PASS: TestNamedManagerRecovery ' build/control-validation.log)" -ge 2
# Test real peak credit, bulk targeting and host routing separately from smoke checks.
go test -v -race -count=3 -timeout=120s -run '^TestPoolCapacityAndDrain$' ./sdk/terminal | tee build/peak-validation.log
test "$(grep -c -- '--- PASS: TestPoolCapacityAndDrain ' build/peak-validation.log)" -eq 3
go test -v -race -count=1 -timeout=120s -tags volume -run '^TestCampaignVolume$' ./internal/control | tee build/volume-validation.log
grep -q -- '--- PASS: TestCampaignVolume ' build/volume-validation.log
bash tools/test-tun.sh | tee build/tun-validation.log
test "$(grep -c -- '--- PASS: TestIsolatedLinuxAdapter ' build/tun-validation.log)" -eq 2
go vet -tags fcplab ./cmd/drill ./internal/rehearsal ./apps/desktop
go test -tags fcplab -count=1 ./cmd/drill
go test -race -v -count=1 -timeout=180s ./cmd/fcp-handoff ./internal/cutover ./internal/rehearsal >build/handoff-validation.log || { tail -25 build/handoff-validation.log; exit 1; }
for name in Commands SwitchGate SwitchExtensions OfflineChecks Rollback;do
 grep -F -- "--- PASS: Test$name " build/handoff-validation.log
done
if grep -q SKIP build/handoff-validation.log;then exit 1;fi
for arch in arm64 amd64;do
 CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -mod=readonly -o "build/linux-$arch/" ./cmd/fcp-handoff ./cmd/fcp-config
done
FCP_DRILL_ACCOUNTS="${FCP_DRILL_ACCOUNTS:-1000}" bash tools/test-restore.sh
bash tools/test-stack.sh
if [[ -n "${FCP_TEST_PRIOR_ROOT:-}" ]];then
 FCP_TEST_MOVE_DB=1 bash tools/test-prior.sh "$FCP_TEST_PRIOR_ROOT"
fi
echo 'Stage 6 local checks passed'
