#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build/tools
go build -o build/tools/ golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
export JAVA_HOME="${JAVA_HOME:-$(/usr/libexec/java_home -v 17)}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/28.2.13676358}"
export PATH="$PWD/build/tools:$JAVA_HOME/bin:$PATH"
archs="${FCP_ARCHS:-android/arm64,android/arm,android/amd64}"
gomobile bind -trimpath -androidapi 26 -target="$archs" -o build/terminal-next.aar ./sdk/terminal
mv build/terminal-next.aar build/terminal.aar
printf '%s\n' "$archs" >build/terminal-archs
