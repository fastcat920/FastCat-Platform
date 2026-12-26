#!/bin/bash
# Dry build for independent release of the control plane, agent and operator CLI.
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
test -f apps/web/dist/index.html
go run ./cmd/contracts -check
dest="$PWD/build/service-check"
mkdir -p "$dest"
for arch in arm64 amd64;do
 out="$dest/linux-$arch"
 mkdir -p "$out"
 export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
 go build -trimpath -tags web -mod=readonly -o "$out/" ./cmd/server ./cmd/worker ./cmd/edge
 go build -trimpath -mod=readonly -o "$out/" ./cmd/agent ./cmd/fastcat ./cmd/fcp-config ./cmd/fcp-handoff ./cmd/fcp-tun
done
python3 - "$dest" <<'PY'
import hashlib,json,os,subprocess,sys
from pathlib import Path
dest=Path(sys.argv[1])
packages={}
for cpu in ["amd64","arm64"]:
    for name in ["server","worker","edge","agent","fastcat","fcp-config","fcp-handoff","fcp-tun"]:
        p=dest/("linux-"+cpu)/name
        meta=subprocess.check_output(["go","version","-m",p],text=True)
        if "GOARCH="+cpu not in meta or "GOOS=linux" not in meta:
            raise SystemExit("Wrong architecture for "+str(p))
        packages[str(p.relative_to(dest))]=dict(size=p.stat().st_size,sha256=hashlib.sha256(p.read_bytes()).hexdigest())
allowed=set(packages)|{"checks.json"}
if any(str(p.relative_to(dest)) not in allowed for p in dest.rglob("*") if not p.is_dir()):
    raise SystemExit("Unrecognized service artifact")
info=dict(commit=subprocess.check_output(["git","rev-parse","HEAD"],text=True).strip(),build=os.environ["FCP_BUILD"],
          version=os.environ["FCP_VERSION"],configuration="unsigned-check",artifacts=packages)
(dest/"checks.json").write_text(json.dumps(info,indent=2)+"\n")
print("PASS",len(packages),"service and tool candidates")
PY
