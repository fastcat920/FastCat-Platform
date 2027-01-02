#!/usr/bin/env bash
# Run a trusted copy of this installer with a separately trusted release key.
set -euo pipefail
umask 077
die(){ echo "$*" >&2; exit 1; }
quick=no
new_identity=no
auto_https=no
if [[ ${1:-} == quick ]];then
 [[ -t 0 && $(uname -s) == Linux ]] || die "请在 Linux 交互终端运行"
 quick=yes
 shift
 set -- setup "$@"
 [[ ${2:-fastcat} =~ ^[a-z][a-z0-9-]{2,30}$ ]] || die "无效站点名"
 site=${FCP_PANEL_HOME:-/opt/fastcat}/${2:-fastcat}
 [[ ! -e "$site/current" && ! -e "$site/.local" ]] || die "站点已存在，请使用 upgrade"
 packages=()
 for pair in curl:curl python3:python3 openssl:openssl flock:util-linux tar:tar sha256sum:coreutils docker:docker.io;do
   command -v "${pair%:*}" >/dev/null || packages+=("${pair#*:}")
 done
 if ! docker compose version >/dev/null 2>&1 && ! docker-compose version >/dev/null 2>&1;then
   packages+=(docker-compose-v2)
 fi
 if (( ${#packages[@]} ));then
   [[ $EUID == 0 && -r /etc/os-release ]] || die "请预装依赖 ${packages[*]}"
   . /etc/os-release
   [[ $ID == ubuntu && $VERSION_ID == 24.04 ]] || die "请预装依赖 ${packages[*]}，仅 Ubuntu 24.04 支持自动安装"
   read -rp "安装缺少的依赖 ${packages[*]}？[y/N] " answer
   [[ $answer == [yY] ]] || die "安装已取消"
   apt-get update
   apt-get install -y --no-remove "${packages[@]}"
 fi
 if ! docker info >/dev/null 2>&1;then
   read -rp "Docker 不可用，启动 Docker 服务？[y/N] " answer
   [[ $answer == [yY] ]] || die "请检查 Docker 服务和权限"
   systemctl start docker
 fi
 repo=fastcat920/FastCat-Platform
 if [[ -z ${FCP_PANEL_VERSION:-} ]];then
   FCP_PANEL_VERSION=$(curl --proto '=https' -fsS --retry 2 "https://api.github.com/repos/$repo/releases?per_page=100" |
     python3 -c 'import json,re,sys
versions=[r["tag_name"][7:] for r in json.load(sys.stdin) if not r["draft"] and not r["prerelease"] and re.fullmatch(r"panel-v[0-9]+[.][0-9]+[.][0-9]+",r["tag_name"])]
if not versions: sys.exit("未找到稳定面板版本，请用 FCP_PANEL_VERSION 指定版本")
print(max(versions,key=lambda v:tuple(map(int,v.split(".")))))')
 fi
 [[ $FCP_PANEL_VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "无效版本号"
 export FCP_PANEL_VERSION
 export FCP_PANEL_SOURCE="https://github.com/$repo/releases/download/panel-v$FCP_PANEL_VERSION"
 echo "选用 FastCat Panel $FCP_PANEL_VERSION"
fi
wizard=no
op=${1:-install}
case "$op" in
 help|-h|--help)
   echo "quick [站点] GitHub 快速安装 | setup [站点] 交互安装 | check [站点] 首次安装预检 | install [站点] 非交互安装 | upgrade [站点] 升级"
   exit 0;;
 setup) [[ -t 0 ]] || die "向导需要交互终端，请先下载脚本再运行";op=install;wizard=yes;;
 check|install|upgrade) ;;
 *) die "未知命令，请使用 --help";;
esac
here=$(cd "$(dirname "$0")" && pwd)
source_dir=${FCP_PANEL_SOURCE:-$here}
name=${2:-fastcat}
[[ "$name" =~ ^[a-z][a-z0-9-]{2,30}$ ]] || die "Invalid site name"
[[ $(uname -s) == Linux ]] || die "Linux required"
case $(uname -m) in
  aarch64|arm64) arch=arm64;;
  x86_64|amd64) arch=amd64;;
  *) die "Unsupported architecture";;
esac
root=${FCP_PANEL_HOME:-/opt/fastcat}/$name
[[ "$root" == /* && ! -L "$root" ]] || die "Choose an absolute private installation directory"
tools=(docker python3 openssl tar sha256sum flock)
if [[ $source_dir == https://* ]];then tools+=(curl);fi
missing=()
for tool in "${tools[@]}";do command -v "$tool" >/dev/null || missing+=("$tool");done
(( ${#missing[@]} == 0 )) || die "请先安装以下依赖  ${missing[*]}"
if docker compose version >/dev/null 2>&1;then compose=(docker compose);else compose=(docker-compose);fi
"${compose[@]}" up --help | grep -w -- --wait >/dev/null || die "Docker Compose with --wait required"
docker info >/dev/null
case "$op" in
 install|check)
   [[ ! -e "$root/current" && ! -e "$root/.local" ]] || die "站点已存在，请使用 upgrade"
   if [[ $wizard == yes ]];then
     if [[ $quick == yes ]];then
       export FCP_PANEL_KEY_SHA256=a96da6ba1511593c3566fa2f3ec3f3a3e3338fcd41f598721a3b4ac48f154171
       keydir=$(mktemp -d)
       trap 'rm -rf "$keydir"' EXIT
       curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 "$source_dir/release.pem" -o "$keydir/release.pem"
       fingerprint=$(openssl pkey -pubin -in "$keydir/release.pem" -outform DER | sha256sum | cut -d' ' -f1)
       [[ $fingerprint == "$FCP_PANEL_KEY_SHA256" ]] || die "发布公钥不匹配"
       FCP_PANEL_PUBLIC_KEY="$keydir/release.pem"
     fi
     echo "FastCat · Linux $arch · $root"
     read -rp "面板域名（不含 https://，留空仅本机访问） " domain
     if [[ -n "$domain" ]];then
       python3 - "$domain" <<'PY'
import sys,re
d=sys.argv[1]
if len(d)>253 or not re.fullmatch(r'(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?[.])+[a-zA-Z]{2,63}',d):
    sys.exit("请输入有效域名")
PY
     fi
     if [[ -z ${FCP_OSS_BOOTSTRAP:-} && ! -s "$here/bootstrap.json" ]];then
       new_identity=yes
       export FCP_BOOTSTRAP_SETUP=1
       echo "将自动生成新站配置。已有客户端请在首次发布前进入客户端基础配置导入原 bootstrap.json。"
     fi
     if [[ -z ${FCP_PANEL_PUBLIC_KEY:-} && ! -s "$here/release.pem" ]];then
       read -rp "已核验的面板发布公钥路径 " FCP_PANEL_PUBLIC_KEY
     fi
   fi
   key=${FCP_PANEL_PUBLIC_KEY:-$here/release.pem}
   [[ -s "$key" ]] || die "缺少可信发布公钥，请指定 FCP_PANEL_PUBLIC_KEY"
   openssl pkey -pubin -in "$key" -noout || die "公钥格式错误"
   if [[ $quick == no && ( -z ${FCP_PANEL_PUBLIC_KEY:-} || $wizard == yes ) ]];then
     openssl dgst -sha256 -verify "$key" -signature "$0.sig" "$0" || die "安装器签名无效"
     if [[ -z ${FCP_PANEL_PUBLIC_KEY:-} ]];then
       fingerprint=$(openssl pkey -pubin -in "$key" -outform DER | sha256sum | cut -d' ' -f1)
       pin=${FCP_PANEL_KEY_SHA256:-}
       if [[ ${wizard:-} == yes && -z "$pin" ]];then
         read -rp "输入从可信渠道取得的发布公钥 SHA256 指纹 " pin
       fi
       [[ "$pin" == "$fingerprint" ]] || die "请指定可信公钥或正确的 FCP_PANEL_KEY_SHA256"
     fi
   fi
   if [[ $new_identity == no ]];then
   [[ -s "${FCP_OSS_BOOTSTRAP:-$here/bootstrap.json}" ]] || die "缺少客户端配套 bootstrap.json"
   FCP_OSS_BOOTSTRAP=$(python3 -c 'import os,sys;print(os.path.abspath(sys.argv[1]))' "${FCP_OSS_BOOTSTRAP:-$here/bootstrap.json}")
   export FCP_OSS_BOOTSTRAP
   else
     FCP_OSS_BOOTSTRAP=""
   fi
   python3 - "$FCP_OSS_BOOTSTRAP" "${FCP_STACK_PORT:-18080}" <<'PY'
import sys,json,socket
if sys.argv[1]:
  with open(sys.argv[1]) as f:
    if not json.load(f).get("oss",{}).get("public_key"): sys.exit("客户端配置缺少公钥")
p=sys.argv[2]
if not p.isascii() or not p.isdigit() or not 1024<=int(p)<=65535: sys.exit("端口范围 1024–65535")
with socket.socket() as sock:
    try: sock.bind(("127.0.0.1",int(p)))
    except OSError: sys.exit("本机端口不可用，请设置 FCP_STACK_PORT")
PY
   if [[ $op == check ]];then
     for v in data agents;do
       if docker volume inspect "fcp-${name}_$v" >/dev/null 2>&1;then die "已有数据卷，请恢复原站点";fi
     done
     echo "基础环境预检通过 · $arch · $root · 安装时将验证发布包和完整配置"
     exit 0
   fi;;
 upgrade) key="$root/release.pem";test -s "$key";test -s "$root/.local/stacks/$name/current";;
 *) die "Usage: bash install-panel.sh install|upgrade [site]";;
esac
mkdir -p "$root"
[[ -O "$root" ]] || die "Site must belong to installer user"
chmod 700 "$root"
exec 9>"$root/.install-lock"
flock -n 9 || die "Another installer is running"
if [[ $op == install ]];then
 [[ ! -e "$root/current" && ! -e "$root/.local" ]] || die "Site exists. Use upgrade."
 for v in data agents;do
   if docker volume inspect "fcp-${name}_$v" >/dev/null 2>&1;then die "Existing volume. Restore original site settings.";fi
 done
fi
tmp=$(mktemp -d "$root/.stage.XXXXXXXX")
if [[ $quick == yes ]];then
 mv "$key" "$tmp/release.pem"
 key="$tmp/release.pem"
 rmdir "$keydir"
fi
trap 'rm -rf "$tmp"' EXIT

fetch(){
 if [[ $source_dir == https://* ]];then
   curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 "$source_dir/$1" -o "$tmp/$1"
 else
   cp "$source_dir/$1" "$tmp/$1"
 fi
}
fetch SHA256SUMS
fetch SHA256SUMS.sig
openssl dgst -sha256 -verify "$key" -signature "$tmp/SHA256SUMS.sig" "$tmp/SHA256SUMS"
file=fastcat-server-linux-$arch.tar.gz
fetch "$file"
(cd "$tmp";grep -E "^[a-f0-9]{64}  fastcat-server-linux-$arch[.]tar[.]gz$" SHA256SUMS | sha256sum --check --strict -)
mkdir "$tmp/app"
tar -xzf "$tmp/$file" -C "$tmp/app" --no-same-owner
version=$(cat "$tmp/app/PANEL_VERSION")
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $(cat "$tmp/app/bin/arch") == "$arch" ]] || die "Invalid release"
if [[ -n ${FCP_PANEL_VERSION:-} && "$FCP_PANEL_VERSION" != "$version" ]];then die "Wrong release";fi
if [[ $op == upgrade ]];then
 python3 - "$root/current/PANEL_VERSION" "$version" <<'PY'
import sys
def version(s): return tuple(map(int,s.strip().split('.')))
if version(open(sys.argv[1]).read()) >= version(sys.argv[2]):
    sys.exit("A newer release is required. Use rollback for recovery.")
PY
else
 if [[ $new_identity == yes ]];then
   if [[ -z $domain ]];then
     echo "仅本机部署使用占位地址，接入客户端前请在后台导入正式配置。"
     domain=config.example.invalid
     local_identity=yes
   fi
   "$tmp/app/bin/fcp-config" init "$tmp/identity" "$name" "https://$domain/oss/fastcat.json"
   python3 - "$tmp/identity/document.json" "$domain" <<'DOC'
import sys,pathlib
p=pathlib.Path(sys.argv[1])
p.write_text(p.read_text().replace("api.example.invalid",sys.argv[2]).replace("www.example.invalid",sys.argv[2]))
DOC
   [[ ! -e "$root/identity" && ! -L "$root/identity" ]] || die "配置已存在，禁止覆盖"
   mv "$tmp/identity" "$root/identity"
   if [[ ${local_identity:-no} == yes ]];then domain="";fi
   export FCP_OSS_BOOTSTRAP="$root/identity/bootstrap.json"
   echo "新配置位于 $root/identity。请将 seed.b64 移至离线签名环境，仅分发 bootstrap.json。首次签名发布后客户端才可使用。"
 fi
 "$tmp/app/bin/fcp-config" bootstrap "$FCP_OSS_BOOTSTRAP" >/dev/null
fi
for image in "${FCP_POSTGRES_IMAGE:-postgres:17-alpine}" "${FCP_PHP_IMAGE:-php:8.4-cli-alpine}";do
 docker image inspect "$image" >/dev/null 2>&1 || docker pull "$image"
done
release="$root/releases/$version"
mkdir -p "$root/releases" "$root/.local"
if [[ -e "$release" || -L "$release" ]];then
  # Only quarantine an inactive candidate for this site under the installer lock.
  [[ $op == upgrade && -d "$release" && ! -L "$release" && ! "$release" -ef "$root/current" &&
     -f "$release/PANEL_VERSION" && ! -L "$release/PANEL_VERSION" &&
     -L "$release/.local" && "$release/.local" -ef "$root/.local" &&
     "$(cat "$release/PANEL_VERSION")" == "$version" ]] ||
    die "版本目录正在使用或无法确认归属，已保留：$release"
  archive=$(mktemp -d "$release.failed.XXXXXXXX")
  mv -T "$release" "$archive/app"
  echo "已保留上次未启用的版本目录：$archive/app"
fi
ln -s "$root/.local" "$tmp/app/.local"
mv "$tmp/app" "$release"
if [[ $op == install ]];then
 cp "$key" "$root/release.pem"
 ln -s "$release" "$root/current"
fi
if [[ $op == install ]];then install -m 700 "$release/tools/panel-menu.sh" "$root/fastcat";fi
if ! bash "$release/tools/stack.sh" "$op" "$name";then
 echo "Failed. Retained settings. Inspect $release and $root/fastcat status before retry." >&2
 exit 1
fi
if [[ $op == upgrade ]];then
 ln -s "$release" "$tmp/active"
 mv -Tf "$tmp/active" "$root/current"
fi
install -m 700 "$release/tools/panel-menu.sh" "$root/.fastcat.next"
mv -f "$root/.fastcat.next" "$root/fastcat"
if [[ $EUID == 0 && "$root" == "/opt/fastcat/$name" ]];then
  mkdir -p /usr/local/bin
  for link in "/usr/local/bin/fastcat-$name" /usr/local/bin/fastcat;do
    if [[ ! -e $link && ! -L $link ]];then ln -s "$root/fastcat" "$link";fi
    if [[ $(readlink "$link" || :) == "$root/fastcat" ]];then echo "管理命令 ${link##*/}";fi
  done
fi
# Wait for the committed manager login without holding the installer lock.
if [[ -f "$root/current/tools/stack-settings.py" && -s "$root/.local/stacks/$name/api.env" ]];then
 cat >"$root/finish-setup" <<'SH'
#!/usr/bin/env bash
set -eu
umask 077
cd "$(dirname "$0")"
name=${PWD##*/}
exec 7>.setup-lock
flock -n 7 || exit 0
while [[ ! -f .setup-complete && -f ".local/stacks/$name/current" ]];do
  if flock -n -E 75 .install-lock bash current/tools/stack.sh finalize "$name";then touch .setup-complete;exit 0
  else code=$?;fi
  if [[ $code == 75 ]];then sleep 15;else echo "初始化暂未完成，稍后自动重试";sleep 120;fi
done
SH
 chmod 700 "$root/finish-setup"
 if [[ "$EUID" == 0 && "$root" == "/opt/fastcat/$name" && -d /run/systemd/system ]];then
   unit="fastcat-init-$name.service"
   cat >"/etc/systemd/system/$unit" <<UNIT
[Unit]
Description=FastCat first manager login and local snapshot ($name)
After=docker.service
ConditionPathExists=$root/finish-setup
ConditionPathExists=!$root/.setup-complete
[Service]
Type=simple
ExecStart=$root/finish-setup
Restart=on-failure
RestartSec=60
[Install]
WantedBy=multi-user.target
UNIT
   systemctl daemon-reload
   systemctl enable "$unit"
   systemctl restart "$unit"
 else
   nohup "$root/finish-setup" 9>&- </dev/null >>"$root/initialization.log" 2>&1 &
 fi
fi
echo "FastCat $version · $root/fastcat status"
if [[ $wizard == yes ]];then
 port=$(cat "$root/.local/stacks/$name/port")
 echo "本机管理地址 http://127.0.0.1:$port/#/console"
 if [[ -n "$domain" ]];then
   printf '%s {\n    reverse_proxy 127.0.0.1:%s\n}\n' "$domain" "$port" > "$root/Caddyfile.example"
   if [[ $quick == yes ]];then
     read -rp "域名已解析到本机，使用独立 Caddy 容器自动申请 HTTPS 并占用 80/443？已有反代请选择 N [y/N] " answer
     if [[ $answer == [yY] ]];then
       if python3 - <<'PORTS'
import socket,sys
for port in (80,443):
    with socket.socket() as s:
        try: s.bind(("",port))
        except OSError: sys.exit("端口不可用，跳过 Caddy")
PORTS
       then
       if docker run -d --restart unless-stopped --network host --name "fcp-$name-https" \
         -v "$root/Caddyfile.example:/etc/caddy/Caddyfile:ro" -v "fcp-${name}_certs:/data" caddy:2-alpine &&
         curl --noproxy '*' --resolve "$domain:443:127.0.0.1" -fsS --max-time 5 --retry 20 --retry-delay 3 --retry-max-time 65 --retry-all-errors "https://$domain/v1/ready" >/dev/null;then
         auto_https=yes
         echo "HTTPS 已验证 https://$domain/#/console"
       else
         echo "HTTPS 尚未验证，请检查域名、端口及 docker logs fcp-$name-https"
       fi
       fi
     fi
   fi
   if [[ $auto_https == no ]];then echo "请解析域名并将 $root/Caddyfile.example 合入 Caddy 配置，启用后访问 https://$domain/#/console";fi
 fi
 echo "创建管理员。如需重试请运行 $root/fastcat manager"
 bash "$release/tools/stack.sh" manager "$name"
 echo "首次登录后自动停用初始化凭据并备份，可在系统设置 → 数据库备份查看结果。"
elif [[ $op == install ]];then echo "Create a named administrator: $root/fastcat manager";fi
