package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestPlanGroupSync(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:12346")
	f.backupLine(t, "test")
	noticeExec(t, f, "INSERT INTO access_groups(id,name) VALUES('primary','原组'),('reserve','新组')")
	noticeExec(t, f, "INSERT INTO access_lines VALUES('primary','direct'),('reserve','backup')")
	noticeExec(t, f, "INSERT INTO access_plans VALUES('primary','test')")
	noticeExec(t, f, "DELETE FROM plan_lines WHERE plan_id='test'")
	type M = map[string]any
	save := func(groups []string, sync bool, limit int) {
		t.Helper()
		var rows []struct {
			api.CatalogItem
			Version string
		}
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/catalog", nil, &rows))
		for _, row := range rows {
			if row.Plan != "test" {
				continue
			}
			data := M{"plan": M{"id": "test", "name": "新套餐", "devices": limit, "quota": int64(limit) << 30, "bandwidth_mbps": limit * 10}, "product": api.Product{Plan: "test", Prices: []api.Price{{Months: 1, Amount: 1500}}}, "version": row.Version, "groups": groups}
			if sync {
				data["sync_existing"] = true
			}
			must(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/save", data, nil))
			return
		}
		t.Fatal("missing plan")
	}
	check := func(address string, limit int, lines string) {
		t.Helper()
		var count int
		var actual string
		must(t, f.db.QueryRow(ctx, "SELECT p.device_limit,coalesce((SELECT string_agg(line_id,',' ORDER BY line_id) FROM authorized_account_lines WHERE account_id=a.id),'') FROM accounts a JOIN account_plans p ON a.id=p.account_id WHERE email=$1", address).Scan(&count, &actual))
		expect(t, count == limit && actual == lines, "expected %d/%s got %d/%s", limit, lines, count, actual)
	}
	const newer = "newmember@example.invalid"
	const custom = "custommember@example.invalid"
	add := func(address string) {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: address, Password: pass, Plan: "test", Expires: time.Now().Unix() + 7200}, nil))
	}
	add(custom)
	noticeExec(t, f, "INSERT INTO account_access SELECT id,'primary' FROM accounts WHERE email=$1", custom)
	noticeExec(t, f, "UPDATE accounts SET custom_devices=9 WHERE email=$1", custom)
	save([]string{"reserve"}, false, 4)
	check(mail, 2, "direct")
	add(newer)
	check(newer, 4, "backup")
	save([]string{"primary", "reserve"}, false, 5)
	check(mail, 2, "direct")
	check(newer, 4, "backup")
	check(custom, 9, "direct")
	save([]string{"reserve"}, true, 6)
	check(mail, 6, "backup")
	check(newer, 6, "backup")
	check(custom, 9, "direct")
	noticeCount(t, f, "SELECT count(*) FROM accounts WHERE held_groups IS NOT NULL OR held_devices IS NOT NULL", 0)
}

func TestUnifiedPlanSave(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	var group struct{ ID string }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/access-groups", map[string]any{"name": "新组", "lines": []string{"direct"}}, &group))
	p := api.Plan{ID: "unified", Name: "新套餐", Devices: 2, Quota: 1 << 30}
	c := api.Product{Plan: p.ID, Visible: true, Prices: []api.Price{{Months: 1, Amount: 1500}}}
	save := func(version string, groups ...string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/plans/save", map[string]any{"plan": p, "product": c, "version": version, "groups": append([]string{}, groups...)}, nil)
	}
	type item struct {
		api.CatalogItem
		Version string
		Groups  []string
	}
	read := func() item {
		var rows []item
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/catalog", nil, &rows))
		for _, r := range rows {
			if r.Plan == p.ID {
				return r
			}
		}
		return item{}
	}
	expect(t, save("", "missing") != nil && read().Plan == "", "invalid group persisted")
	p.Bandwidth = -1
	expect(t, save("", group.ID) != nil, "negative bandwidth")
	p.Bandwidth = 100
	must(t, save("", group.ID))
	old := read()
	expect(t, old.Bandwidth == 100, "missing bandwidth")
	p.Bandwidth = 0
	expect(t, old.Version != "" && len(old.Groups) == 1 && old.Groups[0] == group.ID, "group not saved")
	p.Name = "修改"
	c.Prices[0].Amount = 2000
	expect(t, errors.Is(save(old.Version), api.Error{Code: "plan_requires_line"}), "last node removed")
	r := read()
	expect(t, r.Version == old.Version && r.Name == "新套餐" && r.Prices[0].Amount == 1500, "partial update")
	must(t, save(old.Version, group.ID))
	expect(t, read().Bandwidth == 0, "unlimited not restored")
	expect(t, save(old.Version, group.ID) != nil, "stale edit accepted")

	toggle := func(version, field string, on bool) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/plans/switch", map[string]any{"plan": p.ID, "version": version, "field": field, "enabled": on}, nil)
	}
	before := read()
	must(t, toggle(before.Version, "renewable", true))
	expect(t, toggle(before.Version, "visible", false) != nil, "accepted stale toggle")
	both := read()
	expect(t, both.Visible && both.Renewable, "renewal changed visibility")
	must(t, toggle(both.Version, "visible", false))
	off := read()
	expect(t, !off.Visible && off.Renewable && off.Prices[0].Amount == 2000 && off.Groups[0] == group.ID, "unlisting lost settings")
	c.Visible = false
	c.Renewable = true
	must(t, save(off.Version))
	expect(t, errors.Is(toggle(read().Version, "visible", true), api.Error{Code: "plan_requires_line"}), "listed without nodes")
	expect(t, !read().Visible && read().Renewable, "failed toggle changed flags")
}
