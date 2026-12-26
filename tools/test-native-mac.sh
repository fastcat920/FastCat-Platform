#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_LAB_DIR:?set isolated environment}"
export FCP_BUILD="${FCP_BUILD:-1}"
bundle=build/Apple-macosx/Build/Products/Debug/FastCatMac.app
cmp "$FCP_LAB_DIR/client.json" "$bundle/Contents/Resources/client.json"
test "$(plutil -extract CFBundleVersion raw "$bundle/Contents/Info.plist")" = "$FCP_BUILD"
codesign --verify --deep --strict "$bundle"
python3 - "$bundle" "${1:-fresh}" <<'PY'
import os,pathlib,subprocess,sys,json,hashlib
bundle,step=sys.argv[1:]
d=json.load(open(os.environ['FCP_LAB_DIR']+'/'+os.getenv('FCP_EXPECTED_CONFIG','public')+'.json'))['document']
digest=hashlib.sha256(b'fastcat/public-config/v1\0'+json.dumps(d,separators=(',',':'),ensure_ascii=False).encode()).hexdigest()
args=[bundle+'/Contents/MacOS/FastCatMac','-FCPAcceptance']
if step=='resume':args+=['-FCPResume']
p=subprocess.run(args,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=65)
out=p.stdout.decode(errors='replace')
prefix=os.environ['FCP_BUILD']+' '
lines=[s for s in out.splitlines() if s.startswith((prefix+'PASS ',prefix+'FAIL '))]
print(*lines)
if p.returncode or lines!=[prefix+'PASS '+step+' paid=1 devices=1 diagnose=ok quic_echo=ok oss='+digest]:
 sys.exit('macOS native test failed '+str(p.returncode))
pathlib.Path('build/ui').mkdir(exist_ok=True)
pathlib.Path('build/ui/macos-'+step+'.txt').write_text(lines[0]+'\n')
PY
