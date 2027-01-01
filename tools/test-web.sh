#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?use the isolated fcp_lab database}"
mkdir -p build/ui
test -d apps/web/node_modules || (cd apps/web && npm ci --no-fund --no-audit --ignore-scripts)
go run ./cmd/contracts -check
(cd apps/web; npm run build)
go build -mod=readonly -trimpath -tags web -o build/test-web-service ./cmd/experience
# These scenarios create categories, members, orders, prices and notices.
# Give each independent journey its own isolated experience service.
run_site() (
 export FCP_LAB_DIR="$PWD/build/site-$1-$$"
 service=build/test-web-service
 if [[ "$1" == desktop-versions ]]; then
  service=build/test-web-desktop
  export FCP_EXERCISE=release-ui
  go build -mod=readonly -trimpath -tags web,fcplab -o "$service" ./cmd/experience
 fi
 "$service" -test-mailbox -out "$FCP_LAB_DIR" >"build/web-$1.log" 2>&1 &
 pid=$!
 cleanup_web(){ kill -TERM "$pid" 2>/dev/null || :;wait "$pid" || :; }
 trap cleanup_web EXIT
 for ((i=0;i<150;i++));do
  if [[ -s "$FCP_LAB_DIR/test.json" ]];then break;fi
  kill -0 "$pid" || exit 1
  sleep .25
 done
 test -s "$FCP_LAB_DIR/test.json"
 cd apps/web
 if [[ "$1" == versions || "$1" == desktop-versions ]];then
  node test/versions.mjs
 elif [[ "$1" == localization ]];then
  node test/localization.mjs
 elif [[ "$1" == announcements ]];then
  node test/announcements.mjs
 elif [[ "$1" == marketing ]];then
  node test/marketing.mjs
 elif [[ "$1" == devices ]];then
  node test/device-stats.mjs
 elif [[ "$1" == workspace ]];then
  for file in test/cloud/*.mjs; do node "$file"; done
  node test/action-layout.mjs
  node test/workspace.mjs
 elif [[ "$1" == member ]];then
  node test/member.mjs
  node test/migration.mjs
 elif [[ "$1" == service ]];then
  npm test
 else
  exit 2
 fi
)
run_site workspace
run_site devices
run_site service
run_site member
run_site versions
run_site desktop-versions
run_site announcements
run_site localization
run_site marketing
FCP_ADMIN_FLOW_BROWSER=1 go test -count=1 -tags web -timeout 3m -run '^TestAdminJourneysBrowser$' ./internal/control -v
FCP_SPLIT_BROWSER=1 go test -count=1 -tags web -timeout 2m -run '^TestSplitBrowser$' ./internal/control -v
FCP_AI_BROWSER=1 FCP_CLOUD_BROWSER=1 FCP_NOTIFICATION_BROWSER=1 go test -count=1 -tags web -timeout 5m -run '^(TestAIBrowser|TestCloudDeskBrowser|TestNotificationBrowser)$' ./internal/control -v
