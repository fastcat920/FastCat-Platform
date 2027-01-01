#!/usr/bin/env bash
set -euo pipefail
umask 077
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
cp "${1:-deploy/install-panel.sh}" "$lab/"
cp "$(dirname "$0")/panel-menu.sh" "$lab/menu"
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
cp menu tools/panel-menu.sh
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

# Exercise GitHub discovery and a new deployment without network or Docker.
mkdir quick
sed "s/a96da6ba1511593c3566fa2f3ec3f3a3e3338fcd41f598721a3b4ac48f154171/$FCP_PANEL_KEY_SHA256/" install-panel.sh >quick/install.sh
cat >curl <<'SH'
#!/bin/bash
set -eu
case "$*" in
 *api.github.com*) echo '[{"tag_name":"agent-v9.9.9","draft":false,"prerelease":false},{"tag_name":"panel-v2.0.0","draft":false,"prerelease":true},{"tag_name":"panel-v1.0.0","draft":false,"prerelease":false}]';;
 *panel-v1.0.0/*)
   while [[ "$1" != https:* ]];do shift;done
   cp "${1##*/}" "$3";;
 *) exit 1;;
esac
SH
cat >bin/fcp-config <<'SH'
#!/bin/bash
set -eu
if [[ "$1" == init ]];then
 mkdir "$2"
 echo '{"api":"https://api.example.invalid"}' > "$2/document.json"
 cp bootstrap.json "$2/"
else test -s "$2";fi
SH
chmod +x curl bin/fcp-config
tar czf fastcat-server-linux-amd64.tar.gz bin tools PANEL_VERSION
sha256sum fastcat-server-linux-amd64.tar.gz >SHA256SUMS
openssl dgst -sha256 -sign secret -out SHA256SUMS.sig SHA256SUMS
python3 - <<'PY'
import os,pty,subprocess,pathlib
def run():
    a,b=pty.openpty()
    os.write(a,b"new.example.org\nn\n")
    return subprocess.call(["bash","quick/install.sh","quick","demo"],stdin=b)
p=pathlib.Path("release.pem")
original=p.read_bytes()
p.write_bytes(b"invalid")
assert run()!=0
p.write_bytes(original)
assert run()==0
assert 'https://new.example.org' in pathlib.Path('sites/demo/identity/document.json').read_text()
PY
ln -s "$FCP_PANEL_HOME/demo/fastcat" "$lab/fastcat"
printf '12\n0\n' | "$lab/fastcat" >menu.log
grep -q '快猫面板 · demo · 1.0.0' menu.log
grep -q 'https://new.example.org/#/console' menu.log
"$lab/fastcat" --help | grep -q reset-manager
echo QUICK-PASS
