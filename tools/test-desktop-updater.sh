#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
case "$(docker info --format '{{.Architecture}}')" in
 aarch64|arm64) arch=arm64;;
 x86_64|amd64) arch=amd64;;
 *) exit 2;;
esac
mkdir -p build/native
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o build/native/updater.test ./internal/desktopupdate
docker run --rm --pull=never --network=none --read-only --user postgres --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=600m,mode=1777 -i --entrypoint /bin/sh "${FCP_GTK_IMAGE:-fcp-gtk-lab:17}" -ec 'cd /tmp && cat >updater.test && chmod 700 updater.test && ./updater.test -test.v -test.timeout=90s' < build/native/updater.test
