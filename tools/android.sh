#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
export JAVA_HOME="${JAVA_HOME:-$(/usr/libexec/java_home -v 17)}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
gradle="${GRADLE:-$(find "$HOME/.gradle/wrapper/dists/gradle-8.11.1-all" -type f -path '*/bin/gradle' -print -quit)}"
test -x "$gradle" || { echo 'Set GRADLE to the Gradle 8.11.1 executable' >&2; exit 1; }
mkdir -p build/android-assets
mode="${FCP_MODE:-Debug}"
if [[ "$mode" != Release ]];then unset FCP_SPLIT_APKS;fi
case "$mode" in Debug|Release) ;; *) exit 2;; esac
if [[ -n "${FCP_LAB_DIR:-}" && "$mode" == Debug ]]; then
 cp "$FCP_LAB_DIR/client.json" build/android-assets/client.json
else
 : "${FCP_OSS_BOOTSTRAP:?set FastCat bootstrap file}"
 go run ./cmd/fcp-config bootstrap "$FCP_OSS_BOOTSTRAP" >build/android-assets/client.json
fi
if [[ ! -s build/terminal.aar || ! -f build/terminal-archs || "$(cat build/terminal-archs)" != "${FCP_ARCHS:-android/arm64,android/arm,android/amd64}" || -n "$(find sdk api network internal/membudget internal/sysproxy internal/desktopvpn internal/staging internal/strictjson tools/terminal-android.sh go.mod go.sum -type f -newer build/terminal.aar -print -quit)" ]];then
 bash tools/terminal-android.sh
fi
"$gradle" -p apps/android --console=plain "assemble$mode" "$@"
if [[ "$mode" == Debug ]];then
 cp apps/android/build/outputs/apk/debug/*-debug.apk build/FastCat-native-debug.apk
fi
