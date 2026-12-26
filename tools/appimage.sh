#!/bin/bash
# Build an AppImage from the Go GTK client. The builder runs offline as an
# unprivileged user inside the project's local Linux validation image.
set -euo pipefail
cd "$(dirname "$0")/.."
arch=${1:?amd64 or arm64}
case "$arch" in arm64) target=aarch64;; amd64) target=x86_64;; *) exit 2;; esac
case "$(docker info --format '{{.Architecture}}')" in
  arm64|aarch64) host=aarch64;;
  x86_64|amd64) host=x86_64;;
  *) exit 2;;
esac
if [[ $# -eq 1 ]];then
 : "${FCP_UPDATE_PUBLIC_KEY:?set FastCat public update key}"
 bash tools/desktop.sh linux "$arch"
 sourcefile="build/native/linux-$arch/FastCat"
 output="build/native/linux-$arch/FastCat.AppImage"
elif [[ $# -eq 3 && "${FCP_APPIMAGE_LAB:-}" == 1 ]];then
 sourcefile=$2
 output=$3
else
 exit 2
fi
[[ ! -L "$sourcefile" && -s "$sourcefile" && ! -L "$output" && ! -e "$output.fcp.json" ]] || { echo 'Missing binary or existing signed release' >&2; exit 1; }
tools=${FCP_APPIMAGE_TOOLS:-build/appimage-lab}
mkdir -p "$tools"
# Pinned release assets. A changed continuous build requires an explicit
# checksum review, never trust new content based on an asset name.
acquire() {
 local repo=$1 name=$2 hash=$3
 if [[ ! -f "$tools/$name" ]];then
  curl --proto '=https' --proto-redir '=https' -fsSL --max-time 150 -o "$tools/$name.part" "https://github.com/AppImage/$repo/releases/download/continuous/$name"
  echo "$hash  $tools/$name.part"|shasum -a 256 -c - >&2
  mv "$tools/$name.part" "$tools/$name"
 fi
 echo "$hash  $tools/$name"|shasum -a 256 -c - >&2
}
if [[ "$host" == aarch64 ]];then
 acquire appimagetool appimagetool-aarch64.AppImage d6a061996de690434996c2a523eafedd0a23780aaf02d69ce364537e71607e94
else
 acquire appimagetool appimagetool-x86_64.AppImage e8c1169c4af66c3184d7ee110713d4be04befe671fa358e2c1591ee840553b03
fi
if [[ "$target" == aarch64 ]];then
 acquire type2-runtime runtime-aarch64 9a72a744d221576c9347ec074243acc5c3c7568896b12714e0e82e9f0bf47900
else
 acquire type2-runtime runtime-x86_64 617aa77314d57c8b8e4fae9c3f0b35af7b30d5529cb69e98f64f92510ed98a46
fi
work=$(mktemp -d build/appimage-work-XXXXXX)
trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$work"' EXIT
mkdir -p "$work/AppDir/usr/bin"
cp "$sourcefile" "$work/AppDir/usr/bin/FastCat"
cp apps/web/public/mark.svg "$work/AppDir/fastcat.svg"
cp "$tools/appimagetool-$host.AppImage" "$work/tool"
cp "$tools/runtime-$target" "$work/rt"
cat >"$work/AppDir/AppRun" <<'EOF'
#!/bin/sh
exec "${APPDIR:?}/usr/bin/FastCat" "$@"
EOF
cat >"$work/AppDir/fastcat.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=FastCat
Exec=FastCat
Icon=fastcat
Terminal=false
Categories=Network;
EOF

chmod 755 "$work/tool" "$work"/AppDir/{AppRun,usr/bin/FastCat}
chmod -R a+rX "$work/AppDir"
COPYFILE_DISABLE=1 tar -C "$work" -cf - AppDir tool rt | docker run --rm --network=none --read-only --pull=never --user postgres --cap-drop=ALL --security-opt=no-new-privileges --tmpfs /tmp:exec,nosuid,nodev,size=800m,mode=1777 -i -e ARCH="$target" -e HOME=/tmp --entrypoint /bin/bash "${FCP_APPIMAGE_IMAGE:-fcp-appimage-lab:17}" -ec '
  cd /tmp
  tar --warning=no-unknown-keyword -xf -
  rsvg-convert -w 256 -h 256 AppDir/fastcat.svg -o AppDir/fastcat.png
  ln -s fastcat.png AppDir/.DirIcon
  ./tool --appimage-extract-and-run --no-appstream --runtime-file rt --mksquashfs-opt -processors --mksquashfs-opt 2 AppDir result.AppImage >&2
  cat result.AppImage
' >"$work/FastCat.AppImage"
test -s "$work/FastCat.AppImage"
chmod 755 "$work/FastCat.AppImage"
mv "$work/FastCat.AppImage" "$output"
echo "PASS $output"
