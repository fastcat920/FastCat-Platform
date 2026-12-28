#!/bin/bash
# Requires a fresh cmd/experience fixture and an isolated FCPLocal35 emulator.
# Uses the normal system VPN consent dialog. Never targets a physical device.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ANDROID_SERIAL:?select emulator}" "${FCP_LAB_DIR:?dedicated private fixture}" "${FCP_BUILD:?test build}"
python3 tools/android-lab-ui.py verify
test -s "$FCP_LAB_DIR/test.json"
test -s "$FCP_LAB_DIR/candidate.json"
export FCP_OS_PROBE=1 FCP_MODE=Debug
app=com.fastcat.platform.fastcat.local
probe=com.fastcat.platform.osprobe
run_probe(){
 local expected="PASS no VPN" result
 if [[ "$1" == up ]];then expected="PASS DNS A AAAA TCP4 UDP4 TCP6 UDP6";fi
 result=$(adb shell am instrument -w -e state "$1" "$probe/.Probe" |tr -d '\r')
 echo "$result"
 grep -qFx "INSTRUMENTATION_RESULT: fcp=$expected" <<<"$result"
 grep -qFx "INSTRUMENTATION_CODE: -1" <<<"$result"
}
bash tools/android.sh :osprobe:assembleDebug "$@"
adb install -r apps/android/osprobe/build/outputs/apk/debug/osprobe-debug.apk
run_probe down
bash tools/test-native-android.sh fresh
# Exercise the normal launcher after the scripted account setup. The lab
# activity may still own a receipt dialog or be finishing its last screen.
adb shell am force-stop "$app"
adb shell am start -W -n "$app/com.fastcat.platform.fastcat.MainActivity" >/dev/null
# Stop our own test VPN even if the probe times out.
trap 'adb shell am force-stop "$app" >/dev/null' EXIT
python3 tools/android-lab-ui.py lines
python3 tools/android-lab-ui.py connect
python3 tools/android-lab-ui.py modes
python3 tools/android-lab-ui.py lines
run_probe up
adb exec-out screencap -p >build/ui/android-vpn-connected.png
if [[ "${FCP_BG_CHECK:-0}" == 1 ]];then
 # Read the length only. The signed cache is stored with an IV and a GCM tag.
 check_size(){
   local expected actual
   expected=$(wc -c <"$FCP_LAB_DIR/$1.json")
   actual=$(adb shell run-as "$app" stat -c %s no_backup/remote |tr -d '\r')
   [[ "$actual" = "$((expected+28))" ]]
 }
 check_size public
 if check_size candidate;then echo 'Ambiguous cache length' >&2;exit 1;fi
 adb shell input keyevent KEYCODE_HOME
 node apps/web/test/promote.mjs
 start=$SECONDS
 until check_size candidate;do
   (( SECONDS-start < 360 )) || exit 1
   sleep 5
 done
 echo "PASS background signed cache changed in $((SECONDS-start))s"
 run_probe up
 adb shell am start -W -n "$app/com.fastcat.platform.fastcat.MainActivity" >/dev/null
fi
python3 tools/android-lab-ui.py disconnect
run_probe down
adb exec-out screencap -p >build/ui/android-vpn-disconnected.png
if [[ "${FCP_BG_CHECK:-0}" == 1 ]];then
 FCP_NO_INSTALL=1 FCP_EXPECTED_CONFIG=candidate bash tools/test-native-android.sh resume
 FCP_EXPECTED_CONFIG=candidate python3 tools/android-lab-ui.py lines
fi
echo "PASS Android OS VPN cross-UID flow and disconnect"
