package control_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

func verifyOpening(t *testing.T, f *fixture, x *control.FCBoardSnapshot) {
	t.Helper()
	report, e := f.svc.ReconcileFCBoard(t.Context(), x)
	if e != nil || !report.Passed || report.Checks < 39 || report.ProductionAuthorized || len(report.Failures) > 0 {
		t.Fatalf("opening verification %+v %v", report, e)
	}
}

func TestFCBoardHandoffReadback(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"wallets", `UPDATE accounts a SET balance=1250-a.balance FROM fcboard_users u WHERE u.account_id=a.id AND u.legacy_id IN (123,125)`},
		{"settled_payees", `UPDATE imported_reward_history r SET payee=(SELECT account_id FROM fcboard_users WHERE legacy_id=CASE WHEN r.net=100 THEN 125 ELSE 124 END)`},
		{"orders", `UPDATE fcboard_orders SET charged=charged+1 WHERE charged>0`},
		{"orders", `UPDATE orders SET quote=quote || '{"final":-1}'::jsonb WHERE id IN (SELECT order_id FROM fcboard_orders)`},
		{"catalog", `UPDATE products SET config=config || '{"renewable":true}'::jsonb WHERE plan_id IN (SELECT plan_id FROM fcboard_plans)`},
		{"catalog", `UPDATE products SET config=config || '{"prices":[{"months":1,"amount":1}]}'::jsonb WHERE plan_id IN (SELECT plan_id FROM fcboard_plans)`},
		{"catalog", `UPDATE plans SET name=name||'-changed' WHERE id IN (SELECT plan_id FROM fcboard_plans)`},
		{"operator_isolation", `INSERT INTO staff(id,email,name,role,secret,account_id) SELECT a.id,a.email,'Imported','support',a.secret,a.id
			FROM accounts a JOIN fcboard_users u ON u.account_id=a.id WHERE u.legacy_id=123`},
		{"login_state", `UPDATE accounts SET rekey=NOT rekey WHERE id IN (SELECT account_id FROM fcboard_users WHERE legacy_id=123)`},
		{"native_grants", `INSERT INTO access_lines(group_id,line_id) SELECT group_id,'other' FROM fcboard_groups WHERE legacy_id=8`},
		{"native_grants", `UPDATE lines SET rate_bp=10000 WHERE id='direct'`},
		{"native_readiness", `UPDATE agents SET enabled=false WHERE id='exit'`},
		{"group_decisions", `DELETE FROM fcboard_line_decisions WHERE legacy_id=7`},
		{"batch_receipts", `DELETE FROM fcboard_batches WHERE opening`},
		{"usage_days", `UPDATE imported_daily_usage SET up=up-1,down=down+1`},
		{"device_ownership", `UPDATE devices SET name='changed' WHERE NOT revoked`},
		{"valid_sessions", `UPDATE fcboard_sessions SET expires=expires-5 WHERE gateway`},
		{"support_messages", `UPDATE support_messages SET body='changed'`},
		{"silent_import", `INSERT INTO notification_events(kind,ref,target) SELECT 'account.device','test',account_id FROM fcboard_users WHERE legacy_id=123`},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := t.Context()
			f := migrationFixture(t)
			prepareHandoffLines(t, f)
			x, _ := handoffSnapshot(t, f)
			_, e := f.svc.ImportFCBoard(ctx, &x, true)
			must(t, e)
			verifyOpening(t, f, &x)
			ct, e := f.db.Exec(ctx, c.sql)
			must(t, e)
			if ct.RowsAffected() == 0 {
				t.Fatal("no mismatch injected")
			}
			r, e := f.svc.ReconcileFCBoard(ctx, &x)
			if r.Passed || r.ProductionAuthorized || !errors.Is(e, control.ErrFCBoardConflict) || !slices.Contains(r.Failures, c.name) {
				t.Fatal("drift not detected", r, e)
			}
		})
	}
}

func TestFCBoardHandoffContinuity(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	tcp, udp := echo(t)
	roots := f.node(t, tcp, udp)
	prepareHandoffLines(t, f)
	x, old := handoffSnapshot(t, f)
	x.Rights.Members[0].Quota = 1 << 30
	x.Handoff.Control["quota_bytes"] = 1 << 30
	bridge := f.svc.FCBoard
	bridge.PublicOrigin = "https://app.invalid"
	bridge.MemberURL = "https://portal.invalid/"
	bridge.NodeLinks = map[int64]control.FCBoardNodeLink{
		71: {Source: x.Source, TokenHash: api.Hash([]byte(fcNodeKey))},
		72: {Source: x.Source, TokenHash: api.Hash([]byte(fcNodeKey))},
	}
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	verifyOpening(t, f, &x)
	const notices = "SELECT count(*) FROM notification_events WHERE kind='account.device'"
	countFC(t, f, notices, 0)
	if st, b := fcRequest(t, f, "GET", "user/getSubscribe", old, ""); st != 200 || !bytes.Contains(b, []byte(`"d":4111`)) {
		t.Fatal("initial legacy session", st)
	}
	if st, b := fcRequest(t, f, "POST", "user/order/save", testDG, ""); st != 409 || !bytes.Contains(b, []byte("https://portal.invalid/")) {
		t.Fatal("old commerce route", st)
	}
	countFC(t, f, "SELECT count(*) FROM orders", 3)
	if st, b := fcRequest(t, f, "GET", "server/UniProxy/user"+fcNodeQuery, "", ""); st != 200 || !bytes.Contains(b, []byte(`"id":123`)) {
		t.Fatal("FCN admission", st)
	}
	for range 2 {
		if st := fcPushWith(f, "LABHANDOFF1234567890123", `{"123":[40,9]}`); st != 200 {
			t.Fatal("carry-over batch", st)
		}
	}
	// FCN applies 1.25x separately per direction (50 + 11 bytes).
	countFC(t, f, "SELECT count(*) FROM accounts WHERE used=7172", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_usage", 1)
	a := f.device(t)
	_, e = a.ExchangeFCBoard(ctx, testDG, "Android")
	must(t, e)
	if st, _ := fcRequest(t, f, "GET", "user/info", testDG, ""); st != 401 {
		t.Fatal("consumed legacy session valid", st)
	}
	countFC(t, f, "SELECT count(*) FROM active_devices", 1)
	countFC(t, f, notices, 1)
	var nw api.Network
	must(t, a.Do(ctx, "GET", "/v1/client/network", nil, &nw))
	if len(nw.Lines) != 1 || nw.Lines[0].ID != "direct" {
		t.Fatal("unexpected visible FCP lines", len(nw.Lines))
	}
	if _, e = a.Grant(ctx, "other"); e == nil {
		t.Fatal("other group grant")
	}
	ca, e := a.Connect(ctx, f.line, roots)
	must(t, e)
	defer ca.CloseWithError(0, "done")
	roundtrip(t, ca, tcp, false)
	roundtrip(t, ca, udp, true)
	// Native accounting carries partial bytes between reports.
	const want = 7172 + 4*811*12500/10000
	var profile api.Account
	eventually(t, 6*time.Second, func() bool {
		must(t, a.Do(ctx, "GET", "/v1/account", nil, &profile))
		return profile.Used == want
	})
	var legacy struct {
		Data struct{ U, D int64 } `json:"data"`
	}
	if st, b := fcRequest(t, f, "GET", "user/getSubscribe", old, ""); st != 200 || json.Unmarshal(b, &legacy) != nil || legacy.Data.U+legacy.Data.D != profile.Used || legacy.Data.U < 3050 || legacy.Data.D < 4122 {
		t.Fatal("stale legacy usage after FCP exchange", st, legacy.Data.U, legacy.Data.D)
	}
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	if e != nil || !r.Replay {
		t.Fatal("replay failed", e)
	}
	countFC(t, f, "SELECT count(*) FROM accounts WHERE used=$1", 1, want)
	if result, e := f.svc.ReconcileFCBoard(ctx, &x); !errors.Is(e, control.ErrFCBoardConflict) || result.Passed {
		t.Fatal("opening after consumption accepted")
	}
	t.Log("FCN 7111 + 61 and FCP 4055, exact billed bytes", profile.Used)
}

func TestFCBoardHandoffRenewal(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	prepareHandoffLines(t, f)
	x, old := handoffSnapshot(t, f)
	f.svc.PaymentKey = secureRandom(32)
	f.svc.FCBoard.PublicOrigin = "https://app.invalid"
	f.svc.FCBoard.MemberURL = "https://portal.invalid/"
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	verifyOpening(t, f, &x)
	buyer := &saleFixture{fixture: f, t: t, user: f.device(t), key: f.svc.PaymentKey}
	_, e = buyer.user.ExchangeFCBoard(ctx, testDG, "iOS")
	must(t, e)
	account := func() api.Account {
		var out api.Account
		must(t, buyer.user.Do(ctx, "GET", "/v1/account", nil, &out))
		return out
	}
	before := account()
	expect(t, before.Used == 7111 && before.Bandwidth == 150 && before.Devices == 1 && before.Quota == 8000, "effective terms changed")
	// Imported price lists remain unavailable until staff approve the renewal terms.
	cart := api.Cart{Plan: before.Plan, Months: 3, Action: "purchase"}
	if e = buyer.user.Do(ctx, "POST", "/v1/store/quote", cart, nil); e == nil {
		t.Fatal("historical plan was sold before review")
	}
	buyer.adminPost("products", api.Product{Plan: before.Plan, Renewable: true, Prices: x.Rights.Plans[0].Prices})
	quote, checkout := buyer.prepare(before.Plan, 3, "renew-after-move")
	if quote.Kind != "renew" || quote.ResetOnRenew || quote.Payable <= 0 {
		t.Fatal("unexpected renewal terms", quote.Kind, quote.ResetOnRenew, quote.Payable)
	}
	first := buyer.place(checkout)
	if retry := buyer.place(checkout); retry.ID != first.ID {
		t.Fatal("double purchase")
	}
	done := buyer.pay(first)
	after := account()
	if after.Expires <= before.Expires || after.Expires != done.ServiceUntil || after.Period != before.Period ||
		after.Used != before.Used || after.Quota != before.Quota || after.Devices != before.Devices ||
		after.Bandwidth != before.Bandwidth || after.Plan != before.Plan || after.ResetAt != before.ResetAt {
		t.Fatal("renewal must extend expiry without taking held terms or adding a second reset")
	}
	var legacy struct {
		Data struct {
			Expires int64 `json:"expired_at"`
			U, D    int64
		} `json:"data"`
	}
	if st, b := fcRequest(t, f, "GET", "user/getSubscribe", old, ""); st != 200 || json.Unmarshal(b, &legacy) != nil ||
		legacy.Data.Expires != after.Expires || legacy.Data.U+legacy.Data.D != after.Used {
		t.Fatal("legacy entitlement not refreshed", st)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_orders", 3)
	countFC(t, f, "SELECT count(*) FROM orders", 4)
	countFC(t, f, "SELECT count(*) FROM imported_reward_history", 2)
	countFC(t, f, "SELECT count(*) FROM authorized_account_lines a JOIN fcboard_users u USING(account_id) WHERE u.legacy_id=123 AND a.line_id='direct'", 1)
}

func TestFCBoardHandoffDesk(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	prepareHandoffLines(t, f)
	x, _ := handoffSnapshot(t, f)
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	verifyOpening(t, f, &x)
	// An open old ticket must be serviceable even with no new member message.
	seat, _ := f.staffAccount(t, "handoffdesk", "support")
	unrelated, _ := f.staffAccount(t, "handoffother", "support")
	waiting := fetchDeskQueue(t, seat, "waiting", "", 0)
	if waiting.Total != 1 || len(waiting.Items) != 1 {
		t.Fatal("open support ticket missing from staff queue")
	}
	id := waiting.Items[0].ID
	path := "/v1/admin/support/" + id + "/"
	var preview api.ChatPage
	must(t, seat.Do(ctx, "POST", path+"preview", struct{}{}, &preview))
	if len(preview.Messages) != 1 || preview.Messages[0].Text != "Open issue" {
		t.Fatal("incorrect round in staff preview")
	}
	member := f.device(t)
	_, e = member.ExchangeFCBoard(ctx, testDG, "iOS")
	must(t, e)
	var thread api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	if thread.ID != id {
		t.Fatal("new client lost existing conversation")
	}
	stranger := f.device(t)
	_, e = stranger.Login(ctx, mail, pass, "unrelated")
	must(t, e)
	if e = stranger.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: id}, nil); e == nil {
		t.Fatal("another member saw a migrated ticket")
	}
	must(t, seat.Do(ctx, "POST", path+"claim", nil, nil))
	if e = unrelated.Do(ctx, "POST", path+"preview", struct{}{}, nil); e == nil {
		t.Fatal("another seat saw an assigned conversation")
	}
	old := preview.Messages[0]
	post := api.ChatPost{Thread: id, Key: "post-migration", Round: old.Round, ReplyTo: old.Seq, Text: "Handled after migration"}
	for range 2 {
		must(t, seat.Do(ctx, "POST", "/v1/admin/support/send", post, nil))
	}
	var page api.ChatPage
	must(t, member.Do(ctx, "POST", "/v1/support/messages", api.ChatCursor{Thread: id, After: old.Seq}, &page))
	n := 0
	for _, m := range page.Messages {
		if m.Text == post.Text {
			n++
		}
	}
	if n != 1 {
		t.Fatal("staff response lost or delivered twice", n)
	}
	countFC(t, f, "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND op_key LIKE 'fcboard-%'", 3, id)

	// The gateway and the PostgreSQL clock can straddle a second boundary.
	// Model a last reply timestamp just ahead of the database's closing time.
	_, e = f.db.Exec(ctx, `UPDATE support_rounds SET first_human=floor(extract(epoch FROM clock_timestamp()))::bigint+5
		WHERE thread_id=$1 AND round_no=$2 AND first_human>=started AND ended=0`, id, old.Round)
	must(t, e)
	must(t, seat.Do(ctx, "POST", path+"close", nil, nil))
	countFC(t, f, `SELECT count(*) FROM support_rounds WHERE thread_id=$1 AND round_no=$2
		AND ended>=first_human AND first_human>=started`, 1, id, old.Round)
}
