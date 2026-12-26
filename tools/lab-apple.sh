#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
test -d build/Probe.xcframework && test -s "$1" || exit 1
cp "$1" labs/apple/endpoint.txt
xcodegen generate --spec labs/apple/project.yml
args=(-project labs/apple/FastCatLab.xcodeproj -scheme FastCatLab -configuration Debug -derivedDataPath "$PWD/build/DerivedData")
if [[ -n "${FCP_DEV_TEAM:-}" ]]; then
  args+=(-destination "generic/platform=iOS" "DEVELOPMENT_TEAM=$FCP_DEV_TEAM" -allowProvisioningUpdates)
else
  args+=(-destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO ONLY_ACTIVE_ARCH=YES ARCHS=arm64)
fi
xcodebuild "${args[@]}" build
