#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build/tools
go build -o build/tools/ golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
export PATH="$PWD/build/tools:$PATH"
mkdir -p build
case "${1-}" in
android)
 export JAVA_HOME="${JAVA_HOME:-$(/usr/libexec/java_home -v 17)}"
 export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
 export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/28.2.13676358}"
 export PATH="$JAVA_HOME/bin:$PATH"
 gomobile bind -trimpath -androidapi 26 -target=android/arm64 -o build/probe.aar ./sdk/probe
 ;;
apple)
 gomobile bind -trimpath -iosversion 15.0 -target=ios/arm64,iossimulator/arm64 -o build/Probe.xcframework ./sdk/probe
 ;;
*) echo 'Specify android or apple' >&2; exit 2;;
esac
