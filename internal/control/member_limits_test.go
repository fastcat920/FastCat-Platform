package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestMemberLimitsAndSync(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.publish(t, "localhost:12346")
	type M = map[string]any
	get := func() api.MemberInfo {
		var page api.MemberPage
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", M{"matchAny": true, "conditions": []M{{"field": "balance", "op": ">", "value": "999"}, {"field": "email", "op": "=", "value": mail}}}, &page))
		expect(t, len(page.Members) == 1, "OR search")
		return page.Members[0]
	}
	save := func(sync bool) {
		var rows []struct {
			api.CatalogItem
			Version string
		}
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/catalog", nil, &rows))
		for _, r := range rows {
			if r.Plan == "test" {
				must(t, f.admin.Do(ctx, "POST", "/v1/admin/plans/save", M{"plan": api.Plan{ID: "test", Name: "升级", Devices: 5, Quota: 3 << 30, Bandwidth: 50}, "product": api.Product{Plan: "test", Prices: []api.Price{{Months: 1, Amount: 1500}}}, "version": r.Version, "groups": []string{}, "sync_existing": sync}, nil))
				return
			}
		}
		t.Fatal("plan missing")
	}
	batch := func(u api.MemberInfo, l M) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/members/batch", M{"action": "limits", "limits": l, "reason": "test", "members": []M{{"id": u.ID, "revision": u.Revision}}}, nil)
	}
	u := get()
	save(false)
	expect(t, get().Quota == 1<<30 && get().Limit == 2, "preserve previous limits")
	expect(t, batch(u, M{"devices": 9}) != nil, "stale revision")
	expect(t, batch(get(), M{"devices": 201}) != nil, "invalid device count")
	must(t, batch(get(), M{"devices": 9, "bandwidth": 0}))
	save(true)
	u = get()
	expect(t, u.Quota == 3<<30 && u.Limit == 9, "sync overwrote override")
	var bw int
	read := func() {
		must(t, f.db.QueryRow(ctx, "SELECT bandwidth_mbps FROM account_plans WHERE account_id=$1", u.ID).Scan(&bw))
	}
	read()
	expect(t, bw == 0, "unlimited override")
	must(t, batch(u, M{"devices": -1, "bandwidth": -1}))
	read()
	expect(t, bw == 50 && get().Limit == 5, "restore plan")
	u = get()
	_, err := f.db.Exec(ctx, "UPDATE accounts SET used=333,bonus_bytes=123 WHERE id=$1", u.ID)
	must(t, err)
	patch := M{"action": "extend", "days": 5, "reason": "test", "members": []M{{"id": u.ID, "revision": u.Revision}, {"id": "missing", "revision": 1}}}
	submit := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/members/batch", patch, nil) }
	expect(t, submit() != nil && get().Expires == u.Expires, "partial extension")
	patch["members"] = []M{{"id": u.ID, "revision": u.Revision}}
	must(t, submit())
	expect(t, get().Expires == u.Expires+5*86400, "extension")
	must(t, batch(get(), M{"quota": 2 << 30, "bandwidth": 22}))
	device := f.device(t)
	_, err = device.Login(ctx, mail, pass, "phone")
	must(t, err)
	var profile api.Account
	must(t, device.Do(ctx, "GET", "/v1/account", nil, &profile))
	expect(t, profile.Bandwidth == 22 && profile.Quota == (2<<30)+123 && get().Usage == 333, "effective account usage")
	support, _ := f.staffAccount(t, "ordinary", "support")
	expect(t, support.Do(ctx, "POST", "/v1/admin/members/batch", M{"action": "limits", "limits": M{"devices": 11}, "reason": "test", "members": []M{{"id": u.ID, "revision": get().Revision}}}, nil) != nil && get().Limit == 5, "unauthorized limits")

}
