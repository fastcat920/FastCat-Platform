#!/usr/bin/env bash
# Standalone lab only. No remote engines, image pulls, volume mounts, real
# database URLs or import files. Run from a disposable copy of the project.
set -euo pipefail
umask 077
[[ $# = 1 && "$1" =~ ^(all|[1-9]|10|race|control)$ ]] || { echo 'usage: bash tests/migration/lab.sh all|STAGE|race|control' >&2;exit 2; }
[[ -f tools/test-pg-loopback.sh && -f ../FC-Board/database/install.sql && -f ../FastCatAPP/pubspec.yaml && -f ../FC-Node/go.mod ]] || exit 2
[[ "${DOCKER_HOST:-}" == unix:///* && -z "${DOCKER_CONTEXT:-}" ]] || { echo 'set DOCKER_HOST to the local lab Unix socket' >&2;exit 2; }
unset FCP_TEST_DB FCP_DB DATABASE_URL PGUSER PGPASSWORD PGSERVICE PGSERVICEFILE PGHOST PGHOSTADDR PGPORT PGDATABASE PGOPTIONS PGPASSFILE
export GOPROXY=off GOSUMDB=off GOWORK=off DART_SUPPRESS_ANALYTICS=true
source tools/test-pg-loopback.sh
docker image inspect postgres:17-alpine >/dev/null
label="$(python3 -B -c 'import secrets;print(secrets.token_hex(12))')"
dir="$(mktemp -d "${TMPDIR:-/tmp}/fcboard-run.XXXXXXXX")"
dir="$(cd "$dir" && pwd -P)"
cid=
release_lab(){
  stop_test_pg_forward
  if [[ "$cid" =~ ^[0-9a-f]{64}$ ]];then
    local check
    check="$(docker inspect -f '{{index .Config.Labels "fc.migration"}}' "$cid" 2>/dev/null || true)"
    if [[ "$check" == "$label" ]];then
      docker stop --time 15 "$cid" >/dev/null
    else
      echo 'Cannot verify the disposable lab instance for cleanup' >&2
      return 1
    fi
  fi
  rm -f -- "$dir/node-probe"
  rmdir "$dir"
}
trap release_lab EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export POSTGRES_PASSWORD
POSTGRES_PASSWORD="$(python3 -B -c 'import secrets;print(secrets.token_hex(24))')"
# Temporary schemas write substantial WAL. Keep checkpoints frequent on
# small local VMs without disabling durability, recovery or integrity checks.
cid="$(docker run --pull=never --rm -d --label "fc.migration=$label" \
  --tmpfs /var/lib/postgresql/data:rw,size=1500m -p 127.0.0.1::5432 \
  -e POSTGRES_PASSWORD -e POSTGRES_DB=fcp_lab postgres:17-alpine \
  -c min_wal_size=32MB -c max_wal_size=128MB -c wal_compression=on -c shared_buffers=64MB)"
[[ "$cid" =~ ^[0-9a-f]{64}$ ]] || exit 2
port="$(docker port "$cid" 5432/tcp)"
[[ "$port" =~ ^127\.0\.0\.1:[0-9]+$ ]] || exit 2
export FCP_TEST_DB="postgres://postgres:$POSTGRES_PASSWORD@$port/fcp_lab?sslmode=disable"
unset POSTGRES_PASSWORD
export FCP_MIGRATION_CONTAINER="$cid" FCP_MIGRATION_LABEL="$label" FCP_MIGRATION_SCALE=1
for ((i=0; i<60; i++));do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres -d fcp_lab >/dev/null;then break;fi
  sleep 1
done
docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres -d fcp_lab >/dev/null
wait_for_test_pg "$cid"
stages=("$1")
if [[ "$1" = all ]];then stages=(1 2 3 4 5 6 7 8 9 10);fi
for stage in "${stages[@]}";do
  echo "Checking migration stage $stage"
  if [[ "$stage" = 5 || "$stage" = 9 || "$stage" = race || "$stage" = control ]];then
    export FCBOARD_DART="${FCBOARD_DART:-$(command -v dart)}"
    [[ -x "$FCBOARD_DART" ]] || { echo 'set FCBOARD_DART to a local Dart executable' >&2;exit 2; }
    (cd tests/migration/dart && "$FCBOARD_DART" pub get --offline --no-example)
  fi
  if [[ "$stage" = 6 || "$stage" = 9 || "$stage" = race || "$stage" = control ]];then
    export FCBOARD_NODE_PROBE="$dir/node-probe"
    (cd ../FC-Node && GOTOOLCHAIN=local GOEXPERIMENT=jsonv2 "${FCBOARD_NODE_GO:-go}" build -mod=readonly -o "$FCBOARD_NODE_PROBE" ../FastCat-Platform/tests/migration/testdata/node.go)
  fi
  if [[ "$stage" = 9 ]];then
    python3 -B tools/design-system.py --check
    (cd apps/web && npm ci --offline --ignore-scripts --no-fund --no-audit && npm run build --offline)
    go test -p 2 -mod=readonly -count=1 -v ./design ./sdk/client ./sdk/terminal ./apps/desktop |
      awk '/--- SKIP:/ {skipped=1;print} /^--- PASS:/ {n++;print "NATIVE " $0;next} /^ok[[:space:]]/ || /FAIL/ {print} END {if(!n||skipped)exit 1;print "Native checks",n}'
  fi
  bash tests/migration/regress.sh "$stage"
done
