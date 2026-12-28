#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
sim=${FCP_IOS_SIM:?}
dir=${FCP_LAB_DIR:?}
app="build/Apple-iphonesimulator/Build/Products/Debug-iphonesimulator/FastCatDesk.app"
cmp "$dir/client.json" "$app/client.json"
python3 - "$dir/client.json" <<'PY'
import json,sys
d=json.load(open(sys.argv[1]))
if not d.get("test_target") or not d["base"].startswith("https://127.0.0.1:"):
    sys.exit("This test requires a loopback experience server. Rebuild both apps with the local fixture.")
PY
user=com.fastcat.platform.mobile
desk=com.fastcat.platform.desk
xcrun simctl install "$sim" "$app"
mkdir -p build/ui
run_exchange(){
  local id="$1" op="$2" cache file
  xcrun simctl terminate "$sim" "$id" >/dev/null 2>&1 || :
  cache="$(xcrun simctl get_app_container "$sim" "$id" data)/Library/Caches"
  mkdir -p "$cache"
  file="$cache/support-test.txt"
  : > "$file"
  if [[ "$op" == claim ]];then
    python3 - "$dir" "$cache" <<'PY'
import os,sys,json,pathlib
os.umask(0o077)
d,c=map(pathlib.Path,sys.argv[1:])
s=json.loads((d/"operators.json").read_text())
(c/"seat-test.json").write_text(json.dumps({"email":"support@example.invalid","password":s["support"]}))
PY
  fi
  xcrun simctl launch "$sim" "$id" -FCPSupportAcceptance "$op" >/dev/null
  for ((i=0;i<32;i++));do
    [[ ! -s "$file" ]] || break
    sleep 1
  done
  cat "$file"
  grep -qx "PASS $op" "$file"
  if [[ "$op" == allow || "$op" == inspect || "$op" == prompt ]];then
    sleep 1
    xcrun simctl io "$sim" screenshot "build/ui/support-$op.png"
  fi
}
run_exchange "$user" ask
run_exchange "$desk" claim
run_exchange "$user" prompt
run_exchange "$user" allow
run_exchange "$desk" inspect
run_exchange "$user" apply
run_exchange "$desk" finish
run_exchange "$user" rate
xcrun simctl terminate "$sim" "$desk" >/dev/null || :
xcrun simctl terminate "$sim" "$user" >/dev/null || :
