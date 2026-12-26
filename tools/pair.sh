#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?requires local fcp_lab}"
: "${PAIR_IP:?provide the private IP on this Mac}"
mkdir -p build
umask 077
base="$(mktemp -d "$PWD/build/pair.XXXXXXXX")"
echo "Lab log folder: $base"
go build -o "$base/pair" ./cmd/pair
"$base/pair" -ip "$PAIR_IP" -out "$base/test.cfg" >"$base/control.log" 2>&1 &
pid=$!
cleanup() {
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  cat "$base/control.log"
}
trap cleanup EXIT
for ((i=0;i<80;i++)); do
  if grep -q 'pair ready' "$base/control.log"; then break; fi
  kill -0 "$pid"
  sleep .25
done
test -s "$base/test.cfg"
bash tools/lab-android.sh "$base/test.cfg" >"$base/android-build.log" 2>&1 &
android=$!
bash tools/lab-apple.sh "$base/test.cfg" >"$base/apple-build.log" 2>&1 &
apple=$!
wait "$apple" || { tail -30 "$base/apple-build.log"; exit 1; }
wait "$android" || { tail -30 "$base/android-build.log"; exit 1; }
id=com.fastcat.platform.lab
sim="${FCP_SIM:-booted}"
adb -d install -r -t build/fcp-lab.apk
xcrun simctl install "$sim" build/DerivedData/Build/Products/Debug-iphonesimulator/FastCatLab.app
xcrun simctl launch --terminate-running-process "$sim" "$id" --accept
adb -d shell am start -S -W -n "$id/.LabActivity"
app="$(xcrun simctl get_app_container "$sim" "$id" data)"
apppid="$(adb -d shell pidof "$id" | tr -d '\r')"
test -n "$apppid"
for ((i=0;i<95;i++)); do
  adb -d logcat --pid="$apppid" -d -s FCPLab:I '*:S' >"$base/android.log"
  if test -r "$app/Documents/result.txt"; then cp "$app/Documents/result.txt" "$base/ios.log"; fi
  if grep -q 'FAIL' "$base/"{ios,android}.log 2>/dev/null; then break; fi
  if grep -q 'PASS Android TCP' "$base/android.log" && grep -q 'PASS iOS TCP' "$base/ios.log"; then break; fi
  sleep 1
done
cat "$base/"{ios,android}.log
if grep -q 'FAIL' "$base/"{ios,android}.log; then exit 1; fi
grep -q 'PASS iOS TCP' "$base/ios.log"
grep -q 'PASS Android TCP' "$base/android.log"
wait "$pid"
trap - EXIT
cat "$base/control.log"
grep -q 'PASS pair accounting' "$base/control.log"
