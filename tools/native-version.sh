#!/bin/bash
# Sourced by every native build. Keep the display version and monotonic
# Android/Apple/desktop build integer consistent.
export FCP_VERSION="${FCP_VERSION:-0.1.0}"
export FCP_BUILD="${FCP_BUILD:-1}"
if [[ ! "$FCP_VERSION" =~ ^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$ ]] ||
   [[ ! "$FCP_BUILD" =~ ^[1-9][0-9]{0,9}$ ]] || (( FCP_BUILD > 2100000000 )); then
  echo 'Set FCP_VERSION to x.y.z and FCP_BUILD to a positive build integer' >&2
  exit 2
fi
