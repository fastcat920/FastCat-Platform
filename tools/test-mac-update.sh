#!/bin/bash
# Local packaging check. No Keychain, distribution certificate, upload or real install.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
dir=$(mktemp -d "$PWD/build/mac-update-lab-XXXXXX")
trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$dir"' EXIT
export FCP_LAB_DIR="$dir" FCP_MODE=Debug FCP_VERSION=0.2.0 FCP_BUILD=42 FCP_MAC_ARCH=arm64
unset FCP_DEV_TEAM FCP_MAC_TUNNEL FCP_PUSH FCP_SIGN_APP FCP_DESK
if [[ -s apps/apple/client.json ]];then
 cp apps/apple/client.json "$dir/client.json"
else
 cp deploy/oss/ci-bootstrap.json "$dir/client.json"
fi
export FCP_UPDATE_PUBLIC_KEY=$(go run ./cmd/fcp-update-sign -generate "$dir/seed")
export FCP_SPARKLE_PUBLIC_KEY=$(go run ./cmd/fcp-update-sign -generate "$dir/sparkle")
export FCP_SPARKLE_KEY_FILE="$dir/sparkle"
bash tools/apple.sh macosx >"$dir/build.log" 2>&1 || { grep -E 'error:|failed|invalid' "$dir/build.log" |tail -10;exit 1; }
export FCP_MAC_APP="$dir/FastCatMac.app"
ditto build/Apple-macosx/Build/Products/Debug/FastCatMac.app "$FCP_MAC_APP"
codesign --force --sign - --deep "$FCP_MAC_APP"
bash tools/package-mac-update.sh image "$dir/FastCat.dmg"
bash tools/package-mac-update.sh sign "$dir/FastCat.dmg" < "$dir/seed"
test -s "$dir/FastCat.dmg.fcp.json"
echo "PASS Mac test DMG, Sparkle EdDSA verification and independent release signature"
