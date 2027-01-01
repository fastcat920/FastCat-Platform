#!/usr/bin/env bash
# Keep the entire bootstrap in one function so incomplete downloads fail closed.
fastcat_panel_bootstrap() (
  set -euo pipefail
  umask 077
  local repo=fastcat920/FastCat-Platform dir url
  fail() { echo "$*" >&2; exit 1; }
  has() { command -v "$1" >/dev/null 2>&1; }
  platform() {
    case "$1:$2" in
      ubuntu:22.04|ubuntu:24.04|debian:12|debian:13) family=apt; distro=$1 ;;
      centos:9|centos:10|rocky:9|rocky:10|almalinux:9|almalinux:10) family=dnf; distro=centos ;;
      rhel:9|rhel:10) family=dnf; distro=rhel ;;
      *) fail "此系统暂不支持自动安装依赖，请预装 Docker、Compose 和基础工具后重试" ;;
    esac
  }
  architecture() {
    case "$1" in
      x86_64|amd64) arch=amd64 ;;
      aarch64|arm64) arch=arm64 ;;
      *) fail "暂不支持架构 $1，仅支持 AMD64 和 ARM64" ;;
    esac
  }
  compose_ready() {
    local -a cmd
    if docker compose version >/dev/null 2>&1; then cmd=(docker compose)
    elif docker-compose version >/dev/null 2>&1; then cmd=(docker-compose)
    else return 1; fi
    "${cmd[@]}" up --help 2>/dev/null | grep -w -- --wait >/dev/null
  }
  prepare() (
    local site=${1:-prod} arch family distro pair pkg
    local -a base=() engine=()
    [[ $(uname -s) == Linux && -t 0 ]] || fail "请在 Linux 交互终端运行"
    architecture "$(uname -m)"
    [[ $site =~ ^[a-z][a-z0-9-]{2,30}$ ]] || fail "无效站点名"
    site=${FCP_PANEL_HOME:-/opt/fastcat}/$site
    [[ ! -e "$site/current" && ! -e "$site/.local" ]] || fail "站点已存在，请使用 upgrade"
    echo "FastCat Panel · Linux $arch"
    for pair in curl:curl python3:python3 openssl:openssl flock:util-linux tar:tar sha256sum:coreutils; do
      has "${pair%:*}" || base+=("${pair#*:}")
    done
    has docker || engine+=(docker-ce docker-ce-cli containerd.io docker-buildx-plugin)
    compose_ready || engine+=(docker-compose-plugin)
    if (( ${#base[@]} + ${#engine[@]} )); then
      [[ $EUID == 0 && -r /etc/os-release ]] || fail "请使用 root 安装缺失依赖：${base[*]-} ${engine[*]-}"
      . /etc/os-release
      if [[ $ID == ubuntu ]]; then platform "$ID" "$VERSION_ID"; else platform "$ID" "${VERSION_ID%%.*}"; fi
      umask 022
      echo "${PRETTY_NAME:-$ID} · 缺少或需升级：${base[*]-} ${engine[*]-}"
      read -rp "允许安装依赖并在需要时使用 Docker 官方软件源？[y/N] " answer
      [[ $answer == [yY] ]] || fail "安装已取消"
      if [[ $family == apt ]]; then
        apt-get update
        apt-get install -y --no-remove ca-certificates ${base[@]+"${base[@]}"}
        if (( ${#engine[@]} )); then
          if has docker && ! dpkg-query -W -f='${Status}' docker-ce-cli 2>/dev/null | grep -q 'install ok installed'; then
            case "$ID" in
              ubuntu) engine=(docker-compose-v2) ;;
              debian) [[ $VERSION_ID == 13 ]] || fail "请先为现有 Docker 安装支持 --wait 的 Compose 插件"; engine=(docker-compose) ;;
            esac
          elif ! apt-cache show docker-ce 2>/dev/null | grep '^Package: docker-ce$' >/dev/null; then
            local suite
            case "$ID:$VERSION_ID" in
              ubuntu:22.04) suite=jammy ;; ubuntu:24.04) suite=noble ;;
              debian:12) suite=bookworm ;; debian:13) suite=trixie ;;
            esac
            install -d -m 0755 /etc/apt/keyrings
            curl -q --proto '=https' -fsS "https://download.docker.com/linux/$distro/gpg" -o "$dir/docker.asc"
            install -m 0644 "$dir/docker.asc" /etc/apt/keyrings/fastcat-docker.asc
            echo "deb [arch=$arch signed-by=/etc/apt/keyrings/fastcat-docker.asc] https://download.docker.com/linux/$distro $suite stable" >/etc/apt/sources.list.d/fastcat-docker.list
            apt-get update
          fi
          apt-get install -y --no-remove "${engine[@]}"
        fi
      else
        dnf install -y ca-certificates ${base[@]+"${base[@]}"}
        if (( ${#engine[@]} )); then
          if ! dnf repolist --enabled | grep -E '^docker-ce-stable[[:space:]]' >/dev/null; then
            dnf install -y dnf-plugins-core
            dnf config-manager --add-repo "https://download.docker.com/linux/$distro/docker-ce.repo"
          fi
          dnf install "${engine[@]}"
        fi
      fi
      for pkg in curl python3 openssl flock tar sha256sum docker; do has "$pkg" || fail "缺少 $pkg"; done
      compose_ready || fail "Docker Compose 需要支持 up --wait"
    fi
    if ! docker info >/dev/null 2>&1; then
      [[ $EUID == 0 ]] && has systemctl || fail "请先启动 Docker 并检查访问权限"
      read -rp "启动 Docker 并设置开机自启？[y/N] " answer
      [[ $answer == [yY] ]] || fail "安装已取消"
      systemctl enable --now docker
      docker info >/dev/null || fail "Docker 不可用，请检查服务和访问权限"
    fi
  )
  dir=$(mktemp -d)
  trap 'rm -rf "$dir"' EXIT
  if [[ ${1:-} != --verify-only ]]; then prepare "${1:-prod}"; fi
  for tool in curl openssl python3; do
    command -v "$tool" >/dev/null || { echo "缺少 $tool，请先安装" >&2; exit 1; }
  done
  cat >"$dir/release.pem" <<'KEY'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAuCxzOdkJ5q2xaK+Az0MF
xbXbi1g/pZnaMsELzRAtZ3CWo+ZbgqRRRxRc8BPOKEJy1ZXgKx0u1R8WZJZcA8MO
BlxZeOb/vRFn6U9Ms8amajEwypEKnLfVk6UcCZeD4oo3R+TgAI5QZyY2Ihwu0KF7
ZURA56BTjKi2MPkis8WodmKVLzgsJnR7IgagROEoCZ4rotQ/tsr/UTFWs3trk00O
DhFa/SU4G3td4JXnz72R8vW7pe5ulp9Ene/x5Ypr4rAce3RxjCsOzxmZn4JGeAru
qMASj+wPAhs6Qn5QEf9HeGAvLib/b2YRpJC9S9xd+ZmxIfcRKIXZX+tU+olb8w2T
O3kO90ECaAu66H2f9292JcuZ6hrsKHRRB6985VClLfkPC25jMdVhjYPbGegvsWu1
dEgx/+EYKGw2WNX8fMCOS0QcRFTn7EMLTzpeNKlyQ23/C/M7zTbA01wkADSZbjVv
HK7yUjNlD6DSBPzSat0eziU8lDkVti0d0sv7lDyj6MhdAgMBAAE=
-----END PUBLIC KEY-----
KEY
  fetch() {
    curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 3 --connect-timeout 15 --max-time 90 "$1" -o "$2"
  }
  if [[ -z ${FCP_PANEL_VERSION:-} ]]; then
    fetch "https://api.github.com/repos/$repo/releases?per_page=100" "$dir/releases"
    FCP_PANEL_VERSION=$(python3 -I - "$dir/releases" <<'PY'
import json, re, sys
with open(sys.argv[1]) as source:
    versions = [r["tag_name"][7:] for r in json.load(source)
                if not r["draft"] and not r["prerelease"]
                and re.fullmatch(r"panel-v[0-9]+\.[0-9]+\.[0-9]+", r["tag_name"])]
if not versions:
    sys.exit("未找到面板稳定版")
print(max(versions, key=lambda v: tuple(map(int, v.split(".")))))
PY
)
  fi
  [[ $FCP_PANEL_VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $FCP_PANEL_VERSION != 0.1.0 ]] || { echo "请选择支持 quick 的面板版本" >&2; exit 1; }
  export FCP_PANEL_VERSION
  url="https://github.com/$repo/releases/download/panel-v$FCP_PANEL_VERSION"
  echo "正在验证 FastCat Panel $FCP_PANEL_VERSION 安装器"
  for file in install-panel.sh install-panel.sh.sig; do
    fetch "$url/$file" "$dir/$file"
  done
  openssl dgst -sha256 -verify "$dir/release.pem" -signature "$dir/install-panel.sh.sig" "$dir/install-panel.sh" ||
    { echo "安装器验签失败，已停止" >&2; exit 1; }
  if [[ ${1:-} == --verify-only ]]; then exit 0; fi
  if [[ -z ${FCP_OSS_BOOTSTRAP:-} && -s "$PWD/bootstrap.json" ]]; then
    export FCP_OSS_BOOTSTRAP="$PWD/bootstrap.json"
  fi
  bash "$dir/install-panel.sh" quick "${1:-prod}"
)
fastcat_panel_bootstrap "$@"
