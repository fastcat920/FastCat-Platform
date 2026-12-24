#!/usr/bin/env bash
# Read only as the Agent user. Root never follows Agent-controlled links or
# interprets the payload as a command. The CLI checks the pinned signature.
set -euo pipefail
umask 077
raw=$(timeout 3s runuser -u fastcat -- sh -c '
  f=/var/lib/fastcat/command.json
  if [ -f "$f" ] && [ ! -L "$f" ]; then head -c 4097 "$f"; fi
')
printf '%s' "$raw" | /opt/fastcat/fastcat maintenance -public-key /opt/fastcat/release.pub
