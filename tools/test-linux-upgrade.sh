#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
image="${FCP_GTK_IMAGE:-fcp-gtk-lab:17}"
case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) host=arm64;;
  x86_64|amd64) host=amd64;;
  *) exit 1;;
esac
mkdir -p build/gtk
dir=$(mktemp -d build/gtk/upgrade-XXXXXX)
trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$dir"' EXIT
mkdir -m 700 "$dir/user" "$dir/release"
# Disposable test key. The seed never goes into the container or executable.
public=$(go run ./cmd/fcp-update-sign -generate "$dir/seed")
printf '%s' "$public" > "$dir/public"
export FCP_APPIMAGE_LAB=1
CGO_ENABLED=0 GOOS=linux GOARCH="$host" go build -tags fcplab -trimpath -o "$dir/experience" ./cmd/experience
for version in 1 2;do
 CGO_ENABLED=0 GOOS=linux GOARCH="$host" go build -trimpath -tags fcplab -ldflags "-s -w -X main.packed=e30= -X main.packageVersion=fastcat-version:0.1.0+$version -X fastcat.local/platform/sdk/remote.DesktopKey=$public" -o "$dir/native" ./apps/desktop
 name=user
 if [[ "$version" == 2 ]];then name=release;fi
 bash tools/appimage.sh "$host" "$dir/native" "$dir/$name/FastCat.AppImage"
done
arch="$host";if [[ "$arch" == amd64 ]];then arch=x64;fi
FCP_UPDATE_PUBLIC_KEY="$public" go run ./cmd/fcp-update-sign -platform linux -arch "$arch" -format appimage -file "$dir/release/FastCat.AppImage" -version 0.1.0 -build 2 < "$dir/seed"
cat >"$dir/test.sh" <<'SH'
set -eu
export XDG_CACHE_HOME=/tmp/runtime MESA_SHADER_CACHE_DISABLE=true HOME=/tmp/runtime DISPLAY=:99 GTK_A11Y=none GSK_RENDERER=cairo XDG_RUNTIME_DIR=/tmp/runtime
mkdir -m 700 "$HOME" /tmp/.X11-unix
initdb -U postgres -A trust -D /tmp/db -E UTF8 --locale=C --no-sync >/dev/null
pg_ctl -D /tmp/db -o "-h 127.0.0.1 -k /tmp" -l /tmp/db.log -w start >/dev/null
createdb -h 127.0.0.1 -U postgres fcp_lab
export FCP_TEST_DB='postgres://postgres@127.0.0.1/fcp_lab?sslmode=disable'
export FCP_NATIVE_FIXTURE=/tmp/fixture
export FCP_EXERCISE=upgrade FCP_UPDATE_PUBLIC_KEY="$(cat /tmp/public)" APPIMAGE_EXTRACT_AND_RUN=1
./experience -ip 127.0.0.1 -out "$FCP_NATIVE_FIXTURE" >fixture.log 2>&1 &
service=$!
Xvfb :99 -nolisten tcp -screen 0 1140x860x24 >display.log 2>&1 &
screen=$!
trap 'kill "$service" "$screen" || true;wait "$service" || true;pg_ctl -D /tmp/db -m fast stop -w >/dev/null' EXIT
for i in $(seq 1 120);do
 test -s "$FCP_NATIVE_FIXTURE/test.json" && test -S /tmp/.X11-unix/X99 && break
 sleep 0.3
done
test -s "$FCP_NATIVE_FIXTURE/test.json" && test -S /tmp/.X11-unix/X99 || { cat fixture.log display.log;exit 1; }
export G_DEBUG=fatal-criticals
cp user/FastCat.AppImage original
timeout 85s ./user/FastCat.AppImage
for i in $(seq 1 130);do
 test -s "$FCP_NATIVE_FIXTURE/reconnected" && break
 sleep 0.4
done
if test "$FCP_LAB_ROLLBACK" = 1;then
 cmp user/FastCat.AppImage original
 result='reverted AND NOT installed'
else
 cmp user/FastCat.AppImage release/FastCat.AppImage
 result='installed AND NOT reverted'
fi
test -s "$FCP_NATIVE_FIXTURE/reconnected"
schema=$(psql "$FCP_TEST_DB" -Atqc "SELECT table_schema FROM information_schema.tables WHERE table_name='desktop_update_devices' LIMIT 1")
test -n "$schema"
test "$(psql "$FCP_TEST_DB" -Atqc "SELECT count(*) FROM \"$schema\".desktop_update_devices WHERE verified AND restored AND $result")" = 1
echo "PASS signed AppImage, $result, VPN restored in release analytics"
SH
for scenario in 0 1;do
COPYFILE_DISABLE=1 tar -C "$dir" -cf - experience user release public test.sh | docker run --rm --pull=never -e FCP_LAB_ROLLBACK="$scenario" --network=none -i --read-only --user postgres --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=1024m,mode=1777 --entrypoint /bin/sh "$image" -ec 'cd /tmp && tar --warning=no-unknown-keyword -xf - && dbus-run-session -- sh test.sh'
done
