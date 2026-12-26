#!/bin/bash
# Operate only on the standalone debug app using a private lab fixture.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_LAB_DIR:?set test environment}" "${FCP_BUILD:?set build number}"
step=${1:-fresh}
case "$step" in fresh|resume) ;; *) exit 2;;esac
cmp "$FCP_LAB_DIR/client.json" build/android-assets/client.json
id=com.fastcat.platform.fastcat.local
apk=build/FastCat-native-debug.apk
test "$(adb get-state)" = device
digest=$(python3 - "$FCP_LAB_DIR/${FCP_EXPECTED_CONFIG:-public}.json" "$apk" <<'PY'
import sys,json,zipfile,hashlib,pathlib
p=pathlib.Path(sys.argv[1])
z=zipfile.ZipFile(sys.argv[2])
assert z.read("assets/client.json")==p.with_name("client.json").read_bytes()
assert json.loads(z.read("assets/client.json"))["test_target"]
assert all("libflutter.so" not in n and "flutter_assets" not in n for n in z.namelist())
d=json.loads(p.read_text())["document"]
print(hashlib.sha256(b'fastcat/public-config/v1\0'+json.dumps(d,separators=(',',':'),ensure_ascii=False).encode()).hexdigest())
PY
)
if [[ ${FCP_NO_INSTALL:-0} != 1 ]];then adb install -r "$apk";fi
adb shell am force-stop "$id"
# A previous launch of the same build must not satisfy this launch's check.
adb shell "run-as $id sh -c 'if test -e cache/native-lab.txt; then mv cache/native-lab.txt cache/native-lab.prev; fi'"
adb shell am start -W -n "$id/com.fastcat.platform.fastcat.MainActivity" --es fcp_test "$step" >/dev/null
mkdir -p build/ui
for ((i=0; i<85; i++));do
 out=$(adb shell run-as "$id" cat cache/native-lab.txt 2>/dev/null | tr -d '\r' || :)
 if ((i >= 4)) && [[ -z "$out" ]] && ! adb shell pidof "$id" >/dev/null 2>&1; then
  echo "Android debug application exited before the acceptance report" >&2
  exit 1
 fi
 if [[ "$out" == "$FCP_BUILD FAIL "* ]];then echo "$out";exit 1;fi
 if [[ "$out" == "$FCP_BUILD PASS $step paid=1 devices=1 diagnose=ok support=ok quic_echo=ok oss=$digest" ]];then
  echo "$out" | tee "build/ui/android-$step.txt"
  exit 0
 fi
 sleep 1
done
echo "No matching Android report for build $FCP_BUILD"
exit 1
