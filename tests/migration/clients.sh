#!/usr/bin/env bash
# Optional native build checks for stage 9. Use a disposable platform copy.
# No signing, installs, external registries or production services.
set -euo pipefail
umask 077
[[ -f tests/migration/regress.sh && -f ../FC-Board/database/install.sql ]] || exit 2
[[ $# = 1 && "$1" =~ ^(all|apple|android|desktop)$ ]] || { echo 'usage: bash tests/migration/clients.sh all|apple|android|desktop' >&2;exit 2; }
unset DATABASE_URL FCP_TEST_DB FCP_DB FCP_ANDROID_FIREBASE
export GOPROXY=off GOSUMDB=off GOWORK=off GOMAXPROCS=3
mkdir -p build
check="$(mktemp -d "$PWD/build/migration.XXXXXXXX")"
echo "Local artifacts in $check"
if [[ "$1" = apple || "$1" = all ]];then
(
  cd apps/apple
  sources=()
  while IFS= read -r file; do sources+=("$file"); done < <(find Client Shared Conversation UI UserLocalization -name '*.swift' -type f | sort)
  for sdk in macosx iphonesimulator appletvsimulator;do
    case "$sdk" in
      macosx) triple=arm64-apple-macos12.0;extra="" ;;
      iphonesimulator) triple=arm64-apple-ios15.0-simulator;extra="-D FCP_REMOTE_PUSH";;
      appletvsimulator) triple=arm64-apple-tvos17.0-simulator;extra="";;
    esac
    xcrun --sdk "$sdk" swiftc -swift-version 6 -typecheck -module-name FastCat -parse-as-library \
      -module-cache-path "$check/swift" -import-objc-header Shared/Terminal.h \
      -target "$triple" -sdk "$(xcrun --sdk "$sdk" --show-sdk-path)" $extra "${sources[@]}"
    echo "$triple PASS"
  done
)
fi
if [[ "$1" = android || "$1" = all ]];then
(
  : "${FCBOARD_GRADLE:?set to the full local Gradle executable path}"
  [[ -x "$FCBOARD_GRADLE" && "$FCBOARD_GRADLE" = /* ]] || exit 2
  export JAVA_HOME="${JAVA_HOME:-$(/usr/libexec/java_home -v 17)}" FCP_ARCHS=android/arm64
  export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
  export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/28.2.13676358}"
  export ANDROID_USER_HOME="$check/android-user" ANDROID_SDK_ROOT="$ANDROID_HOME"
  mkdir -p "$ANDROID_USER_HOME"
  bash tools/terminal-android.sh
  "$FCBOARD_GRADLE" --offline --no-daemon --max-workers=2 -p apps/android --console=plain \
      compileDebugKotlin compileReleaseKotlin -Pkotlin.compiler.execution.strategy=in-process
)
fi
if [[ "$1" = desktop || "$1" = all ]];then
  for os in windows linux; do
    GOOS="$os" CGO_ENABLED=0 GOARCH=amd64 go build -p 3 -mod=readonly -trimpath -o "$check/fastcat-$os" ./apps/desktop
    file "$check/fastcat-$os"
  done
fi
