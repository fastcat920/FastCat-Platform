package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/split"
	"testing"
	"time"
)

func TestClientRouting(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	c := f.device(t)
	c.Platform = "android"
	_, e := c.Login(ctx, mail, pass, "phone")
	must(t, e)
	before, e := c.Network(ctx)
	must(t, e)
	path := "/v1/admin/client-routing"
	staff, _ := f.staffAccount(t, "routingseat", "support")
	data := map[string]any{"revision": 1, "default": "rule", "config": map[string]any{"rules": []split.Rule{{Host: "test.example.com", Direct: true}}}}
	v := map[string]any{"platform": "android", "percent": 100, "policy": data}
	expect(t, staff.Do(ctx, "POST", path, v, nil) != nil, "permissions")
	must(t, f.admin.Do(ctx, "POST", path, v, nil))
	expect(t, f.admin.Do(ctx, "POST", path, v, nil) != nil, "stale")
	n, changed, e := c.NetworkIfChanged(ctx, before.Version)
	must(t, e)
	expect(t, changed && n.Routing != nil && n.Routing.Valid() && n.Routing.Revision == 1 && n.Routing.Config.Rules[0].Direct, "missing policy")
	_, changed, e = c.NetworkIfChanged(ctx, n.Version)
	must(t, e)
	expect(t, !changed, "etag")
	c.Platform = "linux"
	other, e := c.Network(ctx)
	must(t, e)
	expect(t, other.Routing == nil, "platform scope")
	data["revision"] = 2
	data["default"] = "global"
	v["platform"] = ""
	must(t, f.admin.Do(ctx, "POST", path, v, nil))
	var list []struct{ Policy api.ClientRouting }
	must(t, f.admin.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list) == 2 && list[0].Policy.Default == "global", "history")
	restore := list[1].Policy
	restore.Revision = 3
	v["policy"] = restore
	must(t, f.admin.Do(ctx, "POST", path, v, nil))
	n, e = c.Network(ctx)
	must(t, e)
	expect(t, n.Routing != nil && n.Routing.Revision == 3 && n.Routing.Default == "rule", "rollback")
	restore.Revision = 4
	restore.Config.Rules[0].Host = "https://bad"
	v["policy"] = restore
	expect(t, f.admin.Do(ctx, "POST", path, v, nil) != nil, "bad rule")
}
