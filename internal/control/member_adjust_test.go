package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestAccountActions(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, _ := f.staffAccount(t, "adjuster", "manager")
	staff, _ := f.staffAccount(t, "viewer", "support")
	var users api.MemberPage
	must(t, manager.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{Query: mail}, &users))
	u := users.Members[0]
	path := "/v1/admin/members/" + u.ID
	var traffic struct{ Days []any }
	must(t, staff.Do(ctx, "GET", path+"/traffic", nil, &traffic))
	body := map[string]any{"action": "balance", "revision": u.Revision, "amount": 500, "reason": "test"}
	apply := func() error { return manager.Do(ctx, "POST", path+"/adjust", body, nil) }
	expect(t, staff.Do(ctx, "POST", path+"/adjust", body, nil) != nil, "staff changed balance")
	must(t, apply())
	expect(t, apply() != nil, "replayed")
	body["revision"] = u.Revision + 1
	body["before"] = 500
	body["amount"] = -501
	expect(t, apply() != nil, "overdraft")
	body["amount"] = -200
	must(t, apply())
	noticeCount(t, f, "SELECT count(*) FROM money_ledger WHERE event='manual_adjust'", 2)
	var period int64
	must(t, f.db.QueryRow(ctx, "UPDATE accounts SET used=900 WHERE id=$1 AND balance=300 AND carried_balance=300 RETURNING period", u.ID).Scan(&period))
	body = map[string]any{"action": "reset", "revision": u.Revision + 2, "before": 900, "period": period, "plan": u.Plan, "reason": "test"}
	must(t, apply())
	expect(t, apply() != nil, "reset twice")
	var n int64
	must(t, f.db.QueryRow(ctx, "SELECT period FROM accounts WHERE id=$1 AND used=0", u.ID).Scan(&n))
	expect(t, n == period+1, "period")
}
