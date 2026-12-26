package control_test

import (
	"testing"
	"time"
)

func TestClientFeatureSettings(t *testing.T) {
	f := newFixture(t, time.Minute)
	m, _ := f.staffAccount(t, "switches", "manager")
	staff, _ := f.staffAccount(t, "observer", "support")
	path := "/v1/admin/client-features"
	ctx := t.Context()
	var v map[string]any
	must(t, m.Do(ctx, "GET", path, nil, &v))
	a := map[string]any{"revision": v["revision"], "support": false, "store": false, "latency": "icon"}
	expect(t, staff.Do(ctx, "POST", path, a, nil) != nil, "permission")
	must(t, m.Do(ctx, "POST", path, a, nil))
	expect(t, m.Do(ctx, "POST", path, a, nil) != nil, "stale write")
	must(t, m.Do(ctx, "GET", path, nil, &v))
	must(t, m.Do(ctx, "POST", path, map[string]any{"revision": v["revision"], "invite": false}, nil))
	var p struct {
		Features map[string]any `json:"client_features"`
	}
	must(t, m.Do(ctx, "GET", "/v1/public/features", nil, &p))
	expect(t, p.Features["support"] == false && p.Features["store"] == false && p.Features["invite"] == false && p.Features["latency"] == "icon", "public settings")
}
