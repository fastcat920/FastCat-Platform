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
# Pin the verified host on every connection. Reuse a single authenticated
# connection for staging and activation. The temporary directory is private.
connection=(-o StrictHostKeyChecking=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ControlMaster=auto -o ControlPersist=180 -o ControlPath="$PWD/$dir/ssh")
if [[ $(echo -n "$PWD/$dir/ssh"|wc -c) -ge 100 ]]; then
 connection=(-o StrictHostKeyChecking=yes -o ConnectTimeout=20 -o ServerAliveInterval=15)
else
 trap 'ssh -o BatchMode=yes "${connection[@]}" -O exit "$host" >/dev/null 2>&1 || true' EXIT
fi
stage=$(ssh "${connection[@]}" "$host" 'test "$(uname -m)" = x86_64 && test -x /usr/local/sbin/fcp-panel && mktemp -d /opt/fastcat-platform/update.XXXXXXXX')
[[ "$stage" =~ ^/opt/fastcat-platform/update\.[a-zA-Z0-9]+$ ]] || exit 1
scp "${connection[@]}" "$dir"/{server,worker,worker.sql,SHA256SUMS} "$host:$stage/"
ssh "${connection[@]}" "$host" bash -se -- "$stage" <<'REMOTE'
set -euo pipefail
cd "$1"
exec 9>/run/fcp-update.lock
flock -n 9
sha256sum -c SHA256SUMS
base=/opt/fastcat-platform
# This is the native deployment. The CLI adapter is shipped inside server.
# Verify it before taking the panel out of service.
runuser -u fcp-api -- php -r '
if (PHP_VERSION_ID < 80200) exit(1);
foreach (["curl","openssl","simplexml","sodium","ctype"] as $name)
 if (!extension_loaded($name)) {fwrite(STDERR, "Missing PHP module ".$name.PHP_EOL); exit(1);}
foreach (["curl_exec","dns_get_record","stream_socket_client","sodium_crypto_sign_detached"] as $name)
 if (!function_exists($name)) {fwrite(STDERR,"Missing PHP function ".$name.PHP_EOL); exit(1);}
echo "Cloud CLI ready".PHP_EOL;'
snapshot_counts(){
 runuser -u postgres -- psql -X -qAt -v ON_ERROR_STOP=on -d fastcat <<'SQL'
BEGIN READ ONLY;
SELECT 'business rows ' || concat_ws(' ',(SELECT count(*) FROM accounts),
  (SELECT count(*) FROM orders),(SELECT count(*) FROM devices),(SELECT count(*) FROM lines),
  (SELECT count(*) FROM plans),(SELECT count(*) FROM usage_batches));
COMMIT;
SQL
}
snapshot_counts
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
runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=on -d fastcat < worker.sql
systemctl restart fcp-worker
sleep 2
systemctl is-active --quiet fcp-api
systemctl is-active --quiet fcp-worker
curl -fsS --max-time 10 http://127.0.0.1:18080/v1/ready
(cd "$base"; sha256sum -c SHA256SUMS)
snapshot_counts
/usr/local/sbin/fcp-panel status
REMOTE

