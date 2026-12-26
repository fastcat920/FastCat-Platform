#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
source deploy/node-ports.sh
owned=$(mktemp -d)
trap 'rm -rf -- "$owned"' EXIT
provider=firewalld
zone=public
listener(){ [[ $1 != 35001/tcp ]]; }
firewall-cmd(){
 [[ $1 == --zone=public ]] || return 1
 case $2 in
 --query-port=30000/udp) return 0;;
 --query-port=*) grep -qF -- "--add-port=${2#*=}" "$owned/.log";;
 *) echo "$2" >>"$owned/.log";;
 esac
}
: >"$owned/.log"
sync_rules <<'END'
30000/udp
35001/tcp
40501/udp
40501/udp
45501/tcp
80/tcp
60000/udp
40000/udp;exit
END
[[ $(wc -l <"$owned/.log") -eq 2 && -f $owned/40501-udp && -f $owned/45501-tcp && ! -e $owned/30000-udp ]]
sync_rules <<<"45501/tcp"
[[ ! -e $owned/40501-udp && -f $owned/45501-tcp ]]
sync_rules </dev/null
[[ $(wc -l <"$owned/.log") -eq 4 ]]
! grep -F '30000' "$owned/.log"
provider=ufw
ufw(){
 case "$1" in
 status) echo '30000/udp ALLOW Anywhere'; if [[ -f $owned/40501-udp ]];then echo '40501/udp ALLOW Anywhere # fastcat-managed';fi;;
 *) echo "$*" >>"$owned/.log";;
 esac
}
sync_rules <<< $'30000/udp\n40501/udp'
sync_rules </dev/null
[[ $(wc -l <"$owned/.log") -eq 6 ]]
! grep -F '30000' "$owned/.log"
echo 'PASS managed port allowlist, listener ownership, preservation and cleanup'
