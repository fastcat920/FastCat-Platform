#!/bin/bash
# Build and operate a private, single-host installation.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
op=${1:?init, build, up, status, manager, retire-bootstrap, backup, verify-backup or down}
name=${2:?unique local stack name}
[[ "$name" =~ ^[a-z][a-z0-9-]{2,30}$ ]] || exit 2
export FCP_STACK="fcp-$name"
export FCP_STACK_DIR="$PWD/.local/stacks/$name"
dir=$FCP_STACK_DIR
if [[ "$op" == init ]];then
 : "${FCP_OSS_BOOTSTRAP:?path to the same public bootstrap as the native clients}"
 # Validate the public input first. An invalid file must not consume the name
 # or leave a partial set of private credentials on disk.
 bootstrap=$(go run ./cmd/fcp-config bootstrap "$FCP_OSS_BOOTSTRAP")
 python3 tools/stack-settings.py init "$dir" "${FCP_STACK_PORT:-18080}"
 printf '%s\n' "$bootstrap" > "$dir/bootstrap.json"
 echo "Settings created in $dir. Back up securely."
 exit
fi
test -s "$dir/bootstrap.json"
FCP_STACK_PORT=$(cat "$dir/port")
[[ "$FCP_STACK_PORT" =~ ^[1-9][0-9]{3,4}$ ]] && (( FCP_STACK_PORT<65536 )) || exit 2
export FCP_STACK_PORT
if [[ "$op" == build ]];then
 case "$(docker info --format '{{.Architecture}}')" in
   aarch64|arm64) arch=arm64;;
   amd64|x86_64) arch=amd64;;
   *) exit 1;;
 esac
 base=${FCP_POSTGRES_IMAGE:-postgres:17-alpine}
 docker image inspect "$base" >/dev/null
 mkdir -p build/stack
 context=$(mktemp -d build/stack/context-XXXXXX)
 go run ./cmd/fcp-config bootstrap "$dir/bootstrap.json" > "$context/bootstrap.json"
 go run ./cmd/contracts -check
 test -d apps/web/node_modules || (cd apps/web; npm ci --ignore-scripts --no-fund --no-audit)
 (cd apps/web; npm run build)
 CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -mod=readonly -tags web -ldflags="-s -w" -trimpath -o "$context/" ./cmd/server ./cmd/worker
 cp deploy/control/{Dockerfile,init.sql} "$context/"
 chmod 644 "$context"/{bootstrap.json,init.sql}
 chmod 755 "$context"/{server,worker}
 tag=$(python3 tools/stack-settings.py digest "$context" "$(docker image inspect "$base" --format '{{.Id}}')")
 for stage in storage platform; do
   docker build --pull=false --network=none --build-arg "BASE=$base" --target "$stage" -t "$FCP_STACK-$stage:$tag" "$context"
 done
 printf '%s\n' "$tag" > "$dir/next"
 mv "$dir/next" "$dir/current"
 echo "Built both images for $arch at $tag"
 exit
fi
FCP_IMAGE_TAG=$(cat "$dir/current")
[[ "$FCP_IMAGE_TAG" =~ ^[a-f0-9]{20}$ ]] || exit 2
export FCP_IMAGE_TAG
if docker compose version >/dev/null 2>&1;then
 driver=(docker compose)
elif [[ -x build/tools/docker-compose ]];then
 driver=("$PWD/build/tools/docker-compose")
else
 driver=(docker-compose)
fi
compose_stack(){
 "${driver[@]}" --project-name "$FCP_STACK" -f deploy/control/compose.yaml "$@"
}
case "$op" in
 up)
   compose_stack up --no-build --wait --wait-timeout 100 db api
   compose_stack exec -T db psql -X -q -v ON_ERROR_STOP=1 -U postgres -d fastcat <deploy/control/worker.sql
   compose_stack up --no-build --wait --wait-timeout 100 worker
   echo "Ready on http://127.0.0.1:$FCP_STACK_PORT"
   ;;
 status) compose_stack ps ;;
 backup)
   mkdir -p "$dir/backups"
   [[ ! -L "$dir/backups" ]]
   dest=$(mktemp -d "$dir/backups/backup-XXXXXXXXXXXX")
   compose_stack exec -T db pg_dump -U postgres -d fastcat --format=custom --no-owner --no-privileges >"$dest/fastcat.dump"
   python3 tools/stack-backup.py seal "$(basename "$dest")"
   ;;
 verify-backup)
   id=${3:?backup id from backup operation}
   [[ "$id" =~ ^backup-[a-zA-Z0-9]{12}$ ]] || exit 2
   limit=${FCP_VERIFY_TMPFS_MB:-1024}
   [[ "$limit" =~ ^[1-9][0-9]{2,4}$ ]] || exit 2
   python3 tools/stack-backup.py read "$id" |
    docker run --rm --network none --pull never --read-only --cap-drop ALL --user postgres \
     --security-opt=no-new-privileges --pids-limit=128 --tmpfs "/tmp:noexec,nosuid,nodev,mode=1777,size=${limit}m" \
     --entrypoint /bin/sh -i "$FCP_STACK-storage:$FCP_IMAGE_TAG" -ec "$(cat deploy/control/verify-backup.sh)"
   ;;
 manager) python3 tools/stack-settings.py manager "$dir" ;;
 retire-bootstrap)
   [[ "$(compose_stack exec -T db psql -X -qAt -U postgres -d fastcat -c "SELECT EXISTS (SELECT 1 FROM staff s JOIN staff_sessions t ON s.id=t.staff_id WHERE s.enabled AND s.role='manager' AND t.expires>extract(epoch from now()))")" == t ]] || { echo "Sign in as a named manager first" >&2;exit 1; }
   python3 tools/stack-settings.py disable "$dir"
   compose_stack up --no-build --wait --wait-timeout 100 api
   ;;
 down) compose_stack down --timeout 20 ;; # preserve named volume
 *) echo 'Unknown operation' >&2;exit 2;;
esac
