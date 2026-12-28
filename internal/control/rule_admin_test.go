package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestRuleLibraryAdmin(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	path := "/v1/admin/client-routing/library"
	var state struct {
		State struct {
			Settings  map[string]any
			Requested bool
		}
		Sources []string
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &state))
	expect(t, len(state.Sources) == 3 && state.State.Settings["fetchAt"] == "04:00", "defaults")
	cfg := state.State.Settings
	cfg["percent"] = 0
	payload := map[string]any{"action": "settings", "settings": cfg}
	expect(t, f.admin.Do(ctx, "POST", path, payload, nil) != nil, "reject invalid")
	cfg["percent"] = 10
	must(t, f.admin.Do(ctx, "POST", path, payload, nil))
	must(t, f.admin.Do(ctx, "POST", path, map[string]any{"action": "check"}, nil))
	must(t, f.admin.Do(ctx, "GET", path, nil, &state))
	expect(t, state.State.Requested && state.State.Settings["percent"] == float64(10), "settings")
	staff, _ := f.staffAccount(t, "libseat", "support")
	expect(t, staff.Do(ctx, "GET", path, nil, &api.Result{}) != nil, "forbidden")
}
