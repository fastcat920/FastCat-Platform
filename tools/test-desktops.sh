#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?supply the local lab database}"
mkdir -p build
go test -v -count=1 -race ./sdk/remote ./sdk/client ./sdk/terminal ./internal/sysproxy ./internal/desktopupdate ./internal/staging ./cmd/fcp-update-sign ./apps/desktop >build/native-validation.log
for t in DesktopResumeWithNewGrant DesktopCheckScheduleAndTrust InstallIntent NativeDesktop FocusCoalesces NetworkSync RepairSelection RecoveryBounds ProxyAndUsage PoolCapacityAndDrain ServiceChecks ActiveAPIChange OneDocumentAllHosts SingleFileSixPlatforms Mirrors ColdStartRotation NearExpiryRefresh TunnelSharesVerifiedCache; do
 grep -q -- "--- PASS: Test$t " build/native-validation.log
done
for arch in arm64 amd64; do
 for os in windows linux; do
   dir="build/desktop-checks/$os-$arch"
   mkdir -p "$dir"
   CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go vet ./apps/desktop ./internal/desktopupdate
   CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -mod=readonly -o "$dir/" ./apps/desktop
   echo "PASS native $os-$arch build"
 done
done
bash tools/test-native-linux.sh
bash tools/test-desktop-updater.sh
if [[ "${FCP_TEST_APPIMAGE:-0}" == 1 ]];then bash tools/test-linux-upgrade.sh;fi
