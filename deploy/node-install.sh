#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 && $(uname -s) == Linux && -d /run/systemd/system ]] || { echo '仅支持使用 systemd 的 Linux，请用 root 运行';exit 1; }
for tool in curl sha256sum runuser useradd systemctl install getent;do command -v "$tool" >/dev/null || { echo "缺少 $tool";exit 1; };done
case $(uname -m) in
 x86_64|amd64) arch=amd64; expected=@AMD64@;;
 aarch64|arm64) arch=arm64; expected=@ARM64@;;
 *) echo '暂不支持该架构';exit 1;;
esac
export FCP_API=${1:?需要平台 HTTPS 地址}
[[ $FCP_API =~ ^https://[a-zA-Z0-9.-]+(:[0-9]+)?$ ]] || exit 1
base="$FCP_API/agent-dist/$arch"
export FCP_NODE_BASE="$base"
read -rs token || [[ -n ${token:-} ]]
[[ $token =~ ^[a-f0-9]{48}$ ]] || { echo '凭证格式无效';exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
for f in fastcat agent agent.json;do
 curl --proto '=https' -fsS --retry 2 --max-time 180 -o "$f" "$base/$f"
done
printf '%s  fastcat\n' "$expected" | sha256sum -c -
chmod 700 fastcat
echo '@KEY@' >release.pub
cat >fastcat-agent.service <<'SERVICE'
@SERVICE@
SERVICE
cat >node-menu <<'MENU'
@MENU@
MENU
cat >agent.sh <<'INSTALL'
@INSTALL@
INSTALL
if [[ -f /opt/fastcat/state.json && ! -e /var/lib/fastcat/identity.json && -f /opt/fastcat/download ]];then
 cmp release.pub /opt/fastcat/release.pub
 ./fastcat status -public-key release.pub >/dev/null
 printf '%s\n' "$token" | runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll
 systemctl enable --now fastcat-agent.service
else
 [[ ! -e /opt/fastcat && ! -e /var/lib/fastcat && ! -e /usr/local/sbin/fcp-node && ! -e /etc/systemd/system/fastcat-agent.service ]] || { echo '发现已有安装，未覆盖。请先检查 fcp-node status';exit 1; }
 if getent passwd fastcat >/dev/null;then echo '已有同名系统账号，请先核实';exit 1;fi
 ./fastcat install -stage -dir "$tmp/verified" -public-key release.pub -file agent -manifest agent.json
 printf '%s\n' "$token" | sh agent.sh ./fastcat ./release.pub ./agent ./agent.json
fi
unset token
systemctl is-active --quiet fastcat-agent.service
echo '服务已启动。运行 fcp-node 查看状态，在面板确认心跳和线路可用性。'
