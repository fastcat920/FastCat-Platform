#!/bin/bash
# Requires a dedicated adb device, test simulators and matching debug apps.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_LAB_DIR:?start cmd/experience first}" "${FCP_BUILD:?set the build number}"
test -s "$FCP_LAB_DIR/candidate.json"
if [[ ${FCP_RUN_DESKTOP:-0} == 1 ]];then
 source tools/shared-desktop.sh
 prepare_shared_desktops
fi
exercise(){
 local step=$1 platform
 if [[ ${FCP_RUN_DESKTOP:-0} == 1 ]];then exercise_shared_desktops "$step";fi
 bash tools/test-native-android.sh "$step"
 for platform in iphonesimulator appletvsimulator;do
   bash tools/test-apple.sh "$platform" "$step"
 done
 bash tools/test-native-mac.sh "$step"
 python3 - "$step" <<'PY'
from pathlib import Path
import os,sys
hosts=['android','macos','iphonesimulator','appletvsimulator']
if os.getenv('FCP_RUN_DESKTOP')=='1': hosts.extend(['linux','windows'])
hashes=[Path('build/ui/'+host+'-'+sys.argv[1]+'.txt').read_text().strip().split('oss=')[-1] for host in hosts]
assert len(set(hashes))==1 and len(hashes[0])==64
print('PASS',len(hosts),'targets',sys.argv[1],hashes[0])
PY
}
export FCP_EXPECTED_CONFIG=public FCP_NO_INSTALL=0
exercise fresh
node apps/web/test/promote.mjs
export FCP_EXPECTED_CONFIG=candidate FCP_NO_INSTALL=1
exercise resume
echo 'PASS same installed apps, automatic signed refresh before manual checks'
