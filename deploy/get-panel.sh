#!/usr/bin/env bash
# Keep the entire bootstrap in one function so incomplete downloads fail closed.
fastcat_panel_bootstrap() (
  set -euo pipefail
  umask 077
  local repo=fastcat920/FastCat-Platform dir url
  for tool in curl openssl python3; do
    command -v "$tool" >/dev/null || { echo "缺少 $tool，请先安装" >&2; exit 1; }
  done
  dir=$(mktemp -d)
  trap 'rm -rf "$dir"' EXIT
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
