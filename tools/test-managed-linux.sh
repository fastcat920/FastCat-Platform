#!/usr/bin/env bash
# No host mounts, no external network, no privileged container. Only service
# manager calls and the missing curl executable are replaced inside the lab.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
tmp=$(mktemp -d "$PWD/build/enrollment.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
case "$(docker info --format '{{.Architecture}}')" in
 aarch64|arm64) arch=arm64;;
 x86_64|amd64) arch=amd64;;
 *) exit 1;;
esac
mkdir -p "$tmp/lab"
openssl rand -hex 32 >"$tmp/seed"
FCP_NODE_SEED="$tmp/seed" bash tools/package-node.sh 0.2.0 7 "$tmp/lab/dist"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags managedlab -trimpath -o "$tmp/lab/integration" ./cmd/server
cat >"$tmp/lab/start" <<'LAB'
set -euo pipefail
cd /lab
chmod 755 /lab
mkdir -p /run/systemd/system
cat >/usr/local/bin/systemctl <<'SH'
#!/bin/bash
case "$1" in
 daemon-reload|enable|is-active|disable|stop) exit 0;;
 show) echo inactive;;
 *) exit 1;;
esac
SH
cat >/usr/local/bin/curl <<'SH'
#!/bin/bash
set -eu
while (($#));do
 case "$1" in
  -o) export FCP_LAB_FILE="$2";shift;;
  https://127.0.0.1:*) export FCP_LAB_REQUEST="$1";;
 esac
 shift
done
exec /lab/integration -test.run '^TestFixtureDownload$'
SH
chmod 755 /usr/local/bin/{curl,systemctl}
export PATH="/usr/local/bin:$PATH"
runuser -u postgres -- initdb -U postgres -A trust -D /tmp/db -E UTF8 --locale=C --no-sync >/dev/null
runuser -u postgres -- pg_ctl -D /tmp/db -o "-h 127.0.0.1 -k /tmp" -l /tmp/db.log -w start >/dev/null
/lab/integration -test.list '^TestManagedInstall$' | grep -qx TestManagedInstall
runuser -u postgres -- createdb -h 127.0.0.1 -U postgres fcp_lab
exec /lab/integration -test.run '^TestManagedInstall$' -test.v -test.timeout 110s
LAB
# CAP_KILL lets the test parent stop its child running as the fastcat UID.
# The container uses Docker's own PID namespace and cannot see host processes.
COPYFILE_DISABLE=1 tar -C "$tmp" -cf - lab | docker run --network=none --add-host=check.example.test:127.0.0.1 --pull=never --rm -i \
 --cap-drop=ALL --cap-add=KILL --cap-add=SETUID --cap-add=SETGID --cap-add=CHOWN --cap-add=FOWNER --cap-add=DAC_OVERRIDE \
 --security-opt=no-new-privileges --entrypoint /bin/bash -e FCP_MANAGED_LAB=1 postgres:17-bookworm \
 -ec 'cd / && tar --warning=no-unknown-keyword -xf - && bash /lab/start'
