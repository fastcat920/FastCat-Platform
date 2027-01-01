package control_test

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"io"
	"testing"
	"time"
)

func TestLineBilling(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:1234")
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "line")
	must(t, err)
	grant := func() string { g, err := c.Grant(ctx, "direct"); must(t, err); return g.ID }
	old := grant()
	get := func() api.LineSettings {
		var v api.NetworkInventory
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/network", nil, &v))
		expect(t, len(v.Lines) >= 1 && len(v.Plans) == 1, "inventory %+v", v)
		for _, l := range v.Lines {
			if l.ID == "direct" {
				return l.LineSettings
			}
		}
		t.Fatal("lost direct line")
		return api.LineSettings{}
	}
	set := func(s api.LineSettings) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/lines/direct/settings", s, nil)
	}
	v := get()
	expect(t, v.RateBP == 10000 && v.Enabled, "default %+v", v)
	v.RateBP = 12500
	v.Plans = []string{"missing"}
	expect(t, set(v) != nil && get().Revision == v.Revision, "foreign plan")
	v.Plans = []string{"test"}
	must(t, set(v))
	expect(t, set(v) != nil, "stale revision")
	v = get()
	expect(t, v.RateBP == 12500, "update rate")
	report := func(id, g string, size int64) {
		u := api.Usage{ID: id, Grant: g, Up: size}
		for range 2 {
			must(t, f.remote.Do(ctx, "POST", "/v1/agent/usage", u, nil))
		}
	}
	report("old", old, 100)
	for _, id := range []string{"a", "b", "c", "d"} {
		report(id, grant(), 1)
	}
	var raw, billed, used int64
	must(t, f.db.QueryRow(ctx, "SELECT sum(up+down),sum(billed),(SELECT used FROM accounts WHERE email=$1) FROM usage_batches", mail).Scan(&raw, &billed, &used))
	expect(t, raw == 104 && billed == 105 && billed == used, "raw=%d charged=%d balance=%d", raw, billed, used)
	var traffic struct {
		Used int64
		Days []struct{ Up, Down, Billed int64 }
	}
	must(t, c.Do(ctx, "GET", "/v1/account/traffic", nil, &traffic))
	var up, down, charged int64
	for _, d := range traffic.Days {
		up += d.Up
		down += d.Down
		charged += d.Billed
	}
	expect(t, traffic.Used == used && up == raw && down == 0 && charged == billed, "member traffic mismatch")
	other := f.device(t)
	expect(t, other.Do(ctx, "GET", "/v1/account/traffic", nil, &traffic) != nil, "anonymous traffic access")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: "traffic@example.invalid", Password: pass, Plan: "test", Expires: time.Now().Unix() + 3600}, nil))
	_, err = other.Login(ctx, "traffic@example.invalid", pass, "other")
	must(t, err)
	must(t, other.Do(ctx, "GET", "/v1/account/traffic", nil, &traffic))
	expect(t, traffic.Used == 0 && len(traffic.Days) == 0, "another account leaked traffic")
	v.Enabled = false
	expect(t, set(v) != nil, "removing only line")
	f.backupLine(t, "test")
	must(t, set(v))
	_, err = c.Grant(ctx, "direct")
	expect(t, err != nil, "disabled line")
	v = get()
	v.Enabled = true
	must(t, set(v))
	var alive int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM grants WHERE expires>$1", time.Now().Unix()).Scan(&alive))
	expect(t, alive == 0, "grants reactivated")
	grant()
}
func TestDeploymentReview(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	s := service.Spec{Role: "exit", Listen: "127.0.0.1:23030", Policies: map[string]policy.Config{"direct": {Default: "direct"}}, ProbeName: "exit.test.invalid"}
	spec, e := json.Marshal(s)
	must(t, e)
	d := api.Deployment{Agent: "exit", Revision: 1, Spec: spec}
	var p api.ReleasePreview
	const base = "/v1/admin/deployments/"
	preview := func() error { return f.admin.Do(ctx, "POST", base+"preview", d, &p) }
	apply := func() error {
		return f.admin.Do(ctx, "POST", base+"apply", api.ApplyDeployment{Deployment: d, Digest: p.Digest}, nil)
	}
	must(t, preview())
	expect(t, len(p.Digest) == 64 && p.Listen == s.Listen, "preview %+v", p)
	s.Listen = "127.0.0.1:23031"
	d.Spec, e = json.Marshal(s)
	must(t, e)
	expect(t, apply() != nil, "applied edited config after preview")
	d.Spec = spec
	must(t, apply())
	expect(t, apply() != nil && preview() != nil, "replayed revision")
	d.Revision++
	d.Spec, e = json.Marshal(s)
	must(t, e)
	must(t, preview())
	must(t, apply())
	var versions []api.DeploymentRevision
	must(t, f.admin.Do(ctx, "GET", base+"exit", nil, &versions))
	expect(t, len(versions) == 2 && versions[0].Revision == 2 && versions[1].Created > 0, "history %+v", versions)
	d.Revision++
	d.Spec = versions[1].Spec
	must(t, preview())
	must(t, apply())
	var selected api.Deployment
	must(t, f.remote.Do(ctx, "GET", "/v1/agent/config", nil, &selected))
	req, err := f.remote.Request(ctx, "GET", "/v1/agent/config", nil)
	must(t, err)
	tag := `"` + selected.ConfigVersion() + `"`
	req.Header.Set("If-None-Match", tag)
	res, err := f.remote.HTTP.Do(req)
	must(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	must(t, err)
	expect(t, res.StatusCode == 304 && res.Header.Get("ETag") == tag && len(body) == 0, "config status %d bytes %d", res.StatusCode, len(body))
	stale := selected
	stale.Revision = 2
	updated, err := f.remote.AgentConfig(ctx, stale)
	must(t, err)
	expect(t, updated.Revision == 3 && len(updated.Spec) > 0, "missing full update")
	expect(t, selected.Revision == 3 && p.Listen == "127.0.0.1:23030", "restore %+v", p)
}

func TestPathBindingRevision(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:1234")
	s := service.Spec{Role: "exit", Listen: "127.0.0.1:1234", ProbeName: "other.invalid", Policies: map[string]policy.Config{"direct": {Default: "direct"}}}
	publish := func(rev int64) {
		b, e := json.Marshal(s)
		must(t, e)
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/deployments", api.Deployment{Agent: "exit", Spec: b, Revision: rev}, nil))
	}
	publish(1)
	path := api.Path{Line: "direct", Group: "auto", Agents: []string{"exit"}, Targets: []int64{1}, Revision: 2}
	save := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/paths", path, nil) }
	expect(t, save() != nil, "probe mismatched")
	s.ProbeName = f.line.ServerName
	publish(2)
	expect(t, save() != nil, "old target accepted")
	path.Targets = []int64{2}
	must(t, save())
	expect(t, save() != nil, "old binding")
}
func TestMemberRegistration(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:1234")
	a, b := f.device(t), f.device(t)
	s, e := a.Login(ctx, mail, pass, "first")
	must(t, e)
	_, e = b.Login(ctx, mail, pass, "second")
	must(t, e)
	g, e := a.Grant(ctx, "direct")
	must(t, e)
	must(t, f.remote.Do(ctx, "POST", "/v1/agent/usage", api.Usage{ID: "first", Grant: g.ID, Up: 7}, nil))
	var u api.Account
	must(t, b.Do(ctx, "GET", "/v1/account", nil, &u))
	base := "/v1/admin/members/" + u.ID
	var activity api.MemberActivity
	must(t, f.admin.Do(ctx, "GET", base+"/activity", nil, &activity))
	expect(t, len(activity.Devices) == 2 && activity.Usage == 7 && activity.Limit == 2, "activity %+v", activity)
	var counts api.OperationalCounts
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/operational-counts", nil, &counts))
	expect(t, counts.ActiveSessions == 2 && counts.Traffic == 7 && counts.Metered == 7 && counts.ActiveGrants == 1 && counts.Available == 1, "counts %+v", counts)
	revoke := func(device string) error {
		return f.admin.Do(ctx, "POST", base+"/manage", api.MemberAction{Revision: 1, Action: "revoke", Reason: "lost", Device: device}, nil)
	}
	expect(t, revoke("unknown") != nil, "unknown device")
	must(t, revoke(s.Device))
	expect(t, a.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "revoked device")
	must(t, b.Do(ctx, "GET", "/v1/account", nil, nil))
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/operational-counts", nil, &counts))
	expect(t, counts.ActiveSessions == 1 && counts.ActiveGrants == 0, "counts after release %+v", counts)
}
