#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOOS=ios GOARCH=arm64 CGO_ENABLED=1
if (( $# == 0 )); then set -- iphonesimulator appletvsimulator iphoneos appletvos; fi
for sdk in "$@"; do
 export GOOS=ios GOARCH=arm64
 tags=""
 out=$sdk
 case "$sdk" in
 macosx)
   # Go 1.27 requires macOS 13. Do not produce a macOS 12 binary with that runtime.
   if [[ "$(go env GOVERSION)" != go1.26.* ]]; then
     echo 'Building for macOS 12 requires the Go 1.26.x toolchain (set GOTOOLCHAIN).' >&2
     exit 1
   fi
   export GOOS=darwin GOARCH="${FCP_MAC_ARCH:-arm64}"
   tags=macclient
   if [[ "${FCP_MAC_TUNNEL:-0}" == 1 ]];then tags=macclient,macvpn;out=macvpn;fi
   case "$GOARCH" in
     arm64) host=arm64-apple-macos12.0 ;;
     amd64) host=x86_64-apple-macos12.0 ;;
     *) exit 2 ;;
   esac ;;
 iphonesimulator) host=arm64-apple-ios15.0-simulator ;;
 iphoneos) host=arm64-apple-ios15.0 ;;
 appletvsimulator) host=arm64-apple-tvos17.0-simulator ;;
 appletvos) host=arm64-apple-tvos17.0 ;;
 *) exit 2 ;;
 esac
 root=$(xcrun --sdk "$sdk" --show-sdk-path)
 export CC="$(xcrun --sdk "$sdk" -f clang)"
 export CGO_CFLAGS="-isysroot $root -target $host"
 export CGO_LDFLAGS="$CGO_CFLAGS"
 mkdir -p "build/apple/$out"
 echo "Building $sdk"
 flags="-s -w"
 if [[ "$out" == macosx && -n "${FCP_UPDATE_PUBLIC_KEY:-}" ]]; then
    [[ "$FCP_UPDATE_PUBLIC_KEY" =~ ^[a-zA-Z0-9+/]{43}=$ ]] || { echo 'invalid FCP_UPDATE_PUBLIC_KEY' >&2; exit 1; }
    flags+=" -X fastcat.local/platform/sdk/remote.DesktopKey=$FCP_UPDATE_PUBLIC_KEY"
 fi
 go build -tags "$tags" -trimpath -buildmode=c-archive -ldflags="$flags" -o "build/apple/$out/libFastCat.a" ./cmd/terminal-apple
 if [[ "$out" == macosx ]]; then printf %s "${FCP_UPDATE_PUBLIC_KEY:-}" > build/apple/macosx/update.key; fi
done
