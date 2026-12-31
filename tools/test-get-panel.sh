#!/usr/bin/env bash
set -euo pipefail
umask 077
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
unset FCP_PANEL_VERSION
openssl genrsa -out "$d/key" 2048 2>/dev/null
openssl pkey -in "$d/key" -pubout >"$d/pub"
awk -v pub="$d/pub" '/^-----BEGIN PUBLIC KEY-----/{skip=1;while((getline line < pub)>0) print line} !skip{print} /^-----END PUBLIC KEY-----/{skip=0}' deploy/get-panel.sh >"$d/get"
cd "$d"
export PATH="$d:$PATH"
cat >curl <<'SH'
#!/bin/bash
set -eu
while [[ $1 != https:* ]];do shift;done
case "$1" in
 *api.github.com*) echo '[{"tag_name":"agent-v9.0.0","draft":false,"prerelease":false},{"tag_name":"panel-v1.0.0","draft":false,"prerelease":true},{"tag_name":"panel-v0.1.9","draft":false,"prerelease":false},{"tag_name":"panel-v0.1.10","draft":false,"prerelease":false}]' >"$3";;
 */panel-v0.1.10/*) cp "${1##*/}" "$3";;
 *) exit 1;;
esac
SH
chmod +x curl
echo 'echo "$FCP_PANEL_VERSION $*" >>ran' >install-panel.sh
openssl dgst -sha256 -sign key -out install-panel.sh.sig install-panel.sh
bash get --verify-only
test ! -e ran
bash get
test "$(cat ran)" = '0.1.10 quick prod'
echo '# changed' >>install-panel.sh
if bash get;then exit 1;fi
mv install-panel.sh.sig missing
if bash get;then exit 1;fi
test "$(cat ran)" = '0.1.10 quick prod'
echo BOOTSTRAP-PASS
