#!/bin/bash
# Debug only. The operator confirms the installer and any permission dialog.
# Only FCPLocal35 is supported. No app data is cleared or permission bypassed.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ANDROID_SERIAL:?set your FCPLocal35 serial}" "${FCP_BUILD:?supply the lower build number}"
source tools/native-version.sh
[[ "$FCP_BUILD" -lt 2100000000 ]]
mkdir -p build/ui build/native-next
export FCP_LAB_DIR="$PWD/build/native-next/appupgrade-$FCP_BUILD-$$" FCP_MODE=Debug
python3 tools/android-lab-ui.py verify
umask 077
go build -tags fcplab -o build/native-next/upgrade-origin ./cmd/upgrade-lab
build/native-next/upgrade-origin -out "$FCP_LAB_DIR" -version "$FCP_VERSION" -build "$((FCP_BUILD+1))" >build/native-next/origin.log 2>&1 &
pid=$!
port=
finishLab(){
 if [[ -n "$port" ]];then adb reverse --remove "tcp:$port" >/dev/null 2>&1 || :;fi
 kill -TERM $pid 2>/dev/null || :
 wait "$pid" || :
}
trap finishLab EXIT
for ((i=0;i<80;i++));do test -s "$FCP_LAB_DIR/client.json" && break; sleep .2; done
test -s "$FCP_LAB_DIR/client.json"
for build in "$FCP_BUILD" "$((FCP_BUILD+1))";do
 FCP_BUILD=$build bash tools/android.sh "$@" >"build/native-next/upgrade-$build.log" 2>&1 || { tail -12 "build/native-next/upgrade-$build.log";exit 1; }
 cp build/FastCat-native-debug.apk "$FCP_LAB_DIR/$build.apk"
done
mv "$FCP_LAB_DIR/$((FCP_BUILD+1)).apk" "$FCP_LAB_DIR/candidate.apk"
for ((i=0;i<60;i++));do test -s "$FCP_LAB_DIR/port" && break;sleep .2;done
port=$(cat "$FCP_LAB_DIR/port")
adb reverse "tcp:$port" "tcp:$port"
id=com.fastcat.platform.fastcat.local
adb install -r "$FCP_LAB_DIR/$FCP_BUILD.apk"
adb shell am force-stop "$id"
adb shell am start -W -n "$id/com.fastcat.platform.fastcat.MainActivity" >/dev/null
echo "Optional pause and resume controls in $FCP_LAB_DIR"
echo "Waiting for package confirmation in FCPLocal35. Open Download update, confirm Install update and use the system confirmation."
for ((i=0;i<210;i++));do
  if adb shell dumpsys package "$id"|tr -d '\r'|grep -F "versionCode=$((FCP_BUILD+1)) " >/dev/null; then
   echo "PASS Android System update from $FCP_BUILD to $((FCP_BUILD+1))"
   adb shell am start -W -n "$id/com.fastcat.platform.fastcat.MainActivity" >/dev/null
   sleep 4
   adb exec-out screencap -p >build/ui/after-upgrade.png
   exit 0
  fi
  sleep 3
done
exit 1
