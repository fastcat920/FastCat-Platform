#!/bin/bash
# Build and operate a private, single-host installation.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
# A release is self-contained. Never fall back to a build tool on production.
run_tool(){
 local tool=$1
 shift
 if [[ -f PANEL_VERSION ]];then
   "bin/$tool" "$@"
 else
   go run "./cmd/$tool" "$@"
 fi
}
op=${1:?install, init, update-key, build, up, agents, status, manager, retire-bootstrap, backup, verify-backup, upgrade, rollback or down}
name=${2:?unique local stack name}
[[ "$name" =~ ^[a-z][a-z0-9-]{2,30}$ ]] || exit 2
export FCP_STACK="fcp-$name"
export FCP_STACK_DIR="$PWD/.local/stacks/$name"
dir=$FCP_STACK_DIR
if [[ "$op" == install ]];then
 [[ ! -e "$dir" && ! -L "$dir" ]] || { echo 'Existing installation. Use upgrade or up.' >&2;exit 1; }
 docker info >/dev/null
 for volume in "$FCP_STACK"_data "$FCP_STACK"_agents;do
   if docker volume inspect "$volume" >/dev/null 2>&1;then echo 'Existing volume. Restore its original settings.' >&2;exit 1;fi
 done
 bash tools/stack.sh init "$name"
 if [[ -n "${FCP_STACK_AGENT_DIR:-}" ]];then bash tools/stack.sh agents "$name" "$FCP_STACK_AGENT_DIR";fi
 bash tools/stack.sh build "$name"
 bash tools/stack.sh up "$name"
 echo "Next: bash tools/stack.sh manager $name"
 exit
fi
if [[ "$op" == init ]];then
 : "${FCP_OSS_BOOTSTRAP:?path to the same public bootstrap as the native clients}"
 # Validate the public input first. An invalid file must not consume the name
 # or leave a partial set of private credentials on disk.
 bootstrap=$(run_tool fcp-config bootstrap "$FCP_OSS_BOOTSTRAP")
 if [[ -n "${FCP_UPDATE_PUBLIC_KEY:-}" ]];then python3 tools/stack-settings.py check-update "$FCP_OSS_BOOTSTRAP";fi
 python3 tools/stack-settings.py init "$dir" "${FCP_STACK_PORT:-18080}"
 printf '%s\n' "$bootstrap" > "$dir/bootstrap.json"
 if [[ -n "${FCP_UPDATE_PUBLIC_KEY:-}" ]];then python3 tools/stack-settings.py update-key "$dir";fi
 if [[ ${FCP_BOOTSTRAP_SETUP:-0} == 1 ]];then echo FCP_BOOTSTRAP_SETUP=1 >>"$dir/api.env";fi
 echo "Settings created in $dir. Back up securely."
 exit
fi
[[ -d "$dir" && ! -L "$dir" ]] || exit 2
test -s "$dir/bootstrap.json"
if [[ "$op" == update-key ]];then
 python3 tools/stack-settings.py update-key "$dir"
 echo "Public key saved. Apply during the next API update."
 exit
fi
FCP_STACK_PORT=$(cat "$dir/port")
[[ "$FCP_STACK_PORT" =~ ^[1-9][0-9]{3,4}$ ]] && (( FCP_STACK_PORT<65536 )) || exit 2
export FCP_STACK_PORT
[[ ! -L "$dir/agents" ]] || exit 2
mkdir -p "$dir/agents"
chmod 755 "$dir/agents"  # public artifacts only, under the private installation directory
export FCP_STACK_AGENT_ROOT=''
agent_build=''
if [[ -s "$dir/agent-build" ]];then
 agent_build=$(cat "$dir/agent-build")
 [[ "$agent_build" =~ ^[1-9][0-9]{0,17}$ && -d "$dir/agents/$agent_build" ]] || exit 2
 export FCP_STACK_AGENT_ROOT="/opt/fcp-agents/$agent_build"
fi
if [[ "$op" == agents ]];then
 src=${3:?directory produced by tools/package-node.sh}
 candidate=$(mktemp -d "$dir/agents/stage-XXXXXXXX")
 trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1], ignore_errors=True)" "$candidate"' EXIT
 for file in install.sh release.pub amd64/{agent,agent.json,fastcat} arm64/{agent,agent.json,fastcat};do
   [[ -f "$src/$file" && ! -L "$src/$file" ]] || exit 2
   install -d -m 755 "$(dirname "$candidate/$file")"
   install -m 644 "$src/$file" "$candidate/$file"
 done
 chmod 755 "$candidate"
 bash -n "$candidate/install.sh"
 build=$(run_tool server -check-agent "$candidate")
 [[ "$build" =~ ^[1-9][0-9]{0,17}$ && ! -e "$dir/agents/$build" && ! -L "$dir/agents/$build" ]] || { echo "Invalid or duplicate Agent build" >&2;exit 2; }
 if [[ -n "$agent_build" ]];then
   cmp "$dir/agents/$agent_build/release.pub" "$candidate/release.pub"
   ((build>agent_build)) || { echo "Agent build must increase" >&2; exit 1; }
 fi
 mv "$candidate" "$dir/agents/$build"
 trap - EXIT
 printf '%s\n' "$build" >"$dir/agent-build.next"
 mv "$dir/agent-build.next" "$dir/agent-build"
 echo "Staged signed Agent build $build. Run up to serve it. No deployed host is restarted."
 exit
fi
if [[ "$op" == build ]];then
 case "$(docker info --format '{{.Architecture}}')" in
   aarch64|arm64) arch=arm64;;
   amd64|x86_64) arch=amd64;;
   *) exit 1;;
 esac
 base=${FCP_POSTGRES_IMAGE:-postgres:17-alpine}
 php=${FCP_PHP_IMAGE:-php:8.4-cli-alpine}
 docker image inspect "$base" "$php" >/dev/null
 docker run --rm --network=none --read-only --cap-drop ALL --user 65532:65532 --entrypoint /usr/local/bin/php "$php" -r 'exit(PHP_VERSION_ID>=80200 && extension_loaded("curl") && extension_loaded("openssl") && extension_loaded("simplexml") && extension_loaded("sodium") ? 0 : 1);'
 mkdir -p build/stack
 context=$(mktemp -d build/stack/context-XXXXXX)
 trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$context"' EXIT
 run_tool fcp-config bootstrap "$dir/bootstrap.json" > "$context/bootstrap.json"
 if [[ -f PANEL_VERSION ]];then
   [[ "$(cat bin/arch)" == "$arch" ]] || { echo 'Docker CPU does not match the release' >&2;exit 1; }
   cp bin/{server,worker} "$context/"
 else
   go run ./cmd/contracts -check
   test -d apps/web/node_modules || (cd apps/web; npm ci --ignore-scripts --no-fund --no-audit)
   (cd apps/web; npm run build)
   flags="-s -w"
   if [[ "${FCP_LOCAL_ANNOTATIONS:-0}" == 1 && "$name" == local-demo ]]; then
     flags+=" -X fastcat.local/platform/apps/web.previewHost=127.0.0.1:$FCP_STACK_PORT"
   fi
   CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -mod=readonly -tags web -ldflags="$flags" -trimpath -o "$context/" ./cmd/server ./cmd/worker
 fi
 cp deploy/control/{Dockerfile,init.sql} "$context/"
 chmod 644 "$context"/{bootstrap.json,init.sql}
 chmod 755 "$context"/{server,worker}
 tag=$(python3 tools/stack-settings.py digest "$context" "$(docker image inspect "$base" "$php" --format '{{.Id}}')")
 for stage in storage platform; do
   build_network=none
   if [[ $stage == platform ]];then build_network=default;fi
   docker build --pull=false --network="$build_network" --build-arg "BASE=$base" --build-arg "PHP=$php" --target "$stage" -t "$FCP_STACK-$stage:$tag" "$context"
 done
 printf '%s\n' "$tag" > "$dir/next"
 if [[ -s "$dir/current" ]];then mv "$dir/next" "$dir/candidate";else mv "$dir/next" "$dir/current";fi
 echo "Built both images for $arch at $tag"
 exit
fi
FCP_IMAGE_TAG=$(cat "$dir/current")
[[ "$FCP_IMAGE_TAG" =~ ^[a-f0-9]{20}$ ]] || exit 2
running=$FCP_IMAGE_TAG
if [[ "$op" == upgrade || "$op" == rollback ]];then
 id=$(bash tools/stack.sh backup "$name")
 report=$(bash tools/stack.sh verify-backup "$name" "$id")
 python3 -c 'import json,sys;raise SystemExit(0 if json.load(sys.stdin).get("verified_tables",0)>0 else 1)' <<<"$report"
 echo "Verified snapshot $id"
 if [[ "$op" == upgrade ]];then
   bash tools/stack.sh build "$name"
   exec bash tools/stack.sh up "$name"
 fi
 FCP_IMAGE_TAG=$(cat "$dir/previous")
elif [[ "$op" == up && -s "$dir/candidate" ]];then
 FCP_IMAGE_TAG=$(cat "$dir/candidate")
fi
[[ "$FCP_IMAGE_TAG" =~ ^[a-f0-9]{20}$ ]] || exit 2
export FCP_IMAGE_TAG
if docker compose version >/dev/null 2>&1;then
 driver=(docker compose)
elif [[ -x build/tools/docker-compose ]];then
 driver=("$PWD/build/tools/docker-compose")
else
 driver=(docker-compose)
fi
compose_files=(-f deploy/control/compose.yaml)
if [[ -s "$dir/gtm-port" ]]; then
  FCP_GTM_PORT=$(cat "$dir/gtm-port")
  [[ "$FCP_GTM_PORT" =~ ^[1-9][0-9]{3,4}$ ]] && (( FCP_GTM_PORT>=1024 && FCP_GTM_PORT<=65535 && FCP_GTM_PORT!=FCP_STACK_PORT )) || exit 2
  export FCP_GTM_PORT
  compose_files+=(-f deploy/control/compose.gtm.yaml)
fi
compose_stack(){
 "${driver[@]}" --project-name "$FCP_STACK" "${compose_files[@]}" "$@"
}
case "$op" in
 up|rollback)
   # Update only the application and worker. Never replace a database
   # container or rewind its live data as a side effect of an app rollback.
   compose_stack up --no-build --no-recreate --wait --wait-timeout 100 db
   if [[ -n "$agent_build" ]];then
     src="$dir/agents/$agent_build"
     [[ "$(run_tool server -check-agent "$src")" == "$agent_build" ]] || exit 2
     # Stream only public assets into a read-only API volume. Works even for
     # remote Docker daemons without access to the host settings directory.
     files=(install.sh release.pub amd64/{agent,agent.json,fastcat} arm64/{agent,agent.json,fastcat})
     checks=$(cd "$src"; if command -v sha256sum >/dev/null;then sha256sum "${files[@]}";else shasum -a 256 "${files[@]}";fi)
     COPYFILE_DISABLE=1 tar -C "$src" -cf - "${files[@]}" |
     compose_stack run --rm --no-deps -T agent-load '
       set -eu
       cd /opt/fcp-agents
       if test -d "$1"; then
         cat >/dev/null
         cd "$1"
         printf "%s\n" "$2" | sha256sum -c - >/dev/null
         exit
       fi
       tmp=$(mktemp -d incoming.XXXXXXXX)
       tar -xf - -C "$tmp"
       (cd "$tmp"; printf "%s\n" "$2" | sha256sum -c - >/dev/null)
       chmod 755 "$tmp" "$tmp/amd64" "$tmp/arm64"
       chmod 644 "$tmp"/*.* "$tmp"/*/*
       mv "$tmp" "$1"
     ' load "$agent_build" "$checks"
   fi
   compose_stack up --no-build --no-deps --wait --wait-timeout 100 api
   compose_stack exec -T db psql -X -q -v ON_ERROR_STOP=1 -U postgres -d fastcat <deploy/control/worker.sql
   compose_stack up --no-build --no-deps --wait --wait-timeout 100 worker
   if [[ "$running" != "$FCP_IMAGE_TAG" ]];then
     printf '%s\n' "$running" >"$dir/previous.next"
     printf '%s\n' "$FCP_IMAGE_TAG" >"$dir/current.next"
     mv "$dir/previous.next" "$dir/previous"
     mv "$dir/current.next" "$dir/current"
   fi
   if [[ -f "$dir/candidate" ]];then mv "$dir/candidate" "$dir/last-build";fi
   echo "Ready on http://127.0.0.1:$FCP_STACK_PORT"
   ;;
 logs) compose_stack logs --tail 120 api worker db ;;
 restart) compose_stack restart api worker;compose_stack up --wait --no-build --no-recreate --wait-timeout 100 api worker ;;
 reset-manager)
   [[ -t 0 ]] || exit 2
   read -rp '管理员邮箱 ' account
   read -rp '将同时修改会员密码并注销旧会话，继续？[y/N] ' ok
   [[ "$ok" == [yY] ]] || exit 0
   read -rsp '新密码（12–72 字节） ' secret;echo
   read -rsp '再次输入 ' again;echo
   [[ "$secret" == "$again" ]] || { echo '两次密码不一致';exit 1; }
   printf '%s\n%s\n' "$account" "$secret" | compose_stack exec -T api /server -reset-manager
   echo '密码已更新，请重新登录'
   ;;
 port)
   root=${FCP_PANEL_SITE:?}
   old=$FCP_STACK_PORT
   read -rp "新本机端口（当前 $old） " port
   [[ $port =~ ^[1-9][0-9]{3,4}$ ]] && ((port>=1024 && port<=65535)) || { echo '端口需为 1024–65535';exit 2; }
   [[ $port != "$old" ]] || exit 0
   python3 -c 'import socket,sys; socket.socket().bind(("127.0.0.1",int(sys.argv[1])))' "$port"
   caddy="fcp-$name-https"
   managed=no
   if docker inspect "$caddy" >/dev/null 2>&1;then
     [[ $(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/etc/caddy/Caddyfile"}}{{.Source}}{{end}}{{end}}' "$caddy") == "$root/Caddyfile.example" ]] &&
       grep -Fxq "    reverse_proxy 127.0.0.1:$old" "$root/Caddyfile.example" || { echo 'Caddy 已自定义，请手动调整';exit 1; }
     managed=yes
   else echo '请同步修改外部反向代理的上游端口';fi
   read -rp "切换到 $port 并重建 API？[y/N] " ok
   [[ $ok == [yY] ]] || exit 0
   switch_port(){
     export FCP_STACK_PORT="$1"
     compose_stack up --no-build --no-deps --wait --wait-timeout 100 api || return 1
     if [[ $managed == yes ]];then
       sed "s|^    reverse_proxy 127.0.0.1:$old$|    reverse_proxy 127.0.0.1:$1|" "$dir/proxy.before" > "$root/Caddyfile.example" || return 1
       docker exec "$caddy" caddy reload --config /etc/caddy/Caddyfile || return 1
     fi
     printf '%s\n' "$1" >"$dir/port.tmp" && mv "$dir/port.tmp" "$dir/port"
   }
   if [[ $managed == yes ]];then cp "$root/Caddyfile.example" "$dir/proxy.before";fi
   if ! switch_port "$port";then echo '切换失败，尝试恢复原端口';switch_port "$old";exit 1;fi
   echo "本机地址 http://127.0.0.1:$port/#/console"
   ;;
 restore)
   [[ -t 0 ]] || exit 2
   [[ -d "$dir/backups" ]] || { echo '暂无本机备份';exit 1; }
   find "$dir/backups" -name manifest.json -printf '%TY-%Tm-%Td %TH:%TM  %h\n' | sed 's|  .*/|  |' | sort -r
   read -rp '输入要恢复的本机备份 ID ' id
   [[ $id =~ ^backup-[a-zA-Z0-9]{12}$ ]] || exit 2
   report=$(bash tools/stack.sh verify-backup "$name" "$id")
   python3 -c 'import json,sys;raise SystemExit(0 if json.load(sys.stdin).get("verified_tables",0)>0 else "缺少完整验证记录")' <<<"$report"
   echo "已验证备份 $id。账号密码将回到备份时的状态，现有登录将失效。"
   read -rp "即将停服并替换当前数据，备份之后的变更将不可见。输入 RESTORE $name 确认 " answer
   [[ $answer == "RESTORE $name" ]] || exit 0
   pg(){ compose_stack exec -T db psql -XqAt -v ON_ERROR_STOP=1 -U postgres -d postgres -c "$1"; }
   suffix=$(openssl rand -hex 6)
   fresh="restore_$suffix";prior="previous_$suffix"
   pg "CREATE DATABASE $fresh TEMPLATE template0"
   pg "REVOKE ALL ON DATABASE $fresh FROM PUBLIC;GRANT CONNECT ON DATABASE $fresh TO fcp_app,fcp_worker"
   compose_stack exec -T db psql -X -U postgres -v ON_ERROR_STOP=1 -d "$fresh" -c 'REVOKE CREATE ON SCHEMA public FROM PUBLIC;GRANT CREATE,USAGE ON SCHEMA public TO fcp_app;GRANT USAGE ON SCHEMA public TO fcp_worker;'
   python3 tools/stack-backup.py read "$id" | compose_stack exec -T db pg_restore -U postgres --exit-on-error --single-transaction --no-owner --no-privileges --role=fcp_app -d "$fresh"
   [[ $(compose_stack exec -T db psql -XqAt -U postgres -d "$fresh" -c "SELECT EXISTS(SELECT FROM staff s JOIN accounts a ON a.id=s.account_id WHERE s.enabled AND s.role='manager' AND NOT a.suspended AND a.closed_at=0)") == t ]] || { echo '备份无可用管理员，停止切换';exit 1; }
   compose_stack exec -T db psql -Xq -U postgres -v ON_ERROR_STOP=1 -d "$fresh" <<'SQL'
BEGIN;
SET ROLE fcp_app;
DELETE FROM staff_sessions;
DELETE FROM web_sessions;
DELETE FROM qr_sessions;
DELETE FROM identity_challenges;
DELETE FROM notification_link_tokens;
UPDATE sessions SET revoked=true WHERE NOT revoked;
DO $$ BEGIN
 IF to_regclass('public.fcboard_sessions') IS NOT NULL THEN DELETE FROM fcboard_sessions; END IF;
END $$;
COMMIT;
SQL
   echo "保留原数据库为 $prior"
   activate(){
     compose_stack up --no-build --no-deps --wait --wait-timeout 100 api || return 1
     compose_stack exec -T db psql -Xq -v ON_ERROR_STOP=1 -U postgres -d fastcat <deploy/control/worker.sql || return 1
     compose_stack up --no-build --no-deps --wait --wait-timeout 100 worker
   }
   trap 'echo "恢复中断，请检查数据库及服务状态" >&2; exit 1' INT TERM
   if ! compose_stack stop worker api;then activate;exit 1;fi
   if ! bash tools/stack.sh backup "$name";then activate;exit 1;fi
   if ! pg "BEGIN;ALTER DATABASE fastcat RENAME TO $prior;ALTER DATABASE $fresh RENAME TO fastcat;COMMIT";then activate;exit 1;fi
   if ! activate;then
     echo '恢复后启动失败，正在切回原数据库'
     compose_stack stop worker api
     pg "BEGIN;ALTER DATABASE fastcat RENAME TO $fresh;ALTER DATABASE $prior RENAME TO fastcat;COMMIT"
     activate;exit 1
   fi
   echo "已恢复 $id，原数据库保留为 $prior"
   ;;
 status) compose_stack ps ;;
 backup)
   mkdir -p "$dir/backups"
   [[ ! -L "$dir/backups" ]] || exit 2
   dest=$(mktemp -d "$dir/backups/backup-XXXXXXXXXXXX")
   python3 tools/stack-backup.py seal "$(basename "$dest")" "${driver[@]}" --project-name "$FCP_STACK" -f deploy/control/compose.yaml exec -T db
   ;;
 verify-backup)
   id=${3:?backup id from backup operation}
   [[ "$id" =~ ^backup-[a-zA-Z0-9]{12}$ ]] || exit 2
   limit=${FCP_VERIFY_TMPFS_MB:-}
   if [[ -z "$limit" ]];then
     # Size the isolated cluster for data, indexes, WAL and sort files.
     size=$(compose_stack exec -T db psql -XqAt -v ON_ERROR_STOP=1 -U postgres -d fastcat \
       -c "SELECT ceil(pg_database_size(current_database()) / 1048576.0)::bigint") || {
       echo '无法读取数据库大小。请检查数据库状态或设置 FCP_VERIFY_TMPFS_MB。' >&2;exit 1
     }
     limit=$(python3 tools/stack-backup.py capacity "$size")
   fi
   [[ "$limit" =~ ^[1-9][0-9]{2,4}$ ]] || { echo 'FCP_VERIFY_TMPFS_MB 应为 100 至 99999 的整数。' >&2;exit 2; }
   echo "正在隔离验证备份 $id，临时空间上限 ${limit} MiB" >&2
   python3 tools/stack-backup.py read "$id" |
    docker run --rm --network none --pull never --read-only --cap-drop ALL --user postgres \
     --security-opt=no-new-privileges --pids-limit=128 --tmpfs "/tmp:noexec,nosuid,nodev,mode=1777,size=${limit}m" \
     --env "FCP_INVENTORY_SQL=$(cat deploy/control/inventory.sql)" \
     --entrypoint /bin/sh -i "$FCP_STACK-storage:$FCP_IMAGE_TAG" -ec "$(cat deploy/control/verify-backup.sh)" |
    python3 tools/stack-backup.py compare "$id"
   ;;
 manager) python3 -X utf8 tools/stack-settings.py manager "$dir" ;;
 finalize)
   # Only the host may run pg_dump or update the private Compose environment.
   exec 8>"$dir/initialization.lock"
   flock -n 8 || exit 0
   sql(){ compose_stack exec -T db psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -d fastcat -c "$1"; }
   state=$(sql "SELECT coalesce((SELECT coalesce(nullif(snapshot,''),'pending') FROM panel_first_login),'waiting')")
   case "$state" in
     waiting) exit 75;;
     backup-*) exit 0;;
     pending) ;;
     *) exit 1;;
   esac
   trap 'sql "UPDATE panel_first_login SET failed=true WHERE length(snapshot)=0" || true' ERR
   if grep -q '^FCP_ADMIN=' "$dir/api.env";then
     python3 tools/stack-settings.py disable "$dir"
   fi
   compose_stack up --no-build --no-deps --wait --wait-timeout 100 api
   if [[ ! -s "$dir/first-backup" ]];then
     snapshot=$(bash tools/stack.sh backup "$name")
     [[ "$snapshot" =~ ^backup-[a-zA-Z0-9]{12}$ ]]
     printf '%s\n' "$snapshot" >"$dir/first-backup.tmp"
     mv "$dir/first-backup.tmp" "$dir/first-backup"
   fi
   snapshot=$(cat "$dir/first-backup")
   [[ "$snapshot" =~ ^backup-[a-zA-Z0-9]{12}$ ]]
   sql "UPDATE panel_first_login SET failed=false,snapshot='$snapshot'"
   echo "初始化完成，已停用临时凭据并创建本地备份 $snapshot"
   ;;
 retire-bootstrap)
   [[ "$(compose_stack exec -T db psql -X -qAt -U postgres -d fastcat -c "SELECT EXISTS (SELECT 1 FROM staff s JOIN staff_sessions t ON s.id=t.staff_id WHERE s.enabled AND s.role='manager' AND t.expires>extract(epoch from now()))")" == t ]] || { echo "Sign in as a named manager first" >&2;exit 1; }
   python3 tools/stack-settings.py disable "$dir"
   compose_stack up --no-build --no-deps --wait --wait-timeout 100 api
   ;;
 down) compose_stack down --timeout 20 ;; # preserve named volume
 *) echo 'Unknown operation' >&2;exit 2;;
esac
