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
 *download.docker.com*) echo mock >"$3";;
 *api.github.com*) echo '[{"tag_name":"agent-v9.0.0","draft":false,"prerelease":false},{"tag_name":"panel-v1.0.0","draft":false,"prerelease":true},{"tag_name":"panel-v0.1.9","draft":false,"prerelease":false},{"tag_name":"panel-v0.1.10","draft":false,"prerelease":false}]' >"$3";;
 */panel-v0.1.10/*) cp "${1##*/}" "$3";;
 *) exit 1;;
esac
SH
chmod +x curl
# Exercise the real bootstrap with isolated fake package managers and OS metadata.
# Refuse any unmocked package installation, including on Linux CI.
sed -e 's/has() {/has() { if [[ ( $1 == docker || $1 == tar ) \&\& ! -e installed ]]; then return 1; fi;/' -e 's/\&\& -t 0/\&\& 1 == 1/' -e 's/\$EUID/0/g' -e 's|/etc/os-release|./os-release|g' -e 's|/etc/apt/|./apt/|g' get >test-get
mv test-get get
mkdir -p apt/sources.list.d
cat >mock <<'SH'
#!/bin/bash
set -eu
case "${0##*/}" in
  uname) if [[ $1 == -s ]];then echo Linux;else echo "${CPU:-x86_64}";fi ;;
  docker)
    [[ -e installed ]] || exit 1
    if [[ $* == 'compose up --help' ]];then echo 'up --wait'; fi ;;
  docker-compose|apt-cache|dpkg-query) exit 1 ;;
  dnf|apt-get)
    echo "${0##*/} $*" >>packages
    if [[ $* == *docker-compose-plugin* ]];then touch installed;fi ;;
  systemctl) exit 2 ;;
esac
SH
chmod +x mock
for tool in flock uname docker docker-compose dnf apt-get apt-cache dpkg-query systemctl; do ln -s mock "$tool"; done
touch installed

echo 'echo "$FCP_PANEL_VERSION $*" >>ran' >install-panel.sh
openssl dgst -sha256 -sign key -out install-panel.sh.sig install-panel.sh
bash get --verify-only
test ! -e ran
bash get
test "$(cat ran)" = '0.1.10 quick prod'
test ! -e packages
if CPU=riscv64 bash get; then exit 1; fi
for spec in centos:9 rocky:9.5 almalinux:10 rhel:9.4 ubuntu:22.04 ubuntu:24.04 debian:12 debian:13; do
  rm -f installed packages
  printf 'ID=%s\nVERSION_ID=%s\n' "${spec%:*}" "${spec#*:}" >os-release
  cpu=aarch64
  if [[ $spec == centos:9 ]];then cpu=x86_64;fi
  CPU=$cpu bash get <<<'y'
  case "$spec" in
    ubuntu:*|debian:*) grep -q 'arch=arm64' apt/sources.list.d/fastcat-docker.list ;;
    rhel:*) grep -q 'linux/rhel/docker-ce.repo' packages ;;
    *) grep -q 'linux/centos/docker-ce.repo' packages ;;
  esac
  grep -q docker-compose-plugin packages
  grep -q docker-ce-cli packages
  grep -w tar packages >/dev/null
done
test "$(wc -l <ran | tr -d ' ')" = 9
rm -f packages installed
if bash get <<<'n';then exit 1;fi
test ! -e packages
touch installed
echo '0.1.10 quick prod' >ran
echo '# changed'  >>install-panel.sh
if bash get;then exit 1;fi
mv install-panel.sh.sig missing
if bash get;then exit 1;fi
test "$(cat ran)" = '0.1.10 quick prod'
echo BOOTSTRAP-PASS
