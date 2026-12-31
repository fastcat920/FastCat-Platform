#!/usr/bin/env bash
set -euo pipefail
umask 077
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
cp "${1:-deploy/install-panel.sh}" "$lab/"
cd "$lab"
export FCP_PANEL_HOME="$lab/sites" PATH="$lab:$PATH"
unset FCP_PANEL_PUBLIC_KEY FCP_OSS_BOOTSTRAP FCP_PANEL_SOURCE FCP_PANEL_VERSION
printf '#!/bin/sh\ncase "$1" in -s) echo Linux;; *) echo x86_64;; esac\n' >uname
printf '#!/bin/sh\ncase "$1" in compose) echo --wait;;volume) exit 1;;esac\n' >docker
printf '#!/bin/sh\nexit 0\n' >flock
chmod +x uname docker flock
openssl genrsa -out secret 2048 2>/dev/null
openssl pkey -in secret -pubout -out release.pem
export FCP_PANEL_KEY_SHA256=$(openssl pkey -pubin -in release.pem -outform DER|sha256sum|cut -d' ' -f1)
echo '{"oss":{"public_key":"fixture"}}' >bootstrap.json
mkdir bin tools
echo amd64 >bin/arch
echo 1.0.0 >PANEL_VERSION
printf '#!/bin/sh\ntest -s "$2"\n' >bin/fcp-config
chmod +x bin/fcp-config
cat >tools/stack.sh <<'SH'
cd "$(dirname "$0")/.."
mkdir -p .local/stacks/$2
echo "$FCP_STACK_PORT" >.local/stacks/$2/port
echo "$1" >>.local/actions
SH
tar czf fastcat-server-linux-amd64.tar.gz bin tools PANEL_VERSION
sha256sum fastcat-server-linux-amd64.tar.gz >SHA256SUMS
for f in install-panel.sh SHA256SUMS;do openssl dgst -sha256 -sign secret -out "$f.sig" "$f";done
export FCP_STACK_PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
bash install-panel.sh check
test ! -e sites
if FCP_PANEL_KEY_SHA256=wrong bash install-panel.sh check;then exit 1;fi
python3 - <<'PY'
import os,socket,subprocess,pty
s=socket.socket()
s.bind(('127.0.0.1',int(os.environ['FCP_STACK_PORT'])))
assert subprocess.call(['bash','install-panel.sh','check'])!=0
s.close()
def setup(domain):
    a,b=pty.openpty()
    os.write(a,(domain+'\n').encode())
    return subprocess.call(['bash','install-panel.sh','setup'],stdin=b)
assert setup('invalid/path')!=0
assert setup('panel.example.org')==0
PY
grep -q panel.example.org sites/fastcat/Caddyfile.example
test "$(cat sites/fastcat/.local/actions)" = $'install\nmanager'
if bash install-panel.sh install;then exit 1;fi
echo PASS
