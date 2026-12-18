#!/bin/sh
# First installation only. The administrator provides a preverified CLI,
# release public key, signed artifact and one-time enrollment code on stdin.
set -eu
umask 077
: "${FCP_API:?control HTTPS endpoint}"
test "$(id -u)" = 0
test "$#" = 4 || { echo 'usage: agent.sh CLI PUBLIC_KEY AGENT MANIFEST < invite' >&2;exit 2; }
test ! -e /var/lib/fastcat/identity.json || { echo 'already registered' >&2;exit 1; }
test ! -e /opt/fastcat/state.json || { echo 'already installed' >&2;exit 1; }
if ! getent passwd fastcat >/dev/null; then
  useradd -r -M -U -d /var/lib/fastcat -s /usr/sbin/nologin fastcat
fi
test "$(id -u fastcat)" != 0
install -m 0755 -d /opt/fastcat /opt/fastcat/releases
install -m 0755 "$1" /opt/fastcat/fastcat
install -m 0644 "$2" /opt/fastcat/release.pub
/opt/fastcat/fastcat install -stage -public-key /opt/fastcat/release.pub -file "$3" -manifest "$4"
install -m 0700 -d -o fastcat -g fastcat /var/lib/fastcat
install -m 0644 "$(dirname "$0")/fastcat-agent.service" /etc/systemd/system/fastcat-agent.service
if [ -n "${FCP_NODE_BASE:-}" ]; then
  printf '%s\n' "$FCP_NODE_BASE" > /opt/fastcat/download
  install -D -m 0755 ./node-menu /usr/local/sbin/fcp-node
fi
systemctl daemon-reload
if [ "${FCP_MANAGED:-0}" = 1 ]; then
  runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll -pin > /opt/fastcat/control.json
else
  runuser -u fastcat -- env FCP_API="$FCP_API" /opt/fastcat/fastcat enroll
fi
systemctl enable --now fastcat-agent.service
systemctl is-active --quiet fastcat-agent.service
