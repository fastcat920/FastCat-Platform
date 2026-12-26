package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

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
	must(t, save("", group.ID))
	old := read()
	expect(t, old.Version != "" && len(old.Groups) == 1 && old.Groups[0] == group.ID, "group not saved")
	p.Name = "修改"
	c.Prices[0].Amount = 2000
	expect(t, errors.Is(save(old.Version), api.Error{Code: "plan_requires_line"}), "last node removed")
	r := read()
	expect(t, r.Version == old.Version && r.Name == "新套餐" && r.Prices[0].Amount == 1500, "partial update")
	must(t, save(old.Version, group.ID))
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
