#!/usr/bin/env bash
# Run from the isolated platform root. One stage per invocation.
set -euo pipefail
umask 077
: "${FCP_TEST_DB:?only a disposable loopback fcp_lab instance}"
[[ -f ../FC-Board/database/install.sql && -f tools/fcboard/normalize.py && -f ../FastCatAPP/pubspec.yaml ]] || exit 2
unset DATABASE_URL FCP_DB PGDATABASE PGUSER PGPASSWORD PGSERVICE PGHOST PGHOSTADDR PGOPTIONS PGPASSFILE
export GOPROXY=off GOSUMDB=off GOWORK=off DART_SUPPRESS_ANALYTICS=true FCP_TEST_DEVICE_SCALE=1
stage="${1:?supply a stage from 1 through 10}"
dir=$(mktemp -d "${TMPDIR:-/tmp}/fcboard-stage.XXXXXXXX")
cleanup() { rm -f "$dir/vectors" "$dir/results" "$dir/report" "$dir/fcboard-lab" "$dir/domains" "$dir/china.txt" "$dir/china6.txt" && rmdir "$dir"; }
trap cleanup EXIT

verify_projection(){
  python3 -B "tests/migration/test_$1.py"
  python3 -B "tests/migration/test_$1.py" --fixture |
    python3 -B tools/fcboard/normalize.py |
    go run -mod=readonly ./cmd/fcboard-lab >"$dir/report"
  python3 -B - "$dir/report" <<'PY'
import json,sys
doc=json.load(open(sys.argv[1]))
if doc.get('disposable_lab') is not True or doc.get('replay_verified') is not True or not doc.get('report',{}).get('users'):
    sys.exit('missing lab verification')
print('Projection, rollback, import and replay verified')
PY
}

identity='FCBoard(SnapshotIdentity|CollisionAndFormat|Rekey|Exchange|Revocation|StrictSnapshot)|WebAndQR|DeviceReturningSlot|RegistrationRace|Authz|RegistrationSettings'
rights='FCBoard(Calendar.*|PHPReference|Entitlement.*)|StoreLifecycle|MarketingGiftPlan|SpoolAndPeriod|PlanSwitchPolicy|CreditAdvanceAndQuoteTime|PlanGroupSync|UnifiedPlanSave'
payment='EPay|FCBoard(Finance.*|EPayReplay)|StoreLifecycle'
legacy='FCBoard(ClientQueries|LegacyConfig|LegacySubscription|LegacyNodes.*|EntryValidation|PortalGuide)'
meter='FCBoard(RealNode|Meter.*|BarrierFailure)|SpoolAndPeriod'
devices='FCBoard(Gateway.*|QR.*)|TwoDevices|Device.*|OfflineDeviceExpiryAndSelfRemoval'
community='FCBoard(Community.*|InviteAlias|OwnedHistory)|Marketing.*|.*Gift.*|InviteFormatUpgrade|.*Referral.*|DeskUpgradeLegacyData'
upgrades='FCBoard(Upgrade.*|ExchangeThen.*|Web.*|ShortPasswordLogin|PrimaryOnly)|RecoverAndChange|MemberStateFilters|AccountActions'
flags=()
case "$stage" in
  1) python3 -B tests/migration/test_audit.py ..
     python3 -B tools/fcboard/audit.py --projects .. > "$dir/report"
     filter=DeviceReturningSlot ;;
  2) verify_projection normalize; filter="$identity" ;;
  3) verify_projection rights; filter="$rights" ;;
  4) verify_projection finance; filter="$payment" ;;
  5) verify_projection nodes; filter="$legacy" ;;
  6) verify_projection traffic; filter="$meter" ;;
  7) verify_projection gateway; filter="$devices" ;;
  8) verify_projection community; filter="$community" ;;
  9) export FCP_MIGRATION_BROWSER=1
     flags=(-tags web)
     filter="$identity|$rights|$payment|$legacy|$meter|$devices|$community|$upgrades" ;;
  10) : "${FCP_MIGRATION_CONTAINER:?full Docker id of a labelled local PG17 tmpfs container}"
      : "${FCP_MIGRATION_LABEL:?matching fc.migration label}"
      python3 -B tests/migration/test_handoff.py
      python3 -B tests/migration/test_upload.py
      python3 -B tests/migration/test_line_review.py
      python3 -B tests/migration/test_preflight.py
      go build -mod=readonly -o "$dir/fcboard-lab" ./cmd/fcboard-lab
      python3 -B tests/migration/rehearse.py "$dir/fcboard-lab"
      filter='FCBoardHandoff.*|SwitchGate|SwitchExtensions|OfflineChecks|Rollback'
      ;;
  race) flags=(-race)
        filter='FCBoard.*' ;;
  control)
      # No network fetches. Exercise the rule cycle with generated names
      # and reserved test prefixes; do not install these as real rules.
      export FCP_SPLIT_FIXTURES="$dir"
      unset FCP_DRIVE_REDIRECT FCP_CLOUD_PHP
python3 -B - <<'PY'
from pathlib import Path
from ipaddress import IPv4Address
from os import environ
root=Path(environ['FCP_SPLIT_FIXTURES'])
root.mkdir(exist_ok=True)
(root/'domains').write_text("".join("server=/test%d.example.invalid/192.0.2.1\n"%i for i in range(12000)))
(root/'china.txt').write_text("".join(str(IPv4Address('198.18.0.0')+i*128)+"/25\n" for i in range(640)))
(root/'china6.txt').write_text("".join("2001:db8:%x::/48\n"%i for i in range(128)))
PY
      filter='.*' ;;
  *) exit 2 ;;
esac
if [[ "$stage" = 3 || "$stage" = 9 || "$stage" = control || "$stage" = race ]];then
  php tests/migration/periods.php > "$dir/vectors"
  export FCBOARD_PHP_GOLDEN="$dir/vectors"
fi
if [[ "$stage" = 5 || "$stage" = 9 || "$stage" = control || "$stage" = race ]];then
  : "${FCBOARD_DART:?isolated Dart decoder required}"
fi
if [[ "$stage" = 6 || "$stage" = 9 || "$stage" = control || "$stage" = race ]];then
  : "${FCBOARD_NODE_PROBE:?isolated old Go client required}"
fi
packages=(./internal/control)
if [[ "$stage" = 10 ]];then
  packages+=(./internal/rehearsal ./internal/cutover)
fi
if ! go test -mod=readonly -count=1 -timeout 40m -p 3 -v ${flags[@]+"${flags[@]}"} "${packages[@]}" -run "^Test($filter)$" >"$dir/results" 2>&1; then
  cat "$dir/results"
  exit 1
fi
cat "$dir/results"
if grep -q -- '--- SKIP:' "$dir/results" || ! grep -q '^--- PASS: Test' "$dir/results";then
  echo 'incomplete stage' >&2
  exit 1
fi
echo "STAGE $stage PASS"
