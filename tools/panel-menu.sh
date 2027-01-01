#!/usr/bin/env bash
set -euo pipefail
umask 077
root=$(dirname "$(readlink -f "$0")")
name=${root##*/}
dir="$root/.local/stacks/$name"
stack(){ bash "$root/current/tools/stack.sh" "$1" "$name" "${@:2}"; }
address(){
 echo "本机 http://127.0.0.1:$(cat "$dir/port")/#/console"
 if [[ -r "$root/Caddyfile.example" ]];then
   awk 'NR==1{print "安装时设置 https://" $1 "/#/console"}' "$root/Caddyfile.example"
 fi
}
upgrade(){
 local repo=fastcat920/FastCat-Platform version url
 version=$(curl -q --proto '=https' -fsS --retry 2 "https://api.github.com/repos/$repo/releases?per_page=100" |
 python3 -I -c 'import sys,json,re
v=[r["tag_name"][7:] for r in json.load(sys.stdin) if not r["draft"] and not r["prerelease"] and re.fullmatch(r"panel-v[0-9]+[.][0-9]+[.][0-9]+",r["tag_name"])]
if not v: sys.exit("未找到面板版本")
print(max(v,key=lambda x:tuple(map(int,x.split(".")))))')
 if [[ $version == "$(cat "$root/current/PANEL_VERSION")" ]];then echo "已是最新版本 $version";return;fi
 read -rp "更新至 $version？会短暂重启面板 [y/N] " answer
 [[ $answer == [yY] ]] || return 0
 stage=$(mktemp -d)
 trap 'rm -rf "$stage"' EXIT
 cd "$stage"
 url="https://github.com/$repo/releases/download/panel-v$version"
 for f in install-panel.sh install-panel.sh.sig;do
   curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 3 "$url/$f" -o "$f"
 done
 openssl dgst -sha256 -verify "$root/release.pem" -signature install-panel.sh.sig install-panel.sh
 FCP_PANEL_VERSION="$version" FCP_PANEL_SOURCE="$url" FCP_PANEL_HOME="$(dirname "$root")" bash install-panel.sh upgrade "$name"
}
if [[ $# -eq 0 ]];then
 while true;do
   printf '\n快猫面板 · %s · %s\n' "$name" "$(cat "$root/current/PANEL_VERSION")"
   if curl -q --noproxy '*' -fs --max-time 3 "http://127.0.0.1:$(cat "$dir/port")/v1/ready" >/dev/null;then
     echo 'API 已就绪'
   else echo 'API 未就绪';fi
   cat <<'MENU'
 1. 查看运行状态       7. 创建本地备份
 2. 启动面板           8. 恢复本地备份
 3. 停止面板           9. 查看运行日志
 4. 重启面板          10. 重置管理员密码
 5. 更新面板          11. 修改面板端口
 6. 回退应用版本      12. 查看面板地址
 0. 退出
MENU
   read -rp '请选择编号 ' choice || exit 0
   case "$choice" in
    0) exit 0;;
    1) op=status;;2) op=up;;3) op=down;;4) op=restart;;5) op=upgrade;;6) op=rollback;;
    7) op=backup;;8) op=restore;;9) op=logs;;10) op=reset-manager;;11) op=port;;12) op=address;;
    *) echo '请输入 0 到 12';continue;;
   esac
   case "$op" in
     down|restart|rollback)
       read -rp '此操作会中断面板服务，确认继续？[y/N] ' answer || exit 0
       [[ $answer == [yY] ]] || continue;;
   esac
   "$root/fastcat" "$op" || echo "操作未完成，请检查上方提示" >&2
 done
fi
case "$1" in
 address) address;exit;;
 upgrade|update) upgrade;exit;;
 status|logs) stack "$@";exit;;
 -h|--help|help) echo 'fastcat [status|up|down|restart|upgrade|rollback|backup|restore|verify-backup ID|logs|reset-manager|port|address|manager|retire-bootstrap|agents DIR|build|update-key]';exit;;
 up|down|restart|rollback|backup|restore|verify-backup|reset-manager|port|manager|retire-bootstrap|agents|build|update-key) ;;
 *) echo "未知命令，运行 fastcat --help";exit 2;;
esac
exec 9>"$root/.install-lock"
flock -n 9 || { echo "其他维护任务正在执行";exit 1; }
export FCP_PANEL_SITE="$root"
stack "$@"
