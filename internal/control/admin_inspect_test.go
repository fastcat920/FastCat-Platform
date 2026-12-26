package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestAdminEntitlementSources(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	var account string
	must(t, f.db.QueryRow(ctx, "SELECT id FROM accounts WHERE email=$1", mail).Scan(&account))
	type node struct {
		Direct, Enabled, Available bool
		Groups                     []string
	}
	var v struct {
		Nodes                 []node
		Override, Restriction string
		Suspended             bool
		Revision              int64
		Name                  string `json:"plan_name"`
	}
	get := func() {
		t.Helper()
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/members/"+account+"/entitlements", nil, &v))
	}
	get()
	expect(t, len(v.Nodes) == 1 && v.Nodes[0].Direct && v.Nodes[0].Available && v.Restriction == "", "unexpected direct access %+v", v)
	stamp := f.coverage(t, "test").Revision
	var group struct{ ID string }
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/access-groups", map[string]any{"name": "shared", "lines": []string{"direct"}, "plans": []string{"test"}}, &group))
	get()
	expect(t, len(v.Nodes) == 1 && v.Nodes[0].Direct && len(v.Nodes[0].Groups) == 1, "duplicate membership %+v", v)
	snapshot := f.coverage(t, "test")
	expect(t, snapshot.Revision != stamp && len(snapshot.Lines[0].Sources) == 1, "stale coverage")
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/test/lines", api.PlanLinesChange{Revision: stamp, Remove: []string{"direct"}}, nil) != nil, "stale change applied")
	_, err := f.db.Exec(ctx, "INSERT INTO account_access VALUES($1,$2)", account, group.ID)
	must(t, err)
	get()
	expect(t, v.Override == "shared" && !v.Nodes[0].Direct && len(v.Nodes[0].Groups) == 0, "override leaked other sources %+v", v)
	_, err = f.db.Exec(ctx, "UPDATE accounts SET expires=1 WHERE id=$1", account)
	must(t, err)
	get()
	expect(t, v.Restriction == "套餐已到期", "expired preview %+v", v)
	previous := v.Revision
	_, err = f.db.Exec(ctx, "UPDATE accounts SET suspended=true,management_revision=management_revision+1 WHERE id=$1", account)
	must(t, err)
	get()
	expect(t, v.Suspended && v.Revision == previous+1 && v.Name == "双设备" && v.Restriction == "已停用", "outdated member details %+v", v)
	_, err = f.db.Exec(ctx, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires) VALUES('review-order',$1,'one','hash','{}','paid',1,2)`, account)
	must(t, err)
	_, err = f.db.Exec(ctx, "INSERT INTO refunds(reference,order_id,amount,state,created) VALUES('partial','review-order',10,'review',3)")
	must(t, err)
	var h struct{ Refunds []struct{ Amount int } }
	path := "/v1/admin/orders/review-order/history"
	must(t, f.admin.Do(ctx, "GET", path, nil, &h))
	expect(t, len(h.Refunds) == 1 && h.Refunds[0].Amount == 10, "refund missing")
	c, _ := f.staffAccount(t, "support", "support")
	expect(t, c.Do(ctx, "GET", path, nil, &h) != nil, "unauthorized refund access")
}
