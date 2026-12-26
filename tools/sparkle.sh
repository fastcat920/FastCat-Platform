#!/bin/bash
# The checksum is from sparkle-project/Sparkle 2.10.1 Package.swift.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build/sparkle
cd build/sparkle
file=Sparkle-2.10.1.zip
checksum=4c2e48a3e50ebcc2c88a58a4c7264a1a99c3c31857ce754357afb9cdb323022a
if [[ ! -s "$file" ]]; then
 tmp=$(mktemp ./sparkle.XXXXXXXX)
 trap 'rm -f "$tmp"' EXIT
 curl --proto '=https' --proto-redir '=https' -fsSL --max-time 120 -o "$tmp" https://github.com/sparkle-project/Sparkle/releases/download/2.10.1/Sparkle-for-Swift-Package-Manager.zip
 echo "$checksum  $tmp" | shasum -a 256 -c -
 mv "$tmp" "$file"
fi
echo "$checksum  $file" | shasum -a 256 -c -
ditto -x -k "$file" .
