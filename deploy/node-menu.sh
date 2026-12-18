#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ $EUID == 0 ]] || { echo '请使用 root 运行';exit 1; }
root=/opt/fastcat
unit=fastcat-agent.service
cli="$root/fastcat"
key="$root/release.pub"
action=${1:-}
if [[ -z $action ]];then
 printf '%s\n' 'FastCat 落地管理' '1 状态    2 启动    3 停止    4 重启' '5 日志    6 更新    7 回退    8 自检' '9 卸载    0 退出'
 read -rp '请选择：' action
fi
case $action in
 1|status) "$cli" status -public-key "$key"; systemctl status "$unit" --no-pager;;
 2|start) systemctl start "$unit";;
 3|stop) systemctl stop "$unit";;
 4|restart) systemctl restart "$unit";;
 5|logs) journalctl -u "$unit" -n 80 --no-pager;;
 6|update)
   tmp=$(mktemp -d)
   trap 'rm -rf -- "$tmp"' EXIT
   base=$(cat "$root/download")
   for f in agent.json agent; do
     curl --proto '=https' -fsS --retry 2 --max-time 180 -o "$tmp/$f" "$base/$f"
   done
   "$cli" install -public-key "$key" -file "$tmp/agent" -manifest "$tmp/agent.json";;
 7|rollback) "$cli" rollback -public-key "$key";;
 8|check) "$cli" status -public-key "$key"; "$root/agent" -self-test;systemctl is-active "$unit";;
 9|uninstall)
   read -rp '将停用服务并归档程序和身份，请先在面板停用线路。输入 UNINSTALL 确认：' answer
   [[ $answer == UNINSTALL ]] || exit 1
   dest=$(mktemp -d /var/backups/fastcat-XXXXXXXX)
   systemctl disable --now "$unit"
   mv /etc/systemd/system/"$unit" /var/lib/fastcat "$0" "$dest/"
   mv "$root" "$dest/program"
   systemctl daemon-reload
   echo "归档位置 $dest";;
 0) exit;;
 *) echo 'status start stop restart logs update rollback check uninstall';exit 2;;
esac
