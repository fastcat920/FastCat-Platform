#!/bin/bash
# Regenerate bundled icon resources on macOS. No resource compiler is
# required when building the checked-in native clients on a different OS.
set -euo pipefail
cd "$(dirname "$0")/.."
swift tools/app-icons.swift
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64,arm64 --manifest none \
  --icon build/icons/FastCat.ico --out design/icons/launcher
