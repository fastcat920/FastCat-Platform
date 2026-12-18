#!/usr/bin/env bash
# fastcat-managed-install-v1
set -euo pipefail
umask 077
[[ $EUID == 0 && $(uname -s) == Linux && -d /run/systemd/system ]] || { echo '仅支持使用 systemd 的 Linux，请用 root 运行';exit 1; }
for tool in curl timeout sha256sum runuser useradd systemctl install getent;do command -v "$tool" >/dev/null || { echo "缺少 $tool";exit 1; };done
case $(uname -m) in
 x86_64|amd64) arch=amd64; expected=@AMD64@;;
 aarch64|arm64) arch=arm64; expected=@ARM64@;;
 *) echo '暂不支持该架构';exit 1;;
esac
export FCP_API=${1:?需要平台 HTTPS 地址}
[[ $FCP_API =~ ^https://[a-zA-Z0-9.-]+(:[0-9]+)?$ ]] || exit 1
base="$FCP_API/agent-dist/$arch"
export FCP_NODE_BASE="$base"
export FCP_MANAGED=0
if [[ ${2:-} == managed ]]; then export FCP_MANAGED=1; fi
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
 install -m 0755 ./fastcat /opt/fastcat/fastcat
 if [[ $FCP_MANAGED == 1 ]]; then
   printf '%s\n' "$token" | runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll -pin > /opt/fastcat/control.json
 else
   printf '%s\n' "$token" | runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll
 fi
 systemctl enable --now fastcat-agent.service
else
 [[ ! -e /opt/fastcat && ! -e /var/lib/fastcat && ! -e /usr/local/sbin/fcp-node && ! -e /etc/systemd/system/fastcat-agent.service ]] || { echo '发现已有安装，未覆盖。请先检查 fcp-node status';exit 1; }
 if getent passwd fastcat >/dev/null;then echo '已有同名系统账号，请先核实';exit 1;fi
 ./fastcat install -stage -dir "$tmp/verified" -public-key release.pub -file agent -manifest agent.json
 printf '%s\n' "$token" | sh agent.sh ./fastcat ./release.pub ./agent ./agent.json
fi
unset token
systemctl is-active --quiet fastcat-agent.service
# The panel supplies only the new listener port. Never reload or disable the firewall.
if [[ ${2:-} == managed ]]; then
 cat >/opt/fastcat/ports.sh <<'PORTS'
@PORTS@
PORTS
 chmod 0700 /opt/fastcat/ports.sh
 cat >/etc/systemd/system/fastcat-ports.service <<'UNIT'
[Unit]
Description=Apply FastCat listener firewall rules
After=fastcat-agent.service network-online.target firewalld.service
[Service]
Type=oneshot
ExecStart=/opt/fastcat/ports.sh
TimeoutStartSec=45
UNIT
 cat >/etc/systemd/system/fastcat-ports.timer <<'TIMER'
[Unit]
Description=Reconcile FastCat listener ports
[Timer]
OnBootSec=5s
OnUnitInactiveSec=8s
AccuracySec=1s
[Install]
WantedBy=timers.target
TIMER
 cat >/opt/fastcat/maintenance.sh <<'WORKER'
@MAINTENANCE@
WORKER
 chmod 0700 /opt/fastcat/maintenance.sh
 cat >/etc/systemd/system/fastcat-maintenance.service <<'UNIT'
[Unit]
Description=Verify and execute signed FastCat maintenance tasks
After=network-online.target
[Service]
Type=oneshot
ExecStart=/opt/fastcat/maintenance.sh
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths=/opt/fastcat
NoNewPrivileges=yes
TimeoutStartSec=265
UNIT
 cat >/etc/systemd/system/fastcat-maintenance.timer <<'TIMER'
[Unit]
Description=Check local FastCat maintenance requests
[Timer]
OnBootSec=5s
OnUnitInactiveSec=8s
AccuracySec=1s
[Install]
WantedBy=timers.target
TIMER
 chmod 0644 /etc/systemd/system/fastcat-{ports,maintenance}.{service,timer}
 systemctl daemon-reload
 systemctl enable --now fastcat-ports.timer fastcat-maintenance.timer
 echo '仅自动管理 Agent 已监听的 30000 至 49999 端口。请另行检查安全组。'
elif [[ -n ${2:-} ]]; then
 port=$2
 [[ $port =~ ^[1-9][0-9]{3,4}$ ]] && ((port >= 1024 && port <= 65535)) || exit 1
 open_udp() {
   if command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
     local iface zone
     iface=$(ip -o route show default | awk 'NR==1 {for(i=1;i<NF;i++) if($i=="dev") print $(i+1)}')
     [[ -n $iface ]] || return 1
     zone=$(firewall-cmd --get-zone-of-interface="$iface" 2>/dev/null) || zone=$(firewall-cmd --get-default-zone) || return 1
     [[ $zone =~ ^[a-zA-Z0-9_-]+$ ]] || return 1
     firewall-cmd --zone="$zone" --add-port="$port/udp" &&
       firewall-cmd --permanent --zone="$zone" --add-port="$port/udp" &&
       firewall-cmd --zone="$zone" --query-port="$port/udp"
   elif command -v ufw >/dev/null && LC_ALL=C ufw status | grep -q '^Status: active'; then
     ufw allow "$port/udp"
   else
     return 1
   fi
 }
 if open_udp; then echo "已放行 UDP ${port}，请另行确认云安全组。"
 else echo "未确认防火墙放行，请手动检查 UDP $port 和云安全组。" >&2; fi
fi
echo '服务已启动。运行 fcp-node 查看状态，在面板确认心跳和线路可用性。'
