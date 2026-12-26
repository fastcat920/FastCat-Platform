#!/bin/bash
# Local operations acceptance, including the isolated provider and signed public origin.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?set local lab database}"
bash tools/phase4.sh
for name in StaffRoles ChatDesk TerminalSupport ResourceLifecycle AbandonedLease NoticeRecovery Publication FormalDownloads LegacyConversationHandoff ResourceBroker RefundAndReconcile ScopedCouponBatch; do
 test "$(grep -c -- "--- PASS: Test$name " build/control-validation.log)" -ge 2
done
go test -race -count=2 ./cmd/fcp-config ./internal/operations ./sdk/remote ./internal/staging ./sdk/terminal
go vet -tags web ./cmd/server ./cmd/edge ./cmd/experience
for arch in amd64 arm64;do
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -mod=readonly -trimpath -tags web -o "build/linux-$arch/" ./cmd/server ./cmd/worker ./cmd/edge
done
echo "Stage 5 local checks passed"
