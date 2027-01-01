#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_VERSION:?}" "${FCP_BUILD:?}"
source tools/native-version.sh
export FCP_MODE=Release FCP_MAC_SYSTEM=1 FCP_PUSH=1 FCP_MAC_TUNNEL=0
export FCP_DEV_TEAM=995AQ265K2
export FCP_SIGN_APP="Developer ID Application: FastCat Digital Labs LLC ($FCP_DEV_TEAM)"
export FCP_OSS_BOOTSTRAP="${FCP_OSS_BOOTSTRAP:-$HOME/.fastcat-platform/discovery-prod-v2/bootstrap.json}"
profiles="${FCP_PROFILE_DIR:-$HOME/Documents/APPLE}"
install_profile() {
 local src="$profiles/$1.provisionprofile" dest="$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles" uuid
 uuid=$(security cms -D -i "$src" | plutil -extract UUID raw -) || return 1
 [[ "$uuid" =~ ^[a-fA-F0-9-]{36}$ ]] || return 1
 mkdir -p "$dest" || return 1
 if [[ -e "$dest/$uuid.provisionprofile" ]]; then
  cmp "$src" "$dest/$uuid.provisionprofile" || return 1
 else
  install -m 600 "$src" "$dest/$uuid.provisionprofile" || return 1
 fi
 echo "$uuid"
}
FCP_HOST_PROFILE=$(install_profile FastCat_macOS_Developer_ID)
FCP_TUNNEL_PROFILE=$(install_profile FastCat_macOS_Packet_Tunnel_Developer_ID)
export FCP_HOST_PROFILE FCP_TUNNEL_PROFILE
app="$PWD/build/Apple-macosx-system/Build/Products/Release/FastCatMac.app"
bash tools/apple.sh macosx
framework="$app/Contents/Frameworks/Sparkle.framework"
if [[ -n "${FCP_SPARKLE_PUBLIC_KEY:-}" ]]; then
 base="$framework/Versions/Current"
 for part in "$base"/XPCServices/*.xpc "$base/Updater.app" "$base/Autoupdate" "$framework" "$app"; do
  codesign --force --sign "$FCP_SIGN_APP" --timestamp --options runtime --preserve-metadata=identifier,entitlements "$part"
 done
fi
codesign --verify --deep --strict "$app"
ext="$app/Contents/Library/SystemExtensions/com.fastcat.app.PacketTunnel.systemextension"
codesign --verify --strict "$ext"
for item in "$ext" "$app"; do
 ent=$(codesign -d --entitlements - "$item")
 grep -Fq group.com.fastcat.app <<< "$ent"
 grep -Fq packet-tunnel-provider-systemextension <<< "$ent"
 if grep -q get-task-allow <<< "$ent"; then exit 1; fi
 codesign -dv --verbose=4 "$item" 2>&1 | grep '^Timestamp='
done
grep -q com.apple.developer.system-extension.install <<< "$ent"
grep -q production <<< "$ent"
