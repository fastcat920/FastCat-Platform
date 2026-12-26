#!/bin/bash
# Automated local checks. Device installation and upgrades also need the
# equipment and dedicated runners described in docs/phase-4.md.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?use the local fcp_lab database}"
bash tools/phase3.sh
for name in StoreLifecycle Website WebAndQR DeploymentReview LineBilling RecoverAndChange MemberLifecycle PathBindingRevision MemberRegistration;do
 grep -q -- "--- PASS: Test$name " build/control-validation.log
done
bash tools/test-desktops.sh
bash tools/test-web.sh
bash tools/test-machines.sh
go test -tags web -count=1 ./apps/web ./cmd/server
echo 'Stage 4 local checks passed'
