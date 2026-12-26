#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
image="${FCP_GTK_IMAGE:-fcp-gtk-lab:17}"
case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) host=arm64;;
  x86_64|amd64) host=amd64;;
  *) exit 1;;
esac
dir=build/gtk/checks
mkdir -p "$dir"
export CGO_ENABLED=0 GOOS=linux GOARCH="$host"
go build -trimpath -o "$dir/experience" ./cmd/experience
for version in 1 2; do
 go build -trimpath -tags fcplab -ldflags "-X main.packed=e30= -X main.packageVersion=fastcat-version:0.1.0+$version" -o "$dir/native-$version" ./apps/desktop
done
cat >"$dir/test.sh" <<'SH'
set -eu
export XDG_CACHE_HOME=/tmp/runtime MESA_SHADER_CACHE_DISABLE=true HOME=/tmp/runtime DISPLAY=:99 GTK_A11Y=none GSK_RENDERER=cairo XDG_RUNTIME_DIR=/tmp/runtime
mkdir -m 700 "$HOME" /tmp/.X11-unix
initdb -U postgres -A trust -D /tmp/db -E UTF8 --locale=C --no-sync >/dev/null
pg_ctl -D /tmp/db -o "-h 127.0.0.1 -k /tmp" -l /tmp/db.log -w start >/dev/null
createdb -h 127.0.0.1 -U postgres fcp_lab
export FCP_TEST_DB='postgres://postgres@127.0.0.1/fcp_lab?sslmode=disable'
export FCP_NATIVE_FIXTURE=/tmp/fixture
export FCP_TEST_ANNOUNCEMENTS=1
./experience -test-offers -ip 127.0.0.1 -out "$FCP_NATIVE_FIXTURE" >fixture.log 2>&1 &
service=$!
Xvfb :99 -nolisten tcp -screen 0 1140x860x24 >display.log 2>&1 &
screen=$!
trap 'kill "$service" "$screen" || true;wait "$service" || true;pg_ctl -D /tmp/db -m fast stop -w >/dev/null' EXIT
for i in $(seq 1 120);do
 test -s "$FCP_NATIVE_FIXTURE/client.json" && test -S /tmp/.X11-unix/X99 && break
 sleep 0.3
done
test -s "$FCP_NATIVE_FIXTURE/client.json" && test -S /tmp/.X11-unix/X99 || { cat fixture.log display.log;exit 1; }
export G_DEBUG=fatal-criticals
FCP_EXERCISE=fresh timeout 75s ./native-1
cmp "$FCP_NATIVE_FIXTURE/public.json" "$FCP_NATIVE_FIXTURE/test-profile/remote.json"
FCP_EXERCISE=resume timeout 75s ./native-2
cmp "$FCP_NATIVE_FIXTURE/public.json" "$FCP_NATIVE_FIXTURE/test-profile/remote.json"
SH
COPYFILE_DISABLE=1 tar -C "$dir" -cf - experience native-1 native-2 test.sh | docker run --rm --pull=never --network=none -i --read-only --user postgres --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=700m,mode=1777 --entrypoint /bin/sh "$image" -ec 'cd /tmp && tar --warning=no-unknown-keyword -xf - && dbus-run-session -- sh test.sh'
