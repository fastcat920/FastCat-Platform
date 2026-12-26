#!/bin/bash
# Two disposable end-to-end cutovers. No host volumes or external network.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
dir=build/restore
mkdir -p "$dir"
case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) host=arm64;;
  amd64|x86_64) host=amd64;;
  *) exit 1;;
esac
CGO_ENABLED=0 GOOS=linux GOARCH="$host" go build -mod=readonly -trimpath -tags fcplab -o "$dir/drill" ./cmd/drill
cat > "$dir/start.sh" <<'SH'
set -eu
umask 077
export HOME=/tmp FCP_DRILL_TMPFS=yes
initdb -D /tmp/pg -U postgres --no-sync --locale=C -E UTF8 -A trust >/dev/null
pg_ctl -D /tmp/pg -o "-h 127.0.0.1 -k /tmp" -l /tmp/run.log -w start >/dev/null
trap 'pg_ctl -D /tmp/pg -m fast -w stop >/dev/null' EXIT
createdb -h 127.0.0.1 -U postgres fcp_lab
export FCP_TEST_DB='postgres://postgres@127.0.0.1/fcp_lab?sslmode=disable'
./drill -accounts "${FCP_DRILL_ACCOUNTS:-100}"
SH
COPYFILE_DISABLE=1 tar -C "$dir" -cf - drill start.sh | docker run --rm --pull=never --network=none --read-only --user postgres --security-opt=no-new-privileges --cap-drop=ALL --tmpfs /tmp:exec,nosuid,nodev,size=1g,mode=1777 -e FCP_DRILL_ACCOUNTS="${FCP_DRILL_ACCOUNTS:-100}" -i --entrypoint /bin/sh postgres:17-alpine -ec 'cd /tmp && tar -xf - && sh start.sh' | tee "$dir/check.jsonl"
python3 - "$dir/check.jsonl" <<'PY'
import json,sys
with open(sys.argv[1]) as f: rollback,release=map(json.loads,f)
for v in (rollback,release):
 start,last=v['initial'],v['final']
 n=start['accounts']
 assert last['count']==n and last['changed']==3
 assert v['open_at_each_wave']==[n//10,n//2,n]
 assert v['wire_bytes']==9216 and v['rates_bp']==[10000,12501,8000]
 assert last['bytes']-start['bytes']==sum(3072*rate//10000 for rate in v['rates_bp'])==9369
 assert v['recipients']==v['refunds']==v['resolved']==3 and v['suspended']==1
 assert last['balance']-start['balance_cents']==-5040
 assert last['commission']-start['commission_cents']==-360
 assert v['rebound_devices']==3 and v['restored_tables']>=58
 # Per-account full scans used to grow quadratically; allow the handful of
 # full-batch joins. Check the actual query plan's effect on larger fixtures.
 if n>=1000:
  assert v.get('gift_index_lookups',0)>0 and v.get('gift_sequential_rows',0)<=n*128, 'gift reconciliation regressed'
assert rollback['returned_accounts']==rollback['initial']['accounts']
assert release['archived_accounts']==release['initial']['accounts']
assert rollback['final']['batch']!=release['final']['batch']
print('PASS two cutovers, independent database restores, rollback replay and simulated retirement')
PY
