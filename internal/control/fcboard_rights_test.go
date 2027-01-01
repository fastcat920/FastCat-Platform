package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"testing"
	"time"
)

func fcRights(t *testing.T) control.FCBoardSnapshot {
	x := snapshot(t)
	expiry := time.Now().AddDate(0, 6, 0).Unix()
	x.Rights = &control.FCBoardRights{Zone: "Asia/Shanghai", DefaultReset: 0,
		Groups:  []control.FCBoardGroup{{ID: 7, Name: "海外 7"}, {ID: 8, Name: "海外 8"}},
		Plans:   []control.FCBoardPlan{{ID: 100, Name: "季卡", English: "Quarter", Group: 7, GiB: 100, Devices: 1, Speed: 300, Prices: []api.Price{{Months: 3, Amount: 1600}}, Visible: true, Renewable: true}},
		Members: []control.FCBoardEntitlement{{User: 123, Plan: 100, Group: 8, Quota: 8000, Upload: 3000, Download: 4111, Devices: 0, Speed: 150, Expires: &expiry}}}
	return x
}
func TestFCBoardEntitlements(t *testing.T) {
	f := migrationFixture(t)
	x := fcRights(t)
	ctx := t.Context()
	x.Users = append(x.Users, migratedUser(124), migratedUser(125), migratedUser(126))
	past := x.Captured - 100
	x.Rights.Members = append(x.Rights.Members, control.FCBoardEntitlement{User: 124, Plan: 100, Group: 7, Quota: 2000, Devices: 4, Speed: 8, Independent: true},
		control.FCBoardEntitlement{User: 125, Plan: 100, Group: 0, Quota: 2000, Devices: 1, Expires: &past, Upload: 3001}, control.FCBoardEntitlement{User: 126})
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if r.Permanent != 1 || r.Unlimited != 1 || r.Rights != 4 || r.Plans != 1 || r.Groups != 2 {
		t.Fatal(r)
	}
	countFC(t, f, "SELECT count(*) FROM products p JOIN fcboard_plans f USING(plan_id) WHERE config->>'visible'='false' AND config->>'renewable'='false'", 1)
	countFC(t, f, "SELECT count(*) FROM plans p JOIN fcboard_plans f ON f.plan_id=p.id WHERE quota=107374182400", 1)
	countFC(t, f, `SELECT count(*) FROM accounts a JOIN fcboard_users f ON f.account_id=a.id JOIN account_plans p ON p.account_id=a.id
 WHERE f.legacy_id=123 AND p.quota=8000 AND p.bandwidth_mbps=150 AND a.used=7111 AND a.expires=$1 AND a.reset_at>$2 AND p.device_limit=0`, 1, *x.Rights.Members[0].Expires, x.Captured)
	countFC(t, f, `SELECT count(*) FROM account_plan_groups a JOIN fcboard_groups g USING(group_id) JOIN fcboard_users f USING(account_id) WHERE f.legacy_id=123 AND g.legacy_id=8`, 1)
	countFC(t, f, `SELECT count(*) FROM accounts a JOIN fcboard_users f ON a.id=f.account_id WHERE f.legacy_id=124 AND custom_devices=4 AND reset_at=0 AND expires>200000000000`, 1)
	countFC(t, f, `SELECT count(*) FROM accounts a JOIN fcboard_users f ON a.id=f.account_id WHERE f.legacy_id=125 AND cardinality(held_groups)=0 AND used=3001 AND reset_at=0`, 1)
	countFC(t, f, `SELECT count(*) FROM accounts a JOIN fcboard_users f ON a.id=f.account_id WHERE f.legacy_id=126 AND plan_id='未开通' AND expires=0`, 1)
	for i := 0; i < 3; i++ {
		c := f.device(t)
		_, e = c.Login(ctx, x.Users[0].Email, pass, "legacy")
		must(t, e)
	}
	// A different plan must clear the grandfathered entitlement and calendar.
	_, e = f.db.Exec(ctx, `UPDATE accounts SET plan_id='未开通',expires=0,reset_at=0 WHERE id=(SELECT account_id FROM fcboard_users WHERE legacy_id=123)`)
	must(t, e)
	countFC(t, f, `SELECT count(*) FROM subscription_calendars c JOIN fcboard_users f USING(account_id) WHERE f.legacy_id=123`, 0)
	c := f.device(t)
	_, e = c.Login(ctx, x.Users[0].Email, pass, "rejected")
	if e == nil {
		t.Fatal("changed plan kept unlimited enrollment")
	}
}
func TestFCBoardCalendarMaintenance(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	x := fcRights(t)
	x.Captured = time.Date(2025, 1, 31, 5, 0, 0, 0, time.UTC).Unix()
	expiry := time.Date(2025, 8, 31, 5, 0, 0, 0, time.UTC).Unix()
	x.Rights.Members[0].Expires = &expiry
	x.Rights.DefaultReset = 1
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	start := time.Date(2025, 2, 27, 16, 0, 0, 0, time.UTC).Unix()
	query := `SELECT count(*) FROM accounts a JOIN fcboard_users f ON f.account_id=a.id WHERE a.period=$1 AND a.used=$2 AND a.reset_at=$3`
	countFC(t, f, query, 1, 1, 7111, start)
	must(t, f.svc.Maintain(ctx, start-1))
	countFC(t, f, query, 1, 1, 7111, start)
	must(t, f.svc.Maintain(ctx, start))
	must(t, f.svc.Maintain(ctx, start))
	countFC(t, f, query, 1, 2, 0, time.Date(2025, 3, 30, 16, 0, 0, 0, time.UTC).Unix())
	must(t, f.svc.Maintain(ctx, expiry-10))
	countFC(t, f, query, 1, 7, 0, 0)
}
func TestFCBoardEntitlementConflicts(t *testing.T) {
	f := migrationFixture(t)
	for _, edit := range []func(*control.FCBoardRights){
		func(r *control.FCBoardRights) { r.DefaultReset = 3 },
		func(r *control.FCBoardRights) { r.Zone = "UTC" },
		func(r *control.FCBoardRights) { r.Members[0].Plan = 99 },
		func(r *control.FCBoardRights) { r.Members[0].Group = 42 },
		func(r *control.FCBoardRights) { r.Members[0].Quota = 0 },
		func(r *control.FCBoardRights) { r.Members[0].Download = 1 << 62 },
		func(r *control.FCBoardRights) { r.Members = nil },
		func(r *control.FCBoardRights) { r.Plans[0].Devices = 201 },
	} {
		x := fcRights(t)
		edit(x.Rights)
		r, e := f.svc.ImportFCBoard(t.Context(), &x, true)
		if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 {
			t.Fatal(r, e)
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_plans", 0)
		countFC(t, f, "SELECT count(*) FROM fcboard_users", 0)
	}
}
