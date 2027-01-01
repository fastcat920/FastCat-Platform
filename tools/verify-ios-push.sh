#!/bin/bash
# Check the signed product, not just the Xcode entitlement input.
set -euo pipefail
app=$1
bundle=$2
case "$3" in Debug) env=development;; Release) env=production;; *) exit 2;; esac
codesign --verify --deep --strict "$app"
[[ "$(plutil -extract CFBundleIdentifier raw -o - "$app/Info.plist")" == "$bundle" ]] || { echo 'Unexpected APNs bundle ID' >&2; exit 1; }
signed=$(codesign -d --entitlements :- "$app" 2>/dev/null | plutil -extract aps-environment raw -o - -) || { echo 'Missing signed APNs entitlement' >&2; exit 1; }
profile=$(security cms -D -i "$app/embedded.mobileprovision" | plutil -extract Entitlements.aps-environment raw -o - -) || { echo 'Missing APNs provisioning profile entitlement' >&2; exit 1; }
[[ "$signed" == "$env" && "$profile" == "$env" ]] || { echo "APNs environment must be $env for $3" >&2; exit 1; }
echo "APNs verified for $bundle ($env)"
