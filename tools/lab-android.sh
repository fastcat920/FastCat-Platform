#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export JAVA_HOME="${JAVA_HOME:-$(/usr/libexec/java_home -v 17)}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
gradle="${GRADLE:-$(find "$HOME/.gradle/wrapper/dists/gradle-8.11.1-all" -type f -path '*/bin/gradle' -print -quit)}"
test -x "$gradle" || { echo 'Set GRADLE to the Gradle 8.11.1 executable' >&2; exit 1; }
test -s "$1" && test -s build/probe.aar || exit 1
mkdir -p labs/android/src/main/assets
cp "$1" labs/android/src/main/assets/endpoint.txt
"$gradle" -p labs/android --no-daemon --console=plain assembleDebug
cp labs/android/build/outputs/apk/debug/*-debug.apk build/fcp-lab.apk
