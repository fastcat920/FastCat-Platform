#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_VERSION:?}" "${FCP_BUILD:?}"
source tools/native-version.sh
keys="${FCP_RELEASE_KEYS:-$HOME/.fastcat-releases}"
export FCP_SPARKLE_KEY_FILE="$keys/sparkle.seed"
FCP_UPDATE_PUBLIC_KEY=$(go run ./cmd/fcp-update-sign -public < "$keys/update.seed")
FCP_SPARKLE_PUBLIC_KEY=$(go run ./cmd/fcp-update-sign -public < "$FCP_SPARKLE_KEY_FILE")
export FCP_UPDATE_PUBLIC_KEY FCP_SPARKLE_PUBLIC_KEY
export FCP_MAC_APP="$PWD/build/Apple-macosx-system/Build/Products/Release/FastCatMac.app"
bash tools/sign-mac-local.sh
out=$(mktemp -d build/mac-release.XXXXXXXX)
dmg="$out/FastCat-$FCP_VERSION-${FCP_MAC_ARCH:-arm64}.dmg"
bash tools/package-mac-update.sh image "$dmg"
codesign -s "Developer ID Application: FastCat Digital Labs LLC (995AQ265K2)" --timestamp "$dmg"
echo "Submitting $dmg"
xcrun notarytool submit "$dmg" --keychain-profile "${MACOS_NOTARY_PROFILE:-fastcat-notary}" --wait --output-format json > "$out/notary.json"
[[ "$(plutil -extract status raw "$out/notary.json")" == Accepted ]] || {
 xcrun notarytool log "$(plutil -extract id raw "$out/notary.json")" --keychain-profile "${MACOS_NOTARY_PROFILE:-fastcat-notary}" > "$out/issues.json"
 exit 1
}
xcrun stapler staple "$dmg"
xcrun stapler validate "$dmg"
bash tools/package-mac-update.sh sign "$dmg" < "$keys/update.seed"
echo "$dmg"
