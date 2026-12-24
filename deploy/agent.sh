#!/bin/sh
# Fresh installation or verified reinstall. The administrator provides a preverified CLI,
# release public key, signed artifact and one-time enrollment code on stdin.
set -eu
umask 077
: "${FCP_API:?control HTTPS endpoint}"
test "$(id -u)" = 0
die() { printf '%s\n' "$1" >&2; exit 1; }

# The previous menu deliberately keeps the UID with its archived identity.
# Do not grant a same-named login access to a new credential, even on retry.
check_account() {
  uid=$(id -u fastcat) || die '找不到原 FastCat 服务账号，请检查安装状态。'
  gid=$(id -g fastcat) || die '无法核对 fastcat 组。'
  [ "$uid" -gt 0 ] && [ "$gid" -gt 0 ] &&
    [ "$(id -gn fastcat)" = fastcat ] && [ "$(id -G fastcat)" = "$gid" ] &&
    awk -F: -v u="$uid" -v g="$gid" '
      $1=="fastcat" && $3==u && $4==g && $6=="/var/lib/fastcat" && ($7=="/usr/sbin/nologin" || $7=="/sbin/nologin") { ok++ }
      $3==u || $4==g { users++ }
      END { exit !(ok==1 && users==1) }' /etc/passwd &&
    awk -F: -v g="$gid" '
      $3==g { groups++; if ($1=="fastcat" && ($4=="" || $4=="fastcat")) ok++ }
      END { exit !(ok==1 && groups==1) }' /etc/group &&
    awk -F: '$1=="fastcat" && $2~/^[!*]/ { ok=1 } END { exit !ok }' /etc/shadow ||
    die 'fastcat 账号或组并非独占的禁登录服务账号，已停止安装。请勿直接删除同名账号。'
  active=$(find /proc -maxdepth 1 -type d -uid "$uid" -print -quit) || die '无法核对账号进程，请稍后重试。'
  [ -z "$active" ] || die 'fastcat 账号仍有进程运行，请先检查原服务。'
}

# Only inspect root-protected metadata. Never source the archive or restore
# the old identity. Menus predating this check already save these two paths.
matching_install() {
  program=$1
  state=$2
  key=$3
  [ -d "$program" ] && [ ! -L "$program" ] &&
    [ "$(stat -c '%u:%a' "$program")" = 0:755 ] &&
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(stat -c '%u:%g:%a' "$state")" = "$uid:$gid:700" ] &&
    [ -f "$program/state.json" ] && [ ! -L "$program/state.json" ] &&
    [ -f "$program/release.pub" ] && [ ! -L "$program/release.pub" ] &&
    [ "$(stat -c '%u' "$program/release.pub")" = 0 ] &&
    cmp -s "$key" "$program/release.pub"
}
check_archive() {
  for old in /var/backups/fastcat-????????; do
    [ -d "$old" ] && [ ! -L "$old" ] && [ "$(stat -c '%u:%a' "$old")" = 0:700 ] || continue
    [ -f "$old/fastcat-agent.service" ] || continue
    if matching_install "$old/program" "$old/fastcat" "$1"; then
      echo '已核实并复用原 FastCat 服务账号。旧身份保留在归档中，本次将重新注册。'
      return 0
    fi
  done
  die '已有 fastcat 账号，未找到与其属主和发布公钥匹配的卸载归档。请核对 /var/backups/fastcat-*，未修改原账号。'
}

if [ "${1:-}" = --check-retry ]; then
  check_account
  matching_install /opt/fastcat /var/lib/fastcat "$2" || die '未完成的安装与原账号或发布公钥不匹配，已停止重试。'
  exit 0
fi
test "$#" = 4 || { echo 'usage: agent.sh CLI PUBLIC_KEY AGENT MANIFEST < invite' >&2;exit 2; }
for path in /opt/fastcat /var/lib/fastcat /usr/local/sbin/fcp-node /etc/systemd/system/fastcat-agent.service; do
  if [ -e "$path" ] || [ -L "$path" ]; then
    die '发现已有安装，未覆盖。请检查 fcp-node status 或 systemctl status fastcat-agent。'
  fi
done
if getent passwd fastcat >/dev/null; then
  check_account
  check_archive "$2"
else
  if getent group fastcat >/dev/null; then die '已有同名 fastcat 组，请核实归属，未修改该组。'; fi
  useradd -r -M -U -d /var/lib/fastcat -s /usr/sbin/nologin fastcat
  check_account
fi
install -m 0755 -d /opt/fastcat /opt/fastcat/releases
install -m 0755 "$1" /opt/fastcat/fastcat
install -m 0644 "$2" /opt/fastcat/release.pub
/opt/fastcat/fastcat install -stage -public-key /opt/fastcat/release.pub -file "$3" -manifest "$4"
install -m 0700 -d -o fastcat -g fastcat /var/lib/fastcat
install -m 0644 "$(dirname "$0")/fastcat-agent.service" /etc/systemd/system/fastcat-agent.service
if [ -n "${FCP_NODE_BASE:-}" ]; then
  printf '%s\n' "$FCP_NODE_BASE" > /opt/fastcat/download
  install -D -m 0755 ./node-menu /usr/local/sbin/fcp-node
fi
systemctl daemon-reload
if [ "${FCP_MANAGED:-0}" = 1 ]; then
  runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll -pin > /opt/fastcat/control.json
else
  runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll
fi
systemctl enable --now fastcat-agent.service
systemctl is-active --quiet fastcat-agent.service
