#!/bin/bash
# A private network namespace, no external network, no host filesystems.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
dir=$(mktemp -d "$PWD/build/tun-XXXXXX")
mkdir -p "$dir/lab"
case "$(docker info --format '{{.Architecture}}')" in
 arm64|aarch64) arch=arm64;;
 amd64|x86_64) arch=amd64;;
 *) exit 1;;
esac
export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -trimpath -mod=readonly -o "$dir/lab/fcp-tun" ./cmd/fcp-tun
go test -trimpath -mod=readonly -c -o "$dir/lab/fixture" ./cmd/fcp-tun
go test -trimpath -mod=readonly -c -o "$dir/lab/tun.test" ./internal/desktopvpn
COPYFILE_DISABLE=1 tar -C "$dir" -cf - lab | docker run --pull=never --rm -i --network none --read-only --user 0 --cap-drop ALL --cap-add NET_ADMIN --device /dev/net/tun --security-opt no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=64m,mode=1777 --entrypoint /bin/sh postgres:17-alpine -ec '
cd /tmp
tar -xf -
ip rule >rules4
ip -6 rule >rules6
ip route >before4
ip -6 route >before6
FCP_ISOLATED_TUN=1 ./lab/tun.test -test.run "^Test(Isolated|Full)LinuxAdapter$" -test.count 2 -test.v -test.timeout=40s
ip rule | cmp rules4 -
ip -6 rule | cmp rules6 -
ip route | cmp before4 -
ip -6 route | cmp before6 -
echo "PASS isolated TUN DNS, IPv4, IPv6, TCP, UDP, route restore"
'
