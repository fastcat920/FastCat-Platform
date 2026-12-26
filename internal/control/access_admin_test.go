package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestPanelGroups(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "phone")
	must(t, e)
	var created struct{ ID string }
	path := "/v1/admin/access-groups"
	input := map[string]any{"name": "权限组", "lines": []string{"direct"}, "plans": []string{"test"}}
	must(t, f.admin.Do(ctx, "POST", path, input, &created))
	var list struct {
		Groups []any
		Lines  []any
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list.Groups) == 1 && len(list.Lines) == 1, "list failed")
	n, e := c.Network(ctx)
	must(t, e)
	expect(t, len(n.Lines) == 1, "duplicate")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/test/lines", api.PlanLinesChange{Revision: f.coverage(t, "test").Revision, Remove: []string{"direct"}}, nil))
	_, e = c.Grant(ctx, "direct")
	must(t, e)
	input["id"] = created.ID
	input["revision"] = 1
	input["lines"] = []string{}
	expect(t, errors.Is(f.admin.Do(ctx, "POST", path, input, nil), api.Error{Code: "plan_requires_line"}), "missing guard")
	f.backupLine(t, "test")
	must(t, f.admin.Do(ctx, "POST", path, input, nil))
	_, e = c.Grant(ctx, "direct")
	expect(t, e != nil, "stale authorization")
	expect(t, f.admin.Do(ctx, "POST", path, input, nil) != nil, "stale edit")
}
func TestPanelAssign(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	f.svc.PaymentKey = make([]byte, 32)
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/products", api.Product{Plan: "test", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 1500}}}, nil))
	path := "/v1/admin/orders/assign"
	input := map[string]any{"email": mail, "cart": api.Cart{Plan: "test", Months: 1, Action: "purchase"}}
	var q api.Quote
	must(t, f.admin.Do(ctx, "POST", path, input, &q))
	input["expected"] = q.Version
	input["expires"] = q.ValidUntil
	input["key"] = "example-key-001"
	var a, b api.Order
	must(t, f.admin.Do(ctx, "POST", path, input, &a))
	must(t, f.admin.Do(ctx, "POST", path, input, &b))
	expect(t, a.ID != "" && a.ID == b.ID && a.Quote.Payable == 1500, "duplicate or incorrect amount")
}

func TestPanelOverridesAndSort(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	post := func(path string, v, out any) error { return f.admin.Do(ctx, "POST", "/v1/admin/"+path, v, out) }
	must(t, post("plans", api.Plan{ID: "silver", Name: "Silver", Devices: 2, Quota: 2 << 30}, nil))
	f.backupLine(t, "silver")
	must(t, post("plans/sort", map[string]any{"before": []string{"test", "silver"}, "after": []string{"silver", "test"}}, nil))
	var lines []string
	must(t, f.db.QueryRow(ctx, "SELECT array_agg(id ORDER BY display_rank,name,id) FROM lines").Scan(&lines))
	must(t, post("lines/sort", map[string]any{"before": lines, "after": []string{lines[1], lines[0]}}, nil))
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "phone")
	must(t, e)
	var created struct{ ID string }
	must(t, post("access-groups", map[string]any{"name": "备用", "lines": []string{"backup"}}, &created))
	var users api.MemberPage
	must(t, post("members/search", api.MemberFilter{Query: mail}, &users))
	u := users.Members[0]
	input := map[string]any{"action": "group", "group": created.ID, "reason": "test", "members": []any{map[string]any{"id": u.ID, "revision": u.Revision}}}
	must(t, post("members/batch", input, nil))
	n, e := c.Network(ctx)
	must(t, e)
	expect(t, len(n.Lines) == 1 && n.Lines[0].ID == "backup", "unexpected override")
	_, e = c.Grant(ctx, "direct")
	expect(t, e != nil, "override bypass")
	_, e = c.Grant(ctx, "backup")
	must(t, e)
	expect(t, post("access-groups", map[string]any{"name": "备用", "id": created.ID, "revision": 1, "lines": []string{}}, nil) != nil, "lost last override line")
	input["group"] = ""
	input["members"] = []any{map[string]any{"id": u.ID, "revision": u.Revision + 1}}
	must(t, post("members/batch", input, nil))
	_, e = c.Grant(ctx, "direct")
	must(t, e)
}
