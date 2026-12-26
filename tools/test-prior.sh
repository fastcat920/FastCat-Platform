#!/usr/bin/env bash
# Compile the client and both Agent paths from the explicit pre-upgrade tree.
# An overlay adds only test orchestration, without changing that source tree.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/.." && pwd)
old=$(cd "${1:?previous FastCat-Platform source tree}" && pwd)
if [[ "${FCP_TEST_MOVE_DB:-}" != 1 ]];then : "${FCP_TEST_DB:?isolated fcp_lab only}";fi
test "$old" != "$root"
grep -q '^module fastcat.local/platform$' "$old/go.mod"
test -f "$old/internal/control/integration_test.go"
mkdir -p "$root/build"
dir=$(mktemp -d "$root/build/prior.XXXXXXXX")
unset FCP_PRIOR_DB_A FCP_PRIOR_DB_B FCP_PRIOR_MOVED
source "$root/tools/test-pg-loopback.sh"
cleanup() {
 stop_test_pg_forward
 for container in "${FCP_PRIOR_DB_A:-}" "${FCP_PRIOR_DB_B:-}";do
   if [[ "$container" =~ ^[0-9a-f]{64}$ ]]; then docker stop -t 4 "$container" >/dev/null || :;fi
 done
 python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$dir"
}
trap cleanup EXIT
(cd "$root" && go build -mod=readonly -trimpath -o "$dir/next" ./cmd/server)
(cd "$old" && go build -mod=readonly -trimpath -o "$dir/previous" ./cmd/server)
python3 - "$old" "$root" "$dir" <<'PY'
from pathlib import Path
import json,sys,os
old,root,folder=map(Path,sys.argv[1:])
target=old/'internal/control/fcp_prior_compat_test.go'
assert not target.exists()
source=root/'tools/prior-client.go.txt'
files={str(target):str(source)}
suite=original=source.read_text()
def attach(name,prepare,verify):
    global suite
    anchor='for i, version := range []string'
    checkpoint='must(t, managed.Sync(ctx))'
    assert suite.count(anchor)==suite.count(checkpoint)==1
    suite=suite.replace(anchor,prepare+'\n\t'+anchor)
    suite=suite.replace(checkpoint,verify+'\n\t\t'+checkpoint)
    extra=target.with_name('fcp_prior_'+name+'_test.go')
    assert not extra.exists()
    files[str(extra)]=str(root/('tools/prior-'+name+'.go.txt'))
if os.getenv('FCP_PRIOR_MARKETING')=='1':
    attach('marketing','verifyStore := previousMarketing(t, f)','verifyStore(i)')
if os.getenv('FCP_PRIOR_ANNOUNCEMENTS')=='1':
    attach('announcements','verifyBulletins := previousAnnouncements(t,f,user)','verifyBulletins(i,dsn.String())')
if os.getenv('FCP_PRIOR_NOTIFICATIONS')=='1':
    import shutil
    php=shutil.which('php')
    assert php and Path(php).is_absolute(), 'local PHP runtime required'
    hook='c.Stderr = os.Stderr'
    assert suite.count(hook)==1
    suite=suite.replace(hook,'c.Env=append(c.Env,'+json.dumps('FCP_CLOUD_PHP='+php)+')\n\t\t'+hook)
    attach('notifications','verifyNotices := previousNotifications(t,f,user)','verifyNotices(i,dsn.String())')
if suite!=original:
    (folder/'prior-client.go.txt').write_text(suite)
    files[str(target)]=str(folder/'prior-client.go.txt')
(folder/'overlay.json').write_text(json.dumps({'Replace':files}))
PY
if [[ "${FCP_TEST_MOVE_DB:-}" == 1 ]];then
 # Never run a relocation against the supplied DSN. Only the pair of empty,
 # temporary fcp_lab containers created here are available to pg_dump/restore.
 unset FCP_TEST_DB
 export POSTGRES_PASSWORD=$(openssl rand -hex 28)
 start_storage() {
   docker run --pull=never --rm -d --tmpfs /var/lib/postgresql/data:rw,nosuid,nodev,size=384m -e POSTGRES_PASSWORD -e POSTGRES_DB=fcp_lab -p 127.0.0.1::5432 postgres:17-alpine
 }
 destination() {
   local port
   port=$(docker port "$1" 5432/tcp)
   [[ "$port" =~ ^127\.0\.0\.1:[0-9]+$ ]] || return 1
   printf "postgres://postgres:%s@%s/fcp_lab?sslmode=disable" "$POSTGRES_PASSWORD" "$port"
 }
 FCP_PRIOR_DB_A=$(start_storage)
 FCP_PRIOR_DB_B=$(start_storage)
 wait_for_test_pg "$FCP_PRIOR_DB_A" "$FCP_PRIOR_DB_B"
 FCP_TEST_DB=$(destination "$FCP_PRIOR_DB_A")
 FCP_PRIOR_MOVED=$(destination "$FCP_PRIOR_DB_B")
 export FCP_PRIOR_DB_A FCP_PRIOR_DB_B FCP_TEST_DB FCP_PRIOR_MOVED
 unset POSTGRES_PASSWORD
fi
(cd "$old" && FCP_COMPAT_LAB="$dir" go test -mod=readonly -overlay "$dir/overlay.json" -count=1 -timeout=130s -v -run '^TestPreviousPeerContinuity$' ./internal/control)
