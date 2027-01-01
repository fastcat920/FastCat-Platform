#!/bin/bash
# Create an offline disk image and, separately, sign the *final* bytes
# after any platform signing, notarization and stapling steps.
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
: "${FCP_UPDATE_PUBLIC_KEY:?set the client update public key}"
: "${FCP_SPARKLE_PUBLIC_KEY:?set the Sparkle public key}"
[[ "$FCP_SPARKLE_PUBLIC_KEY" != "$FCP_UPDATE_PUBLIC_KEY" ]] || exit 2
arch="${FCP_MAC_ARCH:-arm64}"
case "$arch" in amd64) slice=x86_64; arch=x64;;arm64) slice=arm64;;*) exit 2;;esac
app="${FCP_MAC_APP:-build/Apple-macosx/Build/Products/Release/FastCatMac.app}"
plist="$app/Contents/Info.plist"
field() { /usr/libexec/PlistBuddy -c "Print :$1" "$plist"; }
[[ "$(field CFBundleIdentifier)" == com.fastcat.app && "$(field SUPublicEDKey)" == "$FCP_SPARKLE_PUBLIC_KEY" &&
   "$(field CFBundleVersion)" == "$FCP_BUILD" && "$(field CFBundleShortVersionString)" == "$FCP_VERSION" &&
   "$(field SUVerifyUpdateBeforeExtraction)" == true ]] || { echo 'Wrong direct Mac build, version or Sparkle identity' >&2; exit 2; }
lipo -verify_arch "$slice" "$app/Contents/MacOS/FastCatMac"
test -d "$app/Contents/Frameworks/Sparkle.framework"
codesign --verify --deep --strict "$app"
dmg=${2:?provide the .dmg file}
[[ "$dmg" == *.dmg && ! -L "$dmg" && ! -e "$dmg.fcp.json" ]] || exit 2
case "$1" in
 image)
  [[ ! -e "$dmg" ]] || exit 2
  work=$(mktemp -d build/mac-image-XXXXXX)
  trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$work"' EXIT
  ditto "$app" "$work/FastCatMac.app"
  ln -s /Applications "$work/Applications"
  hdiutil create -fs HFS+ -format UDZO -volname FastCat -srcfolder "$work" "$dmg"
  ;;
 sign)
  : "${FCP_SPARKLE_KEY_FILE:?path to a private Sparkle signing key}"
  [[ -f "$dmg" && -s "$dmg" ]] || exit 2
  hdiutil verify "$dmg" >/dev/null
  bash tools/sparkle.sh
  actual=$(go run ./cmd/fcp-update-sign -public <"$FCP_SPARKLE_KEY_FILE")
  [[ "$actual" == "$FCP_SPARKLE_PUBLIC_KEY" ]] || { echo 'Incorrect Sparkle signing key' >&2;exit 1; }
  signature=$(build/sparkle/bin/sign_update --ed-key-file "$FCP_SPARKLE_KEY_FILE" -p "$dmg")
  build/sparkle/bin/sign_update --verify --ed-key-file "$FCP_SPARKLE_KEY_FILE" "$dmg" "$signature"
  minimum=$(field LSMinimumSystemVersion)
  extension="$app/Contents/Library/SystemExtensions/com.fastcat.app.PacketTunnel.systemextension"
  if [[ -d "$extension" ]]; then
    [[ "$minimum" == "$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$extension/Contents/Info.plist")" ]] || exit 2
  fi
  go run ./cmd/fcp-update-sign -platform macos -format dmg -arch "$arch" -file "$dmg" -version "$FCP_VERSION" -build "$FCP_BUILD" -os "$minimum" -sparkle "$signature"
  ;;
 *) echo 'Use image or sign' >&2; exit 2;;
esac
