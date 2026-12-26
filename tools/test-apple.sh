#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
sdk=${1:?select iphonesimulator or appletvsimulator}
case "$sdk" in
iphonesimulator) app=FastCat;id=com.fastcat.platform.mobile;sim=${FCP_IOS_SIM:?supply iOS test simulator ID};;
appletvsimulator) app=FastCatTV;id=com.fastcat.platform.tv;sim=${FCP_TV_SIM:?supply tvOS test simulator ID};;
*) exit 2;;
esac
build=${FCP_BUILD:-1}
test -s "${FCP_LAB_DIR:?}/client.json"
path="build/Apple-$sdk/Build/Products/Debug-$sdk/$app.app"
cmp "$FCP_LAB_DIR/client.json" "$path/client.json"
test "$(plutil -extract CFBundleVersion raw "$path/Info.plist")" = "$build"
xcrun simctl bootstatus "$sim" -b > "build/boot-$sdk.log"
xcrun simctl terminate "$sim" "$id" >/dev/null 2>&1 || :
if [[ ${FCP_NO_INSTALL:-0} != 1 ]];then xcrun simctl install "$sim" "$path";fi
data=$(xcrun simctl get_app_container "$sim" "$id" data)
report="$data/Library/Caches/fastcat-acceptance.txt"
args=(-FCPAcceptance)
action=fresh
if [[ "${2:-}" == resume ]];then
  args+=(-FCPResume)
  action=resume
fi
if [[ -e "$report" ]];then mv "$report" "$report.prev";fi
xcrun simctl launch "$sim" "$id" "${args[@]}"
for ((i=0; i<90; i++));do
  if [[ -f "$report" ]] && grep -Eq " (PASS|FAIL) " "$report"; then break;fi
  sleep 1
done
mkdir -p build/ui
xcrun simctl io "$sim" screenshot "build/ui/$sdk-$action.png"
if [[ ! -f "$report" ]];then echo "Missing simulator result";exit 1;fi
cat "$report"
digest=$(python3 - "$FCP_LAB_DIR/${FCP_EXPECTED_CONFIG:-public}.json" <<'PY'
import sys, json, hashlib
d=json.load(open(sys.argv[1]))['document']
print(hashlib.sha256(b'fastcat/public-config/v1\0'+json.dumps(d,separators=(',',':'),ensure_ascii=False).encode()).hexdigest())
PY
)
grep -q "^$build PASS $action paid=1 devices=1 diagnose=ok quic_echo=ok oss=$digest$" "$report"
cp "$report" "build/ui/$sdk-$action.txt"
