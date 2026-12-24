#!/usr/bin/env bash
# Invoked by a root-owned timer. This is a narrow, local port reconciler.
# Only the systemd MainPID's own listeners are eligible, never a command from the network.
set -euo pipefail
export LC_ALL=C
umask 077
valid(){ [[ $1 =~ ^[34][0-9]{4}/(udp|tcp)$ ]]; }
listener(){
 local key=$1 proto=${1#*/} port=${1%/*}
 ss -H -lnp -"${proto:0:1}" "sport = :$port" | grep -F "pid=$pid," >/dev/null
}
backend(){
 if command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1;then
  local iface
  iface=$(ip -o route show default | awk 'NR==1 {for(i=1;i<NF;i++) if($i=="dev") print $(i+1)}')
  [[ -n $iface ]] || return 1
  zone=$(firewall-cmd --get-zone-of-interface="$iface" 2>/dev/null) || zone=$(firewall-cmd --get-default-zone) || return 1
  [[ $zone =~ ^[a-zA-Z0-9_-]+$ ]] || return 1
  provider=firewalld
 elif command -v ufw >/dev/null && ufw status | grep '^Status: active' >/dev/null;then
  provider=ufw
  zone=default
 else
  return 1
 fi
}
add_rule(){
 local key=$1 rules
 if [[ $provider == firewalld ]];then
  # Runtime only. The timer restores managed rules on reboot or reload.
  if firewall-cmd --zone="$zone" --query-port="$key" >/dev/null;then return 0;fi
  firewall-cmd --zone="$zone" --add-port="$key" >/dev/null || return 1
 else
  rules=$(ufw status) || return 1
  if awk -v key="$key" '$1==key {found=1} END {exit !found}' <<< "$rules";then return 0;fi
  ufw allow "$key" comment 'fastcat-managed' >/dev/null || return 1
 fi
 : >"$owned/$keyfile"
}
remove_rule(){
 local key=$1
 if [[ $provider == firewalld ]];then
  if firewall-cmd --zone="$zone" --query-port="$key" >/dev/null;then
   firewall-cmd --zone="$zone" --remove-port="$key" >/dev/null || return 1
  fi
 elif ufw status | awk -v key="$key" '$1==key && /# fastcat-managed$/ {found=1} END {exit !found}';then
  ufw --force delete allow "$key" comment 'fastcat-managed' >/dev/null || return 1
 fi
}
sync_rules(){
 local key keyfile file
 local desired=" "
 while IFS= read -r key;do
  valid "$key" || continue
  listener "$key" || continue
  desired+="$key "
  keyfile=${key/\//-}
  add_rule "$key" || echo "Check $key firewall rule" >&2
 done
 for file in "$owned"/*;do
  [[ -f $file ]] || continue
  keyfile=${file##*/}
  key=${keyfile/-//}
  valid "$key" || continue
  if [[ $desired != *" $key "* ]];then
   remove_rule "$key" && rm -f -- "$file"
  fi
 done
}
main(){
 backend || exit 0
 owned=/opt/fastcat/firewall/$provider-$zone
 mkdir -p "$owned"
 if [[ ${1:-} == clear ]];then sync_rules </dev/null;return;fi
 command -v ss >/dev/null || exit 1
 pid=$(systemctl show fastcat-agent.service -p MainPID --value)
 [[ $pid =~ ^[1-9][0-9]*$ ]] || { sync_rules </dev/null; return; }
 # Read as the unprivileged service user. Do not follow a symlink as root.
 ports=$(timeout 3 runuser -u fastcat -- head -c 4096 /var/lib/fastcat/listeners) || exit 1
 sync_rules <<<"$ports"
}
if [[ ${BASH_SOURCE[0]} == "$0" ]];then main "$@";fi
