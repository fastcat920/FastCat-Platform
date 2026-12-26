#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${FCP_TEST_DB:?set an isolated fcp_lab DSN}"
mkdir -p build/ui
test -d apps/web/node_modules || (cd apps/web && npm ci --no-fund --no-audit --ignore-scripts)
go run ./cmd/contracts -check
(cd apps/web && npm run build)
export FCP_MACHINE_BROWSER=1
go test -race -tags web -count=1 -timeout 7m ./internal/control -run '^Test(ServerManagementBrowser|ServerPoolOrder|MachineUptime|MaintenanceArchive|MachineBrowser|ChainBrowser|LegacyRemovalBrowser)$' -v
