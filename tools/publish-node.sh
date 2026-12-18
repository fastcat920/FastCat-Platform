#!/usr/bin/env bash
# Ship only the signed Linux distribution. The private seed stays offline.
set -euo pipefail
host=${1:?use root@panel}
[[ $host =~ ^[a-zA-Z0-9][a-zA-Z0-9@._-]*$ ]] || exit 2
cd "${2:-build/agent-dist}"
files=(install.sh release.pub amd64/{agent,agent.json,fastcat} arm64/{agent,agent.json,fastcat})
bash -n install.sh
shasum -a 256 "${files[@]}" >SHA256SUMS
stage=$(ssh "$host" 'mktemp -d /opt/fastcat-platform/dist.XXXXXXXX')
[[ "$stage" =~ ^/opt/fastcat-platform/dist\.[a-zA-Z0-9]+$ ]] || exit 1
COPYFILE_DISABLE=1 tar czf - SHA256SUMS "${files[@]}" | ssh "$host" "cd $stage && tar -xzf -"
ssh "$host" bash -se -- "$stage" <<'REMOTE'
set -euo pipefail
cd "$1"
exec 9>/run/fcp-update.lock
flock -n 9
sha256sum -c SHA256SUMS
bash -n install.sh
chmod 755 . amd64 arm64 */agent */fastcat
chmod 644 release.pub install.sh */agent.json
case $(uname -m) in x86_64) arch=amd64;;aarch64) arch=arm64;;*)exit 2;;esac
runuser -u nobody -- "$PWD/$arch/agent" -self-test
envfile=/etc/fastcat-platform/prod/api.env
old=$(sed -n 's/^FCP_NODE_DIR=//p' "$envfile")
if [[ -n $old ]];then
 cmp "$old/release.pub" release.pub
 python3 - "$old" <<'CHECK'
import json,sys
for arch in ['arm64','amd64']:
    if json.load(open(arch+'/agent.json'))['build']<=json.load(open(sys.argv[1]+'/'+arch+'/agent.json'))['build']:
        raise SystemExit('Build must increase')
CHECK
fi
umask 077
backup=$(mktemp /etc/fastcat-platform/prod/previous.XXXXXXXX)
cp -p "$envfile" "$backup"
sed -i '/^FCP_NODE_DIR=/d' "$envfile"
echo "FCP_NODE_DIR=$PWD" >> "$envfile"
if ! systemctl restart fcp-api || ! curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:18080/v1/ready || [[ $(curl -fsS http://127.0.0.1:18080/agent-dist/managed/sha256) != $(sha256sum install.sh | cut -d' ' -f1) ]]; then
 cp -p "$backup" "$envfile"
 systemctl restart fcp-api
 exit 1
fi
echo 'Node distribution ready'
REMOTE
