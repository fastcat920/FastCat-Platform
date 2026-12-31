#!/usr/bin/env bash
# Run a trusted copy of this installer with a separately trusted release key.
set -euo pipefail
umask 077
die(){ echo "$*" >&2; exit 1; }
wizard=no
op=${1:-install}
case "$op" in
 help|-h|--help)
   echo "setup [站点] 交互安装 | check [站点] 首次安装预检 | install [站点] 非交互安装 | upgrade [站点] 升级"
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
       read -rp "客户端配套 bootstrap.json 文件路径 " FCP_OSS_BOOTSTRAP
     fi
     if [[ -z ${FCP_PANEL_PUBLIC_KEY:-} && ! -s "$here/release.pem" ]];then
       read -rp "已核验的面板发布公钥路径 " FCP_PANEL_PUBLIC_KEY
     fi
   fi
   key=${FCP_PANEL_PUBLIC_KEY:-$here/release.pem}
   [[ -s "$key" ]] || die "缺少可信发布公钥，请指定 FCP_PANEL_PUBLIC_KEY"
   openssl pkey -pubin -in "$key" -noout || die "公钥格式错误"
   if [[ -z ${FCP_PANEL_PUBLIC_KEY:-} || ${wizard:-} == yes ]];then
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
   [[ -s "${FCP_OSS_BOOTSTRAP:-$here/bootstrap.json}" ]] || die "缺少客户端配套 bootstrap.json"
   export FCP_OSS_BOOTSTRAP=$(python3 -c 'import os,sys;print(os.path.abspath(sys.argv[1]))' "${FCP_OSS_BOOTSTRAP:-$here/bootstrap.json}")
   python3 - "$FCP_OSS_BOOTSTRAP" "${FCP_STACK_PORT:-18080}" <<'PY'
import sys,json,socket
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
 "$tmp/app/bin/fcp-config" bootstrap "$FCP_OSS_BOOTSTRAP" >/dev/null
fi
for image in "${FCP_POSTGRES_IMAGE:-postgres:17-alpine}" "${FCP_PHP_IMAGE:-php:8.4-cli-alpine}";do
 docker image inspect "$image" >/dev/null 2>&1 || docker pull "$image"
done
release="$root/releases/$version"
mkdir -p "$root/releases" "$root/.local"
[[ ! -e "$release" ]] || die "Release directory already exists"
ln -s "$root/.local" "$tmp/app/.local"
mv "$tmp/app" "$release"
if [[ $op == install ]];then
 cp "$key" "$root/release.pem"
 ln -s "$release" "$root/current"
 cat >"$root/fastcat" <<'SH'
#!/usr/bin/env bash
set -eu
root=$(cd "$(dirname "$0")" && pwd)
case ${1:-} in
 status|manager|retire-bootstrap|backup|verify-backup|up|down|rollback|agents|build|update-key)
  exec bash "$root/current/tools/stack.sh" "$1" "${root##*/}" "${@:2}";;
 *) echo 'status | manager | retire-bootstrap | backup | verify-backup ID | up | down | rollback | agents DIR | build | update-key';exit 2;;
esac
SH
 chmod 700 "$root/fastcat"
fi
if ! bash "$release/tools/stack.sh" "$op" "$name";then
 echo "Failed. Retained settings. Inspect $release and $root/fastcat status before retry." >&2
 exit 1
fi
if [[ $op == upgrade ]];then
 ln -s "$release" "$tmp/active"
 mv -Tf "$tmp/active" "$root/current"
fi
echo "FastCat $version · $root/fastcat status"
if [[ $wizard == yes ]];then
 port=$(cat "$root/.local/stacks/$name/port")
 echo "本机管理地址 http://127.0.0.1:$port/#/console"
 if [[ -n "$domain" ]];then
   printf '%s {\n    reverse_proxy 127.0.0.1:%s\n}\n' "$domain" "$port" > "$root/Caddyfile.example"
   echo "请解析域名并将 $root/Caddyfile.example 合入 Caddy 配置，启用后访问 https://$domain/#/console"
 fi
 echo "创建管理员。如需重试请运行 $root/fastcat manager"
 "$root/fastcat" manager
 echo "登录成功后运行 $root/fastcat retire-bootstrap，再运行 $root/fastcat backup"
elif [[ $op == install ]];then echo "Create a named administrator: $root/fastcat manager";fi
