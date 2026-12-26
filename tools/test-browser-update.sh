#!/usr/bin/env bash
# Use a throwaway local database and independent signing keys. No external
# control plane, administrator account or server address is accepted.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
lab="$(mktemp -d "$PWD/build/session.XXXXXXXX")"
container=
source tools/test-pg-loopback.sh
cleanup() {
  stop_test_pg_forward
  if [[ $container =~ ^[a-f0-9]{64}$ ]];then
    docker stop -t 4 "$container" >/dev/null || :
  fi
  rm -rf -- "$lab"
}
trap cleanup EXIT
(cd apps/web && npm run build)
go build -trimpath -tags web -o "$lab/panel" ./cmd/server
export POSTGRES_PASSWORD=$(openssl rand -hex 24)
container=$(docker run --pull=never --rm -d --tmpfs /var/lib/postgresql/data:rw,nosuid,nodev,size=384m -e POSTGRES_PASSWORD -e POSTGRES_DB=fcp_lab -p 127.0.0.1::5432 postgres:17-alpine)
port=$(docker port "$container" 5432/tcp)
[[ "$port" =~ ^127\.0\.0\.1:[0-9]+$ ]]
export FCP_UPGRADE_DB="postgres://postgres:$POSTGRES_PASSWORD@$port/fcp_lab?sslmode=disable"
unset POSTGRES_PASSWORD
wait_for_test_pg "$container"
export FCP_UPGRADE_PANEL="$lab/panel"
export FCP_UPGRADE_OLD="${1:-$lab/panel}"
export FCP_UPGRADE_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')"
node apps/web/test/session.mjs
