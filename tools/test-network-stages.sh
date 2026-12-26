#!/bin/bash
# Run one network stage or all five. Phase 3 can reuse the full integration log.
set -euo pipefail
cd "$(dirname "$0")/.."
stage=all
log=
case ${1:-all} in
  --verify-log)
    [[ $# == 2 && -f $2 ]] || { echo 'Expected a Go test log' >&2; exit 2; }
    log=$2
    ;;
  all|[1-5])
    [[ $# -le 1 ]] || exit 2
    : "${FCP_TEST_DB:?use the local fcp_lab database}"
    stage=${1:-all}
    scratch=$(mktemp -d)
    trap 'rm -rf -- "$scratch"' EXIT
    ;;
  *) echo 'Usage: bash tools/test-network-stages.sh [1|2|3|4|5|all]' >&2; exit 2;;
esac

check_stage() {
  local number=$1 file=$log pattern name
  shift
  [[ $stage == all || $stage == "$number" ]] || return 0
  echo "=== Network stage $number ($# cases) ==="
  if [[ -z $file ]]; then
    file="$scratch/$number.log"
    pattern=$(IFS='|'; echo "$*")
    go test -race -count=1 -v ./internal/control -run "^Test($pattern)$" | tee "$file"
  fi
  if grep -Eq '^[[:space:]]*--- (SKIP|FAIL): |^FAIL([[:space:]]|$)' "$file"; then
    echo "Stage $number: skipped or failed tests in the integration log" >&2
    exit 1
  fi
  for name in "$@"; do
    grep -q "^--- PASS: Test$name " "$file" || {
      echo "Stage $number: missing successful Test$name" >&2
      exit 1
    }
  done
  echo "PASS network stage $number"
}

check_stage 1 WorkspaceJobIsolation MaintenanceQueue AgentDiagnostics RouteLifecycle \
  RouteProofAndIsolation RouteMeterRecovery SingleOutletAndFailureReport
check_stage 2 SharedLandingLifecycle SharedLandingGroupIsolation GroupInventory ManagedLineDisplay \
  ManualGroupPublication NodeDirectoryPublication GroupSwitchBoundaries
check_stage 3 ManualMultiPathUpdate ChainOrderedRelays ChainCombinedEntries ChainEnrollmentAfterHeartbeat RouteManualMembers PoolIncrementalSync PoolSharedRevision ManagedTunnelGroup
check_stage 4 GTMCommonListener GTMDelivery GTMHealthPublication EntranceSelection GTMSelection GTMSnapshot CreateRouteBatch ManagedEgressBatch RoleGroupRelay RoleGroupOutlet \
  RoleGroupStrategies RoleGroupSyncFailure
check_stage 5 NetworkEntitlementRevocation ConnectedNetworkWatch NetworkPollCancellation ActiveEntranceRecovery AutoRecoveryRace StandbyDiagnosis LandingFailoverAndBilling LandingNoBackupAndRecovery LandingWithPartialEntryFailure \
  LandingPinnedWhileOutletGroupSyncs LandingProbeAndCooldown LandingStandbyFailureReport EntranceTelemetry
