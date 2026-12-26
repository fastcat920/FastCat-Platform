# Sourced by test-config-change.sh. No host files are mounted in the GTK lab.
prepare_shared_desktops(){
 case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) host=arm64;;
  amd64|x86_64) host=amd64;;
  *) exit 1;;
 esac
 export FCP_DESKTOP_TMP
 FCP_DESKTOP_TMP=$(mktemp -d "$PWD/build/desktop-accept-XXXXXX")
 gtk_id=''
 trap clean_shared_desktops EXIT
 mkdir -p build/ui
 CGO_ENABLED=0 GOOS=linux GOARCH="$host" go build -trimpath -tags fcplab -ldflags "-X main.packed=e30= -X main.packageVersion=fastcat-version:0.1.0+$FCP_BUILD" -o "$FCP_DESKTOP_TMP/native" ./apps/desktop
 go test -c -tags fcplab -o "$FCP_DESKTOP_TMP/host.test" ./apps/desktop
 gtk_id=$(docker run --rm -d --pull=never --read-only --user postgres --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=256m,mode=1777 --entrypoint /bin/sh "${FCP_GTK_IMAGE:-fcp-gtk-lab:17}" -ec 'exec sleep 900')
 COPYFILE_DISABLE=1 tar -cf - -C "$FCP_DESKTOP_TMP" native -C "$FCP_LAB_DIR" client.json public.json candidate.json | docker exec -i "$gtk_id" sh -ec 'cd /tmp;tar --warning=no-unknown-keyword -xf -;mkdir -m 700 /tmp/runtime /tmp/.X11-unix'
}
exercise_shared_desktops(){
 local mode=$1
 FCP_EXERCISE=$mode "$FCP_DESKTOP_TMP/host.test" -test.v -test.run='^TestSharedDesktop$' -test.timeout=100s
 cp "$FCP_DESKTOP_TMP/$mode.txt" "build/ui/windows-$mode.txt"
 docker exec -i -e FCP_EXERCISE="$mode" -e FCP_EXPECTED_CONFIG="$FCP_EXPECTED_CONFIG" "$gtk_id" dbus-run-session -- sh -es <<'SH'
cd /tmp
export XDG_CACHE_HOME=/tmp/runtime MESA_SHADER_CACHE_DISABLE=true HOME=/tmp/runtime DISPLAY=:98 GTK_A11Y=none GSK_RENDERER=cairo XDG_RUNTIME_DIR=/tmp/runtime
Xvfb :98 -nolisten tcp -screen 0 1140x860x24 >display.log 2>&1 &
screen=$!
trap 'kill "$screen" || true;wait "$screen" || true' EXIT
for i in $(seq 1 40);do
 test -S /tmp/.X11-unix/X98 && break
 sleep 0.2
done
test -S /tmp/.X11-unix/X98
export FCP_NATIVE_FIXTURE=/tmp G_DEBUG=fatal-criticals
timeout 85s ./native
cmp "$FCP_EXPECTED_CONFIG.json" /tmp/test-profile/remote.json
SH
 docker exec "$gtk_id" cat /tmp/test-profile/remote.json | python3 - "$mode" 3<&0 <<'PY'
import os,json,sys,hashlib,pathlib
data=json.load(os.fdopen(3))['document']
assert data['features']['latency']==('number' if sys.argv[1]=='fresh' else 'icon')
digest=hashlib.sha256(b'fastcat/public-config/v1\0'+json.dumps(data,separators=(',',':'),ensure_ascii=False).encode()).hexdigest()
pathlib.Path('build/ui/linux-'+sys.argv[1]+'.txt').write_text('PASS Linux GTK '+sys.argv[1]+' oss='+digest+'\n')
PY
}
clean_shared_desktops(){
 if [[ -n "$gtk_id" ]];then docker stop -t 1 "$gtk_id" >/dev/null || true;fi
 python3 - "$FCP_DESKTOP_TMP" <<'PY'
from pathlib import Path
import shutil,sys
p=Path(sys.argv[1])
if p.parent==Path.cwd()/'build' and p.name.startswith('desktop-accept-') and p.is_dir():
    shutil.rmtree(p)
PY
}
