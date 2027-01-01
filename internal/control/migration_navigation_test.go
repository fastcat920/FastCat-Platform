package control

import (
	"slices"
	"testing"

	"fastcat.local/platform/api"
)

func TestMigrationManagerNavigation(t *testing.T) {
	for _, role := range []string{"manager", "operator", "ops", "support", "finance", "publisher"} {
		allowed := slices.Contains(workspacePages(api.Staff{Role: role, Roles: []string{role}}), "migration")
		if allowed != (role == "manager") {
			t.Errorf("unexpected migration access for %s", role)
		}
	}
}
