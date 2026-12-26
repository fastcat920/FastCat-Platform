#!/bin/bash
# macOS build host. Check the actual six client targets and the separate iOS
# support application with the very same public bootstrap and version.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
source tools/native-version.sh
: "${FCP_OSS_BOOTSTRAP:?supply a public bootstrap.json}"
unset FCP_LAB_DIR FCP_MAC_TUNNEL FCP_DESK FCP_MODE FCP_MAC_ARCH FCP_SIGN_APP FCP_DEV_TEAM FCP_ARCHS
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
mkdir -p build
dir=$(mktemp -d "$PWD/build/matrix-XXXXXX")
go run ./cmd/fcp-config bootstrap "$FCP_OSS_BOOTSTRAP" >"$dir/bootstrap.json"
export FCP_OSS_BOOTSTRAP="$dir/bootstrap.json"
check_target() {
 local tag=$1
 shift
 if ! "$@" >"$dir/$tag.log" 2>&1; then
  echo "Check $dir/$tag.log" >&2
  grep -m 6 -E 'error:|^e: |^FAILURE' "$dir/$tag.log" | cut -c1-320 >&2 || :
  tail -8 "$dir/$tag.log" | cut -c1-320 >&2
  return 1
 fi
 python3 tools/inspect-native.py "$tag"
 if [[ -n "${FCP_CANDIDATES:-}" ]];then python3 tools/candidates.py collect "$tag";fi
}
part="${FCP_MATRIX_PART:-all}"
case "$part" in all|apple|android|desktop) ;; *) echo "unknown group" >&2;exit 2;; esac
if [[ "$part" == android || "$part" == all ]];then
 FCP_MODE=Release check_target android bash tools/android.sh "$@"
fi
if [[ "$part" == apple || "$part" == all ]];then
 check_target ios bash tools/apple.sh iphoneos --check-release
 check_target tvos bash tools/apple.sh appletvos --check-release
 FCP_DESK=1 check_target desk bash tools/apple.sh iphoneos --check-release
 # Inspect each Mac binary before overwriting it with the other architecture.
 for arch in amd64 arm64;do
  FCP_MAC_ARCH="$arch" check_target "macos-$arch" bash tools/apple.sh macosx --check-release
  FCP_MAC_TUNNEL=1 FCP_MAC_ARCH="$arch" check_target "macvpn-$arch" bash tools/apple.sh macosx --check-release
 done
fi
if [[ "$part" == desktop || "$part" == all ]];then
 for arch in amd64 arm64;do
  for os in windows linux;do
   check_target "$os-$arch" bash tools/desktop.sh "$os" "$arch"
  done
 done
fi
if [[ "$part" == all ]];then
 python3 tools/inspect-native.py summary
 echo "Full report: $dir/summary.json"
else
 echo "PASS group $part only"
fi
