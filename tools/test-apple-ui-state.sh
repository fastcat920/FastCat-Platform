#!/bin/bash
# Local, self-contained UI regression tests. Never target a physical device.
set -euo pipefail
cd "$(dirname "$0")/.."
qa="$PWD/build/ios-tg-review"
mkdir -p "$qa"
xcrun swiftc -swift-version 6 apps/apple/Conversation/ChatReading.swift \
  apps/apple/Client/{CheckoutState,InboxReadState,HomeState}.swift \
  apps/apple/Shared/{ApplePushPolicy,Language,Value}.swift tests/apple/ClientStateTests.swift \
  -o "$qa/state-tests"
"$qa/state-tests"

if [[ -z ${FCP_IOS_SIM:-} ]]; then
  echo 'To run the two offline UI suites, also set FCP_IOS_SIM to an iPhone simulator ID.'
  exit 0
fi

xcodegen generate --spec tests/apple/project.yml --project "$qa"
xcrun simctl bootstatus "$FCP_IOS_SIM" -b
for scheme in FastCatPreview FastCatStaffPreview; do
  xcodebuild -project "$qa/FastCatPreview.xcodeproj" -scheme "$scheme" \
    -configuration Debug -destination "platform=iOS Simulator,id=$FCP_IOS_SIM" \
    -derivedDataPath "$PWD/build/Apple-iphonesimulator" \
    CODE_SIGN_IDENTITY=- COMPILER_INDEX_STORE_ENABLE=NO -parallel-testing-enabled NO \
    -jobs 4 test
done
