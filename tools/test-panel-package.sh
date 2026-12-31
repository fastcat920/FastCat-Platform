#!/usr/bin/env bash
# Isolated smoke test on Linux. Sign the candidate with a throwaway key.
set -euo pipefail
umask 077
bundle=$(cd "${1:?bundle directory}" && pwd)
case $(uname -m) in
  aarch64|arm64) arch=arm64;;
  x86_64|amd64) arch=amd64;;
  *) exit 2;;
esac
lab=$(mktemp -d)
name=trial$(openssl rand -hex 6)
export FCP_PANEL_HOME=$lab/sites FCP_PANEL_PUBLIC_KEY=$lab/release.pem
export FCP_STACK_PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
root="$FCP_PANEL_HOME/$name"
cleanup(){
 if [[ -s "$root/.local/stacks/$name/current" ]];then
   "$root/fastcat" down
   for v in data agents;do
     vol=fcp-${name}_$v
     if [[ $(docker volume inspect "$vol" --format '{{index .Labels "com.docker.compose.project"}}' 2>/dev/null) == "fcp-$name" ]];then docker volume rm "$vol";fi
   done
   docker images --format '{{.Repository}}:{{.Tag}}' | awk -v s="fcp-$name" '$0 ~ "^"s"-(platform|storage):[a-f0-9]+$"' | xargs -r docker image rm
 fi
 rm -rf "$lab"
}
trap cleanup EXIT
cd "$lab"
unset FCP_PANEL_VERSION FCP_PANEL_SOURCE FCP_STACK_AGENT_DIR
file=fastcat-server-linux-$arch.tar.gz
cp "$bundle/$file" "$bundle/SHA256SUMS" "$bundle/install-panel.sh" .
grep -F "  $file" SHA256SUMS | sha256sum --check
mkdir -p upgrade/app
tar -xf "$file" -C upgrade/app
upgrade/app/bin/fcp-config init "$lab/identity" "$name" https://config.example.invalid/oss/fastcat.json
export FCP_OSS_BOOTSTRAP=$lab/identity/bootstrap.json
python3 -c 'from pathlib import Path;p=Path("upgrade/app/PANEL_VERSION");a,b,c=p.read_text().strip().split(".");p.write_text(f"{a}.{b}.{int(c)+1}\n")'
echo '# simulate a new build' >>upgrade/app/deploy/control/Dockerfile
tar czf "upgrade/$file" -C upgrade/app bin deploy tools PANEL_VERSION
(cd upgrade;sha256sum "$file" >SHA256SUMS)
openssl genrsa -out key 2048
openssl pkey -in key -pubout -out release.pem
for v in . upgrade;do openssl dgst -sha256 -sign key -out "$v/SHA256SUMS.sig" "$v/SHA256SUMS";done
cp "$file" clean
printf x >>"$file"
if bash install-panel.sh install "$name";then exit 1;fi
mv clean "$file"
cp SHA256SUMS.sig good
echo bad >SHA256SUMS.sig
if bash install-panel.sh install "$name";then exit 1;fi
mv good SHA256SUMS.sig
bash install-panel.sh install "$name"
curl --noproxy "*" -fsS "http://127.0.0.1:$FCP_STACK_PORT/v1/ready"
"$root/fastcat" status
if bash install-panel.sh install "$name";then exit 1;fi
before=$(cat "$root/.local/stacks/$name/current")
FCP_PANEL_SOURCE="$lab/upgrade" bash install-panel.sh upgrade "$name"
[[ $(cat "$root/.local/stacks/$name/current") != "$before" ]]
"$root/fastcat" rollback
[[ $(cat "$root/.local/stacks/$name/current") == "$before" ]]
curl --noproxy "*" -fsS "http://127.0.0.1:$FCP_STACK_PORT/v1/ready"
echo LAB-PASSED