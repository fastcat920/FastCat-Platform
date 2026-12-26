package control_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMailChannel(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	cfg := map[string]any{"host": "smtp.example.org", "port": 465, "username": "me", "encryption": "ssl", "from": "ops@example.org", "name": "FastCat", "template": "classic", "expire": true, "traffic": true, "coupon": true}
	req := map[string]any{"revision": 0, "enabled": true, "settings": cfg, "password": "sample-secret-123"}
	save := func() error { return f.admin.Do(ctx, "POST", "/v1/admin/mail/save", req, nil) }
	must(t, save())
	var body json.RawMessage
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/mail", nil, &body))
	expect(t, !strings.Contains(string(body), "sample-secret-123"), "leaked")
	expect(t, save() != nil, "stale revision")
	req["revision"] = 1
	req["password"] = ""
	cfg["host"] = "smtp.other.example"
	expect(t, save() != nil, "credential reuse on changed destination")
	cfg["host"] = "smtp.example.org"
	must(t, save())
	exec := func(sql string) { _, err := f.db.Exec(ctx, sql); must(t, err) }
	exec(`UPDATE accounts SET used=1030000000; INSERT INTO coupons(id,account_id,data) SELECT 'fixture',id,'{"title":"优惠"}' FROM accounts`)
	must(t, f.svc.QueueMailForTest(ctx))
	must(t, f.svc.QueueMailForTest(ctx))
	count := func(want int) {
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM member_messages").Scan(&n))
		if n != want {
			t.Fatalf("messages %d expected %d", n, want)
		}
	}
	count(3)
	exec("DELETE FROM member_messages")
	must(t, f.svc.QueueMailForTest(ctx))
	count(0)
	exec("UPDATE accounts SET period=period+1")
	must(t, f.svc.QueueMailForTest(ctx))
	count(1)
	exec("UPDATE accounts SET used=0")
	must(t, f.svc.DispatchMemberForTest(ctx))
	var attempts int
	must(t, f.db.QueryRow(ctx, "SELECT attempts FROM member_messages").Scan(&attempts))
	expect(t, attempts == 0, "sent obsolete warning")
	req["revision"] = 2
	req["enabled"] = false
	must(t, save())
	count(0)
}
