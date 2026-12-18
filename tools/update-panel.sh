#!/bin/bash
# Update the native systemd deployment on an existing x86-64 host.
set -euo pipefail
cd "$(dirname "$0")/.."
host=${1:?Usage: bash tools/update-panel.sh root@host}
[[ "$host" =~ ^[a-zA-Z0-9][a-zA-Z0-9@._-]*$ ]] || exit 2
mkdir -p build
dir=$(mktemp -d build/native-update.XXXXXXXX)
go run ./cmd/contracts -check
(cd apps/web && npm ci --ignore-scripts --no-audit --no-fund && npm run build)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags web -ldflags="-s -w" -o "$dir/" ./cmd/server ./cmd/worker
cp deploy/control/worker.sql "$dir/"
(cd "$dir"; shasum -a 256 server worker worker.sql > SHA256SUMS)
stage=$(ssh "$host" 'test "$(uname -m)" = x86_64 && test -x /usr/local/sbin/fcp-panel && mktemp -d /opt/fastcat-platform/update.XXXXXXXX')
[[ "$stage" =~ ^/opt/fastcat-platform/update\.[a-zA-Z0-9]+$ ]] || exit 1
scp "$dir"/{server,worker,worker.sql,SHA256SUMS} "$host:$stage/"
ssh "$host" bash -se -- "$stage" <<'REMOTE'
set -euo pipefail
cd "$1"
exec 9>/run/fcp-update.lock
flock -n 9
sha256sum -c SHA256SUMS
base=/opt/fastcat-platform
/usr/local/sbin/fcp-panel backup
mkdir previous
cp -p "$base"/{server,worker,worker.sql,SHA256SUMS} previous/
replace(){
 for file in server worker worker.sql SHA256SUMS; do
  cp -p "$1/$file" "$base/$file.new"
  mv -f "$base/$file.new" "$base/$file"
 done
}
rollback(){
 trap - ERR
 replace previous
 /usr/local/sbin/fcp-panel restart
 echo 'Restored previous binaries. Check schema compatibility before continuing.' >&2
 exit 1
}
chmod 755 server worker
trap rollback ERR
replace .
systemctl restart fcp-api
curl -fsS --retry 6 --retry-connrefused http://127.0.0.1:18080/v1/ready
runuser -u postgres -- psql -X -q -d fastcat < worker.sql
systemctl restart fcp-worker
sleep 2
/usr/local/sbin/fcp-panel status
REMOTE
