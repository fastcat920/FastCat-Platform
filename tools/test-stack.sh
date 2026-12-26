#!/bin/bash
# This owns a new random project only. It must never reuse an installation.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
name=trial$(python3 -c 'import secrets; print(secrets.token_hex(6))')
[[ "$name" =~ ^trial[a-f0-9]{12}$ ]] || exit 2
export FCP_TEST_STACK=$name
stack=fcp-$name
dir="$PWD/.local/stacks/$name"
identity="$PWD/build/stack/key-$name"
mkdir -p build/stack
[[ ! -e "$dir" && ! -e "$identity" ]] || exit 2
test -z "$(docker ps -aq --filter "label=com.docker.compose.project=$stack")"
if docker volume inspect "${stack}_data" >/dev/null 2>&1;then exit 1;fi
old_tag=
new_tag=
cleanup_stack() {
 if [[ -s "$dir/current" ]];then
   bash tools/stack.sh down "$name" >/dev/null
   if [[ "$(docker volume inspect "${stack}_data" --format '{{index .Labels "com.docker.compose.project"}}' 2>/dev/null || true)" == "$stack" ]];then
     docker volume rm "${stack}_data" >/dev/null
   fi
   if [[ "$(docker volume inspect "${stack}_agents" --format '{{index .Labels "com.docker.compose.project"}}' 2>/dev/null || true)" == "$stack" ]];then
     docker volume rm "${stack}_agents" >/dev/null
   fi
   for tag in "$(cat "$dir/current")" "$new_tag" "$old_tag" "${upgraded:-}" "$(cat "$dir/candidate" 2>/dev/null || true)";do
     [[ "$tag" =~ ^[a-f0-9]{20}$ ]] || continue
     for kind in storage platform;do
       if docker image inspect "$stack-$kind:$tag" >/dev/null 2>&1;then
         docker image rm "$stack-$kind:$tag" >/dev/null
       fi
     done
   done
 fi
 python3 - "$name" <<'PY'
import re,shutil,sys
from pathlib import Path
name=sys.argv[1]
if not re.fullmatch('trial[a-f0-9]{12}',name):
    raise ValueError("unexpected name")
for p in (Path('build/stack/key-'+name),Path('.local/stacks')/name):
    if p.is_dir():
        shutil.rmtree(p)
PY
}
trap cleanup_stack EXIT
export FCP_STACK_PORT=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
go run ./cmd/fcp-config init "$identity" "$name" 'https://config.example.invalid/oss/fastcat.json'
if FCP_OSS_BOOTSTRAP="$identity/document.json" bash tools/stack.sh init "$name" >/dev/null 2>&1; then
 echo "Unsigned document accepted as bootstrap" >&2
 exit 1
fi
test ! -e "$dir"
export FCP_OSS_BOOTSTRAP="$identity/bootstrap.json"
go run ./cmd/fcp-config sign "$FCP_OSS_BOOTSTRAP" "$identity/document.json" <"$identity/seed.b64" > "$identity/public.json"
openssl rand -hex 32 > "$identity/agent.key"
FCP_NODE_SEED="$identity/agent.key" bash tools/package-node.sh 0.2.0 7 "$identity/agent"
FCP_STACK_AGENT_DIR="$identity/agent" bash tools/stack.sh install "$name"
new_tag=$(cat "$dir/current")
if bash tools/stack.sh agents "$name" "$identity/agent" >/dev/null 2>&1;then echo 'Unexpected duplicate agent' >&2;exit 1;fi
test "$(find "$dir/agents" -mindepth 1 -maxdepth 1 | wc -l)" -eq 1
if bash tools/stack.sh init "$name" >/dev/null 2>&1; then echo 'Repeated initialization replaced credentials' >&2;exit 1;fi
curl --noproxy '*' -fsS "http://127.0.0.1:$FCP_STACK_PORT/agent-dist/install.sh" | cmp - "$identity/agent/install.sh"
test "$(curl --noproxy '*' -fsS "http://127.0.0.1:$FCP_STACK_PORT/agent-dist/managed/sha256")" = "$(shasum -a 256 "$identity/agent/install.sh" | cut -d' ' -f1)"
if bash tools/stack.sh install "$name" >/dev/null 2>&1;then echo 'Repeated install accepted' >&2;exit 1;fi
if bash tools/stack.sh retire-bootstrap "$name" >/dev/null 2>&1;then echo 'No signed-in manager' >&2;exit 1;fi
go build -mod=readonly -trimpath -o "$identity/fastcat" ./cmd/fastcat
go test -v -count=1 -tags fcplab -timeout=240s -run '^TestPrivateStack$' ./internal/rehearsal
db=$(docker ps -q --filter "label=com.docker.compose.project=$stack" --filter label=com.docker.compose.service=db)
worker=$(docker ps -q --filter "label=com.docker.compose.project=$stack" --filter label=com.docker.compose.service=worker)
api=$(docker ps -q --filter "label=com.docker.compose.project=$stack" --filter label=com.docker.compose.service=api)
test -z "$(docker port "$db")$(docker port "$worker")"
test "$(docker port "$api" 8080/tcp)" = "127.0.0.1:$FCP_STACK_PORT"
for container in "$api" "$worker";do
 test "$(docker inspect "$container" --format '{{.Config.User}} {{.HostConfig.ReadonlyRootfs}}')" = '65532:65532 true'
done
run_sql(){ docker exec "$db" psql -XqAt -v ON_ERROR_STOP=1 -U postgres -d fastcat -c "$1"; }
test "$(run_sql "SELECT has_column_privilege('fcp_worker','operational_hosts','healthy','SELECT'),has_column_privilege('fcp_worker','machines','info','SELECT')")" = 't|f'
test "$(run_sql "SELECT has_table_privilege('fcp_worker','accounts','SELECT'),has_column_privilege('fcp_worker','agents','secret_hash','SELECT'),has_table_privilege('fcp_worker','notices','UPDATE')")" = 'f|f|t'
for i in {1..50};do
 sent=$(run_sql "SELECT count(*),count(m.notice_id) FILTER(WHERE n.state='sent') FROM notices n LEFT JOIN mailbox m ON n.id=m.notice_id WHERE n.topic='publication'")
 if [[ "$sent" == '1|1' ]];then break;fi
 sleep 0.2
done
test "$sent" = '1|1'
test "$(run_sql "SELECT count(*) FROM notices n JOIN notification_legacy l ON l.source='webhook' AND l.fingerprint=notice_fingerprint(n.id) WHERE n.topic='publication' AND l.state='accepted'")" = 1
test "$(run_sql "SELECT has_table_privilege('fcp_worker','notification_legacy','SELECT'),has_table_privilege('fcp_worker','notification_legacy','UPDATE'),has_function_privilege('fcp_worker','capture_previous_notice()','EXECUTE')")" = 'f|f|f'
test "$(run_sql "SELECT count(*) FROM staff_sessions t JOIN staff s ON t.staff_id=s.id WHERE s.role IN ('ops','support')")" = 0
test "$(run_sql "SELECT count(*) FROM audit_events WHERE role='support' AND outcome='denied' AND action='GET /v1/admin/fleet'")" = 1
test "$(run_sql "SELECT count(*) FROM audit_events WHERE role='ops' AND outcome='ok' AND action='POST /v1/admin/enrollments'")" = 1
if docker logs "$worker" 2>&1 | grep -F 'cycle interrupted';then exit 1;fi
id=$(bash tools/stack.sh backup "$name")
[[ "$id" =~ ^backup-[a-zA-Z0-9]{12}$ ]] || exit 2
report=$(bash tools/stack.sh verify-backup "$name" "$id")
python3 - "$report" <<'PY'
import json,sys
r=json.loads(sys.argv[1])
assert r['releases']==1 and r['audit']>0 and r['verified_tables']>=58
print('Verified table count', r['verified_tables'])
PY
printf '%s\n' 'x' >> "$dir/backups/$id/fastcat.dump"
if bash tools/stack.sh verify-backup "$name" "$id" >"$identity/tamper.log" 2>&1;then
 echo "Corrupt backup accepted" >&2;exit 1
fi
grep -q 'Backup integrity check failed' "$identity/tamper.log"
test "$(run_sql "SELECT count(*) FROM release_history")" = 1
echo 'PASS authenticated backup, isolated restore, integrity rejection and original database retained'
if [[ -n "${FCP_TEST_PRIOR_ROOT:-}" ]];then
 old=$(cd "$FCP_TEST_PRIOR_ROOT" && pwd)
 [[ "$old" != "$PWD" ]] || exit 2
 grep -q '^module fastcat.local/platform$' "$old/go.mod"
 context=$(mktemp -d "$identity/older.XXXXXXXX")
 case "$(docker info --format '{{.Architecture}}')" in
   aarch64|arm64) arch=arm64;;
   amd64|x86_64) arch=amd64;;
   *) exit 1;;
 esac
 base=${FCP_POSTGRES_IMAGE:-postgres:17-alpine}
 # Test rollback of the actual previous API and worker binaries. Static
 # assets and live sessions are exercised separately by test-browser-update.
 (cd "$old"; CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -mod=readonly -ldflags="-s -w" -o "$context/" ./cmd/server ./cmd/worker)
 cp deploy/control/{Dockerfile,init.sql} "$dir/bootstrap.json" "$context/"
 chmod 755 "$context"/{server,worker}
 chmod 644 "$context"/{bootstrap.json,init.sql}
 old_tag=$(python3 tools/stack-settings.py digest "$context" "$(docker image inspect "$base" --format '{{.Id}}')")
 [[ "$old_tag" != "$new_tag" ]] || exit 2
 for stage in storage platform;do
   docker build --pull=false --network=none --build-arg "BASE=$base" --target "$stage" -t "$stack-$stage:$old_tag" "$context"
 done
 origin="http://127.0.0.1:$FCP_STACK_PORT"
 curl --noproxy '*' -fsS "$origin/oss/fastcat.json" > "$identity/before.json"
 test -s "$identity/before.json"
 check_continuity() {
   test "$(cat "$dir/current")" = "$1"
   test "$(docker ps -q --filter "label=com.docker.compose.project=$stack" --filter label=com.docker.compose.service=db)" = "$db"
   test "$(run_sql "SELECT count(*) FROM release_history")" = 1
   test "$(run_sql "SELECT count(*) FROM staff WHERE enabled AND role='manager'")" -ge 1
   ! grep -q '^FCP_ADMIN=' "$dir/api.env" || exit 1
   curl --noproxy '*' -fsS "$origin/oss/fastcat.json" | cmp - "$identity/before.json"
   curl --noproxy '*' -fsS "$origin/agent-dist/install.sh" | cmp - "$identity/agent/install.sh"
 }
 printf '%s\n' "$old_tag" > "$dir/candidate"
 bash tools/stack.sh up "$name"
 check_continuity "$old_tag"
 bash tools/stack.sh upgrade "$name"
 upgraded=$(cat "$dir/current")
 [[ "$upgraded" != "$old_tag" && "$upgraded" =~ ^[a-f0-9]{20}$ ]] || exit 1
 check_continuity "$upgraded"
 bash tools/stack.sh rollback "$name"
 check_continuity "$old_tag"
 bash tools/stack.sh rollback "$name"
 check_continuity "$upgraded"
 echo 'PASS old API and worker -> upgrade -> rollback -> restore, original database, public manifest, signed Agent and staff retained'
fi
echo "PASS private stack: one publication, one delivery, restricted roles, bootstrap retired and restart verified"
