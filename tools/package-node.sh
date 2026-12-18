#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version}
number=${2:?build number}
: "${FCP_NODE_SEED:?path to offline hex seed}"
out=${3:-build/agent-dist}
[[ $version =~ ^[0-9]+[.][0-9]+[.][0-9]+$ && $number =~ ^[1-9][0-9]*$ ]] || exit 2
mkdir -p "$out"
go build -trimpath -o build/node-signer ./cmd/fastcat
for arch in amd64 arm64;do
 mkdir -p "$out/$arch"
 CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags="-s -w -X fastcat.local/platform/network/service.Version=$version+$number" -o "$out/$arch/" ./cmd/agent ./cmd/fastcat
 args=()
 if [[ $arch == amd64 ]];then args=(-export-public "$out/release.pub");fi
 build/node-signer sign -component agent -os linux -arch "$arch" -version "$version" -build "$number" -file "$out/$arch/agent" ${args[@]+"${args[@]}"} < "$FCP_NODE_SEED" > "$out/$arch/agent.json"
done
python3 - "$out" <<'PY'
import hashlib,pathlib,sys
out=pathlib.Path(sys.argv[1])
s=pathlib.Path('deploy/node-install.sh').read_text()
for arch in ('amd64','arm64'):
    s=s.replace('@'+arch.upper()+'@',hashlib.sha256((out/arch/'fastcat').read_bytes()).hexdigest())
for name,f in [('SERVICE','fastcat-agent.service'),('INSTALL','agent.sh'),('MENU','node-menu.sh'),('PORTS','node-ports.sh'),('MAINTENANCE','node-maintenance.sh')]:
    s=s.replace('@'+name+'@',pathlib.Path('deploy',f).read_text().rstrip())
s=s.replace('@KEY@',(out/'release.pub').read_text().strip())
(out/'install.sh').write_text(s)
PY
bash -n "$out/install.sh"
