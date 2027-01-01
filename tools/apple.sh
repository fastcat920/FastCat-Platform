#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
sdk=${1:-iphonesimulator}
config=${FCP_MODE:-Debug}
derived="$PWD/build/Apple-$sdk"
# Only the local verification command can make an unsigned Release compile.
# Keep it separate from both installable builds and the simulator test app.
check=0
if [[ ${2:-} == --check-release && $# == 2 ]];then
  [[ "$sdk" != *simulator && -z "${FCP_LAB_DIR:-}" && -z "${FCP_DEV_TEAM:-}" && -z "${FCP_SIGN_APP:-}" ]] || exit 2
  check=1
  config=Release
  derived="$PWD/build/check-Apple-$sdk"
elif (( $# > 1 ));then
  exit 2
fi
case "$config" in Debug|Release) ;; *) exit 2;; esac
case "$sdk" in
 macosx) scheme=FastCatMac;destination='macOS';;
 iphonesimulator) scheme=FastCat;destination='iOS Simulator';;
 iphoneos) scheme=FastCat;destination='iOS';;
 appletvsimulator) scheme=FastCatTV;destination='tvOS Simulator';;
 appletvos) scheme=FastCatTV;destination='tvOS';;
 *) exit 2 ;;
esac
if [[ "${FCP_DESK:-0}" == 1 ]];then
  [[ "$sdk" == iphone* ]] || exit 2
  scheme=FastCatDesk
fi
# Production-connected iPhones use dedicated APNs topics. Keep simulators
# and isolated fixtures on their original identifiers without remote push.
if [[ "$sdk" == iphoneos && -n "${FCP_DEV_TEAM:-}" && -z "${FCP_LAB_DIR:-}" ]]; then
  FCP_PUSH=${FCP_PUSH:-1}
  if [[ "$scheme" == FastCatDesk ]]; then
    ios_bundle=${FCP_DESK_BUNDLE_ID:-com.fastcat.platform.desk}
  else
    ios_bundle=${FCP_MOBILE_BUNDLE_ID:-com.fastcat.platform.mobile}
  fi
fi
out=$sdk
if [[ "${FCP_MAC_TUNNEL:-0}" == 1 ]];then
  [[ "$sdk" == macosx ]] || exit 2
  scheme=FastCatMacVPN
  out=macvpn
fi
if [[ "$sdk" == macosx && -e build/apple/$out/libFastCat.a ]]; then
  req="${FCP_MAC_ARCH:-arm64}"
  if [[ "$req" == amd64 ]]; then req=x86_64;fi
  if ! lipo -verify_arch "$req" build/apple/$out/libFastCat.a; then bash tools/terminal-apple.sh macosx;fi
fi
if [[ "$out" == macosx && "$(cat build/apple/macosx/update.key 2>/dev/null || true)" != "${FCP_UPDATE_PUBLIC_KEY:-}" ]] || [[ ! -f build/apple/$out/libFastCat.a ]] || [[ -n "$(find sdk api network internal/membudget internal/sysproxy internal/desktopvpn internal/staging internal/strictjson cmd/terminal-apple tools/terminal-apple.sh go.mod go.sum -type f -newer build/apple/$out/libFastCat.a -print -quit)" ]];then
 bash tools/terminal-apple.sh "$sdk"
fi
if [[ -n "${FCP_LAB_DIR:-}" && "$config" == Debug ]];then
 cp "$FCP_LAB_DIR/client.json" apps/apple/client.json
else
 : "${FCP_OSS_BOOTSTRAP:?supply the public FastCat bootstrap}"
 go run ./cmd/fcp-config bootstrap "$FCP_OSS_BOOTSTRAP" >apps/apple/client.json
fi
spec=apps/apple/project.yml
if [[ "$out" == macosx && -n "${FCP_UPDATE_PUBLIC_KEY:-}" ]]; then
 [[ "${FCP_SPARKLE_PUBLIC_KEY:-}" =~ ^[a-zA-Z0-9+/]{43}=$ && "$FCP_SPARKLE_PUBLIC_KEY" != "$FCP_UPDATE_PUBLIC_KEY" ]] || { echo 'Set an independent FCP_SPARKLE_PUBLIC_KEY' >&2; exit 1; }
 python3 tools/stack-settings.py check-update apps/apple/client.json macos
 bash tools/sparkle.sh
 spec=apps/apple/project-update.yml
fi
if [[ "${FCP_MAC_SYSTEM:-0}" == 1 ]];then
  [[ "$out" == macosx ]] || exit 2
  derived="$derived-system"
  if [[ "$spec" == apps/apple/project-update.yml ]]; then spec=apps/apple/project-system-update.yml; else spec=apps/apple/project-system.yml;fi
fi
xcodegen generate --spec "$spec"
args=(-project apps/apple/FastCat.xcodeproj -scheme "$scheme" -sdk "$sdk" -destination "generic/platform=$destination" -configuration "$config" -derivedDataPath "$derived" "CURRENT_PROJECT_VERSION=$FCP_BUILD" "MARKETING_VERSION=$FCP_VERSION" ARCHS=arm64)
if [[ "$sdk" == macosx && "${FCP_MAC_ARCH:-arm64}" == amd64 ]];then args+=(ARCHS=x86_64);fi
if [[ -n "${ios_bundle:-}" ]]; then
  if [[ "$scheme" == FastCatDesk ]]; then
    args+=("PRODUCT_BUNDLE_IDENTIFIER=$ios_bundle")
  else
    # The tunnel has its own identifier and never receives the push entitlement.
    args+=("FCP_MOBILE_BUNDLE_ID=$ios_bundle")
  fi
fi
if [[ "$spec" == *-update.yml ]];then args+=("FCP_SPARKLE_PUBLIC_KEY=$FCP_SPARKLE_PUBLIC_KEY");fi
# APNs is optional for installations without a push entitlement. Restrict
# signing changes to the app target, never its PacketTunnel extension.
if [[ "$sdk" == iphone* ]]; then
  if [[ "${FCP_PUSH:-0}" != 1 ]]; then
    args+=("FCP_IOS_PUSH=")
    # Restore the generated Xcode project for subsequent direct device builds.
    ios_ent="apps/apple/Generated/$scheme.entitlements"
    restore_ios_push_entitlement() {
      plutil -insert aps-environment -string '$(FCP_APNS_ENVIRONMENT)' "$ios_ent"
    }
    plutil -remove aps-environment "$ios_ent"
    trap restore_ios_push_entitlement EXIT
  fi
elif [[ "${FCP_PUSH:-0}" == 1 ]]; then
  push_key=aps-environment
  if [[ "$sdk" == macosx ]];then push_key=com.apple.developer.aps-environment;fi
  push_env=development
  if [[ "$config" == Release ]];then push_env=production;fi
  ent="apps/apple/Generated/$scheme.entitlements"
  if [[ "${FCP_MAC_SYSTEM:-0}" == 1 ]]; then
    ent=apps/apple/Generated/MacDirect.entitlements
  elif [[ "$scheme" == FastCatMac ]];then
    plutil -create xml1 "$ent"
    args+=("CODE_SIGN_ENTITLEMENTS=Generated/$scheme.entitlements")
  fi
  /usr/libexec/PlistBuddy -c "Delete :$push_key" "$ent" 2>/dev/null || true
  /usr/libexec/PlistBuddy -c "Add :$push_key string $push_env" "$ent"
  args+=('OTHER_SWIFT_FLAGS=$(inherited) -DFCP_REMOTE_PUSH')
fi
if (( check ));then
 echo "Unsigned Release compile check only. No archive or distribution."
 args+=(CODE_SIGNING_ALLOWED=NO)
elif [[ "$out" == macosx && "$config" == Release && -n "${FCP_SIGN_APP:-}" ]]; then
 [[ "$FCP_SIGN_APP" == "Developer ID Application:"* ]] || { echo 'Expected Developer ID Application identity' >&2;exit 2; }
 args+=("CODE_SIGN_STYLE=Manual" "CODE_SIGN_IDENTITY=$FCP_SIGN_APP" "DEVELOPMENT_TEAM=${FCP_DEV_TEAM:?}" ENABLE_HARDENED_RUNTIME=YES)
elif [[ "$sdk" == macosx && "$config" == Debug && -n "${FCP_SIGN_APP:-}" ]];then
 args+=("CODE_SIGN_STYLE=Manual" "CODE_SIGN_IDENTITY=$FCP_SIGN_APP" "DEVELOPMENT_TEAM=${FCP_DEV_TEAM:?}")
elif [[ "$sdk" == *simulator ]];then
 # Simulator Keychain needs Xcode's ad hoc identity and simulated entitlements.
 args+=(CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=-)
elif [[ -z "${FCP_DEV_TEAM:-}" ]];then
 if [[ "$config" == Release && "$sdk" != *simulator ]]; then echo 'Signing required' >&2;exit 1;fi
 args+=(CODE_SIGNING_ALLOWED=NO)
else
 args+=("DEVELOPMENT_TEAM=$FCP_DEV_TEAM")
fi
if [[ "${FCP_MAC_SYSTEM:-0}" == 1 && -n "${FCP_HOST_PROFILE:-}" ]]; then
 args+=(CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO "OTHER_CODE_SIGN_FLAGS=--timestamp" "FCP_HOST_PROFILE=$FCP_HOST_PROFILE" "FCP_TUNNEL_PROFILE=${FCP_TUNNEL_PROFILE:?}")
fi
xcodebuild "${args[@]}" build
if [[ -n "${ios_bundle:-}" && "${FCP_PUSH:-0}" == 1 ]]; then
  app="$derived/Build/Products/$config-$sdk/$scheme.app"
  bash tools/verify-ios-push.sh "$app" "$ios_bundle" "$config"
fi
