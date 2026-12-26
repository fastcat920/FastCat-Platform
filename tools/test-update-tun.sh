#!/bin/bash
# Two disposable containers share only their private loopback. The database
# has no capabilities. Only the test process has NET_ADMIN in that namespace.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
dir=$(mktemp -d "$PWD/build/update-tun-XXXXXX")
db=''
cleanup() {
 if [[ -n "$db" ]]; then docker stop "$db" >/dev/null || true;fi
 python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$dir"
}
trap cleanup EXIT
case "$(docker info --format '{{.Architecture}}')" in
 arm64|aarch64) arch=arm64;;
 x86_64|amd64) arch=amd64;;
 *) exit 1;;
esac
export GOOS=linux CGO_ENABLED=0 GOARCH="$arch"
go build -trimpath -mod=readonly -o "$dir/fcp-tun" ./cmd/fcp-tun
go test -trimpath -mod=readonly -c -o "$dir/restart.test" ./sdk/terminal
db=$(docker run --rm --pull=never -d --network=none --read-only --cap-drop ALL --user postgres --security-opt no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=400m,mode=1777 --entrypoint /bin/sh postgres:17-alpine -ec '
  initdb -U postgres -A trust -D /tmp/db -E UTF8 --locale=C --no-sync >/dev/null
  exec postgres -D /tmp/db -h 127.0.0.1 -k /tmp
')
for i in $(seq 1 60); do
 if docker exec "$db" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
 sleep 0.3
done
docker exec "$db" createdb -h 127.0.0.1 -U postgres fcp_lab
COPYFILE_DISABLE=1 tar -C "$dir" -cf - fcp-tun restart.test | docker run --rm --pull=never -i --network="container:$db" --read-only --user 0 --cap-drop ALL --cap-add NET_ADMIN --device /dev/net/tun --security-opt no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=128m,mode=1777 --tmpfs /usr/libexec/fastcat:exec,nosuid,nodev,size=16m,mode=0755 --entrypoint /bin/sh postgres:17-alpine -ec '
 cd /tmp
 tar -xf -
 cp fcp-tun /usr/libexec/fastcat/
 export FCP_TEST_DB="postgres://postgres@127.0.0.1/fcp_lab?sslmode=disable" FCP_ISOLATED_TUN=1 HOME=/tmp
 ip route >before4
 ip -6 route >before6
 ./restart.test -test.run "^TestIsolatedAdapterRestart$" -test.count 1 -test.v -test.timeout=75s
 ip route | cmp before4 -
 ip -6 route | cmp before6 -
 echo "PASS adapter upgrade, rollback, IPv4/IPv6 DNS, original routes restored"
'
