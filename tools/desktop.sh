#!/bin/bash
# Usage: bash tools/desktop.sh windows amd64   or   linux arm64
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
os=${1:?linux or windows}
arch=${2:?amd64 or arm64}
: "${FCP_OSS_BOOTSTRAP:?set public bootstrap file}"
flags="-s -w"
name=FastCat
case "$os" in linux) ;; windows) flags+=" -H=windowsgui"; name+=.exe;; *) exit 2;; esac
case "$arch" in arm64|amd64) ;; *) exit 2;; esac
if [[ -n "${FCP_UPDATE_PUBLIC_KEY:-}" ]]; then
 python3 tools/stack-settings.py check-update "$FCP_OSS_BOOTSTRAP"
 flags+=" -X fastcat.local/platform/sdk/remote.DesktopKey=$FCP_UPDATE_PUBLIC_KEY"
fi
target="build/native/$os-$arch"
mkdir -p "$target"
bootstrap=$(go run ./cmd/fcp-config bootstrap "$FCP_OSS_BOOTSTRAP"|base64|tr -d '\n\r')
CGO_ENABLED=0 GOARCH="$arch" GOOS="$os" go build -trimpath -mod=readonly -ldflags "$flags -X main.packed=$bootstrap -X main.packageVersion=fastcat-version:$FCP_VERSION+$FCP_BUILD" -o "$target/$name" ./apps/desktop
if [[ $os == linux ]]; then
 CGO_ENABLED=0 GOARCH="$arch" GOOS=linux go build -trimpath -mod=readonly -ldflags "-s -w" -o "$target/fcp-tun" ./cmd/fcp-tun
fi
if [[ $os == windows ]]; then
 CGO_ENABLED=0 GOARCH="$arch" GOOS=windows go build -trimpath -mod=readonly -ldflags "-s -w" -o "$target/FastCatTunnel.exe" ./cmd/fcp-tunnel-service
fi
echo "PASS native $os $arch"
