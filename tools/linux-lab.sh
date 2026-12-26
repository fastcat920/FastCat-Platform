#!/bin/bash
# Run the built Linux CLI and Agent with no network and no host mounts.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p build
temp="$(mktemp -d "$PWD/build/installer.XXXXXXXX")"
trap 'rm -rf -- "$temp"' EXIT
mkdir -p "$temp/lab"
go build -trimpath -o "$temp/fastcat" ./cmd/fastcat
arch=$(docker info --format '{{.Architecture}}')
case "$arch" in
 arm64|aarch64) arch=arm64;;
 amd64|x86_64) arch=amd64;;
 *) echo 'unsupported test architecture'; exit 1;;
esac
CGO_ENABLED=0 GOARCH="$arch" GOOS=linux go build -trimpath -o "$temp/lab/" ./cmd/agent ./cmd/fastcat
CGO_ENABLED=0 GOARCH="$arch" GOOS=linux go build -trimpath -ldflags '-s -w' -o "$temp/lab/next" ./cmd/agent
# A signed program without the Agent self-test simulates a broken update.
cp "$temp/lab/fastcat" "$temp/lab/fault"
seed=$(openssl rand -hex 32)
build=0
export_key=(-export-public "$temp/lab/pub")
for binary in agent next fault; do
 build=$((build+1))
 printf '%s\n' "$seed" | "$temp/fastcat" sign -component agent -version 0.1.0 -build "$build" -os linux -arch "$arch" -file "$temp/lab/$binary" "${export_key[@]}" >"$temp/lab/$binary.json"
 export_key=(-export-public "")
done
unset seed
cat > "$temp/lab/verify.sh" <<'SH'
set -eu
cd /tmp/lab
root=/tmp/staged
install_build() {
 ./fastcat install -stage -dir "$root" -public-key pub -file "$1" -manifest "$1.json"
}
install_build agent
cmp "$root/agent" agent
install_build next
cmp "$root/agent" next
if install_build fault; then exit 10; fi
cmp "$root/agent" next
./fastcat rollback -stage -dir "$root" -public-key pub
cmp "$root/agent" agent
if install_build next; then exit 11; fi
"$root/agent" -self-test
echo 'PASS Linux offline signed install, upgrade, failed self-test recovery, rollback and downgrade prevention'
SH
COPYFILE_DISABLE=1 tar -C "$temp" -cf - lab | docker run --pull=never --rm -i --network=none --read-only --user 65534:65534 --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=256m,mode=1777 --entrypoint /bin/sh postgres:17-alpine -ec 'cd /tmp && tar -xf - && sh lab/verify.sh'
