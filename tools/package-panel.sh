#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?supply version e.g. 1.0.0}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 2
dest="$PWD/build/panel-$version"
mkdir -p "$dest"
stage=$(mktemp -d "$dest/stage.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage"/{bin,deploy/control,tools}
printf '%s\n' "$version" >"$stage/PANEL_VERSION"
cp tools/panel-menu.sh tools/stack{.sh,-settings.py,-backup.py} "$stage/tools/"
cp deploy/control/{Dockerfile,compose.yaml,compose.gtm.yaml,init.sql,worker.sql,inventory.sql,verify-backup.sh} "$stage/deploy/control/"
go run ./cmd/contracts -check
(cd apps/web; test -d node_modules || npm ci --ignore-scripts --no-fund --no-audit; npm run build)
for arch in amd64 arm64;do
  echo "$arch" >"$stage/bin/arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -mod=readonly -tags web -ldflags="-s -w" -trimpath -o "$stage/bin/" ./cmd/server ./cmd/worker ./cmd/fcp-config
  COPYFILE_DISABLE=1 tar -C "$stage" -czf "$dest/fastcat-server-linux-$arch.tar.gz" PANEL_VERSION bin deploy tools
done
cd "$dest"
if command -v sha256sum >/dev/null;then sha256sum fastcat-server-linux-*.tar.gz >SHA256SUMS
else shasum -a 256 fastcat-server-linux-*.tar.gz >SHA256SUMS;fi
cat SHA256SUMS
