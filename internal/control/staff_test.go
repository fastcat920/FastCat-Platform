package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/client"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func (f *fixture) staffAccount(t *testing.T, name, role string) (client.Client, api.Staff) {
	t.Helper()
	c := f.device(t)
	v := api.StaffWrite{Email: name + "@example.invalid", Name: name, Role: role, Password: "Dedicated-test-only-" + name}
	var u api.Staff
	must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/staff", v, &u))
	pub, e := c.Key.PublicKey()
	must(t, e)
	var session api.StaffAuth
	must(t, c.Do(t.Context(), "POST", "/v1/staff/login", api.Login{Name: "seat", Email: v.Email, Password: v.Password, Public: pub}, &session))
	expect(t, reflect.DeepEqual(session.Staff, u) && session.Token != "" && session.Expires > time.Now().Unix(), "employee session")
	c.Token = session.Token
	return c, u
}
func TestStaffBrowserRenewal(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c, u := f.staffAccount(t, "browser", "manager")
	pub, e := c.Key.PublicKey()
	must(t, e)
	for _, remember := range []bool{false, true} {
		c.Token = ""
		var session api.StaffAuth
		now := time.Now().Unix()
		must(t, c.Do(ctx, "POST", "/v1/staff/login", map[string]any{"email": u.Email, "password": "Dedicated-test-only-browser", "name": "browser", "public_key": pub, "browser": true, "remember": remember}, &session))
		c.Token = session.Token
		ttl := int64(86400)
		if remember {
			ttl *= 7
		}
		expect(t, session.Expires >= now+ttl && session.Expires <= time.Now().Unix()+ttl, "invalid initial expiry")
		digest := api.Hash([]byte(c.Token))
		renew := func() (int64, error) {
			var result struct{ Expires int64 }
			err := c.Do(ctx, "POST", "/v1/admin/session/renew", map[string]any{}, &result)
			return result.Expires, err
		}
		noticeExec(t, f, "UPDATE staff_sessions SET expires=$1 WHERE digest=$2", now+600, digest)
		expires, e := renew()
		must(t, e)
		expect(t, expires >= now+86400, "active session not extended")
		noticeExec(t, f, "UPDATE staff_sessions SET expires=$1,renew_until=$2 WHERE digest=$3", now+600, now+900, digest)
		expires, e = renew()
		must(t, e)
		expect(t, expires == now+900, "absolute limit bypassed")
		noticeExec(t, f, "UPDATE staff_sessions SET expires=$1 WHERE digest=$2", now-10, digest)
		_, e = renew()
		expect(t, e != nil, "expired ticket renewed")
	}
}
func TestStaffRoles(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	support, u := f.staffAccount(t, "help", "support")
	ops, _ := f.staffAccount(t, "network", "ops")
	finance, _ := f.staffAccount(t, "cash", "finance")
	writer, _ := f.staffAccount(t, "publisher", "publisher")
	blocked := api.Error{Code: "forbidden"}
	for _, c := range []client.Client{support, ops, writer, finance} {
		must(t, c.Do(ctx, "GET", "/v1/admin/me", nil, nil))
		expect(t, errors.Is(c.Do(ctx, "GET", "/v1/admin/staff", nil, nil), blocked), "staff disclosure")
		expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "staff became customer")
		expect(t, errors.Is(c.Do(ctx, "POST", "/v1/admin/accounts", nil, nil), blocked), "unauthorized change")
	}
	must(t, finance.Do(ctx, "GET", "/v1/admin/summary", nil, nil))
	must(t, ops.Do(ctx, "GET", "/v1/admin/fleet", nil, nil))
	must(t, ops.Do(ctx, "GET", "/v1/admin/network", nil, nil))
	expect(t, errors.Is(ops.Do(ctx, "POST", "/v1/admin/deployments", api.Deployment{}, nil), blocked), "operator bypassed preview")
	expect(t, errors.Is(ops.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{}, nil), blocked), "operator saw members")
	expect(t, errors.Is(finance.Do(ctx, "GET", "/v1/admin/network", nil, nil), blocked), "finance saw topology")
	expect(t, errors.Is(support.Do(ctx, "GET", "/v1/admin/summary", nil, nil), blocked), "support saw revenue")
	expect(t, errors.Is(finance.Do(ctx, "GET", "/v1/admin/fleet", nil, nil), blocked), "finance saw network")
	copy := f.device(t)
	copy.Token = support.Token
	expect(t, copy.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "stolen token worked")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/staff/"+u.ID+"/disable", nil, nil))
	expect(t, support.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "disabled seat works")
	must(t, ops.Do(ctx, "POST", "/v1/admin/logout", nil, nil))
	expect(t, ops.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "old session")
	var logs []api.Audit
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/audit", nil, &logs))
	denied, disabled := 0, false
	for _, item := range logs {
		if item.Outcome == "denied" {
			denied++
		}
		if item.Outcome == "ok" && item.Target == u.ID && item.Action == "POST /v1/admin/staff/{id}/disable" {
			disabled = true
		}
	}
	expect(t, denied == 12 && disabled, "incomplete audit %d", denied)
}

func TestNamedManagerRecovery(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	next := &control.Server{DB: f.db, Key: f.svc.Key}
	expect(t, next.Migrate(ctx) != nil, "no recovery identity")
	first, a := f.staffAccount(t, "first", "manager")
	must(t, next.Migrate(ctx))
	mux := http.NewServeMux()
	next.Register(mux)
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	bootstrap := f.admin
	bootstrap.HTTP = server.Client()
	bootstrap.Base = server.URL
	expect(t, bootstrap.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "removed bootstrap still valid")
	first.HTTP, first.Base = server.Client(), server.URL
	must(t, first.Do(ctx, "GET", "/v1/admin/me", nil, nil))
	disable := func(id string) error { return f.admin.Do(ctx, "POST", "/v1/admin/staff/"+id+"/disable", nil, nil) }
	blocked := api.Error{Code: "forbidden"}
	expect(t, errors.Is(disable(a.ID), blocked), "last manager removed")
	_, b := f.staffAccount(t, "second", "manager")
	finished := make(chan error, 2)
	for _, id := range []string{a.ID, b.ID} {
		go func() { finished <- disable(id) }()
	}
	var disabled, stopped int
	for range 2 {
		err := <-finished
		switch {
		case err == nil:
			disabled++
		case errors.Is(err, blocked):
			stopped++
		default:
			t.Fatal(err)
		}
	}
	expect(t, disabled == 1 && stopped == 1, "unsafe concurrent manager changes")
	must(t, next.Migrate(ctx))
}

func TestMultipleJobsAndSeatRevocation(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	dual, employee := f.staffAccount(t, "dual", "finance")
	marketing, _ := f.staffAccount(t, "growth", "operator")
	other, _ := f.staffAccount(t, "agent", "support")
	blocked := api.Error{Code: "forbidden"}
	change := func(rev int64, jobs ...string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/staff/"+employee.ID+"/roles", api.StaffRoles{Revision: rev, Roles: jobs}, nil)
	}
	for _, roles := range [][]string{nil, {"finance", "finance"}, {"admin"}} {
		expect(t, change(1, roles...) != nil, "invalid assignments accepted")
	}
	expect(t, errors.Is(dual.Do(ctx, "POST", "/v1/admin/campaigns/issue", nil, nil), blocked), "cashier issued voucher")
	expect(t, errors.Is(marketing.Do(ctx, "POST", "/v1/admin/orders/sample/complete", nil, nil), blocked), "operator completed order")
	must(t, marketing.Do(ctx, "GET", "/v1/admin/campaigns", nil, nil))
	must(t, change(1, "finance", "support"))
	expect(t, errors.Is(change(1, "manager"), api.Error{Code: "conflict"}), "lost stale update")
	var self api.Staff
	must(t, dual.Do(ctx, "GET", "/v1/admin/me", nil, &self))
	expect(t, self.Role == "finance" && self.HasRole("support") && self.Revision == 2 && !self.HasRole("ops"), "union of jobs")
	must(t, dual.Do(ctx, "GET", "/v1/admin/summary", nil, nil))
	member := f.device(t)
	_, err := member.Login(ctx, mail, pass, "test")
	must(t, err)
	var chat api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &chat))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: chat.ID, Key: "jobtest", Text: "hello"}, nil))
	base := "/v1/admin/support/" + chat.ID + "/"
	must(t, dual.Do(ctx, "POST", base+"claim", nil, nil))
	must(t, member.Do(ctx, "POST", "/v1/support/consent", api.Consent{Thread: chat.ID, Scope: "diagnose", Owner: employee.ID, Seconds: 300}, nil))
	must(t, change(2, "finance"))
	expect(t, errors.Is(dual.Do(ctx, "GET", "/v1/admin/support", nil, nil), blocked), "revoked queue")
	expect(t, errors.Is(dual.Do(ctx, "POST", base+"claim", nil, nil), blocked), "revoked claim")
	must(t, dual.Do(ctx, "GET", "/v1/admin/summary", nil, nil))
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM support_permissions WHERE staff_id=$1", employee.ID).Scan(&n))
	expect(t, n == 0, "permission retained")
	must(t, other.Do(ctx, "POST", base+"claim", nil, nil))
	expect(t, other.Do(ctx, "POST", base+"diagnose", nil, nil) != nil, "inherited another employee's consent")
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE actor=$1 AND role='finance,support' AND outcome='ok' AND action LIKE '%/claim'", employee.ID).Scan(&n))
	expect(t, n == 1, "job history lost")
}
func TestStaffUpgradeReview(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	_, old := f.staffAccount(t, "review", "finance")
	// Restore a prior single-role fixture and run the migrations twice.
	_, e := f.db.Exec(ctx, `UPDATE staff SET enabled=false;
  DROP TRIGGER assist_operator_updated ON staff;
  DROP VIEW assist_allowed_staff;
  ALTER TABLE staff DROP COLUMN IF EXISTS pending_review, DROP COLUMN IF EXISTS extra_roles,DROP COLUMN IF EXISTS revision`)
	must(t, e)
	for range 2 {
		must(t, f.svc.Migrate(ctx))
	}
	var rows []api.Staff
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/staff", nil, &rows))
	for _, x := range rows {
		if x.ID == old.ID {
			expect(t, x.PendingReview && x.Revision == 1 && !x.Enabled && len(x.Roles) == 1 && x.Roles[0] == "finance", "broadened prior job")
			return
		}
	}
	t.Fatal("historical employee missing")
}

func TestReplyCategoriesAndBody(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, _ := f.staffAccount(t, "alice", "support")
	b, _ := f.staffAccount(t, "bob", "support")
	path := "/v1/admin/support/reply-categories"
	for range 2 {
		must(t, a.Do(ctx, "POST", path, map[string]string{"name": "  连接帮助  "}, nil))
	}
	var got []string
	must(t, b.Do(ctx, "GET", path, nil, &got))
	expect(t, len(got) == 1 && got[0] == "连接帮助", "missing shared empty category")
	expect(t, a.Do(ctx, "POST", path, map[string]string{"name": " "}, nil) != nil, "accepted empty category")
	doc := api.Article{ID: "no-title", Kind: "reply", Body: "您好， 请稍候", Category: got[0]}
	must(t, a.Do(ctx, "POST", "/v1/admin/support/replies", doc, &doc))
	expect(t, doc.Title == doc.Body && doc.Category == got[0], "invalid summary")
}
func TestReplyVisibility(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	a, _ := f.staffAccount(t, "alice", "support")
	b, _ := f.staffAccount(t, "bob", "support")
	path := "/v1/admin/support/replies"
	private := api.Article{ID: "a-personal", Kind: "reply", Title: "seat personal", Body: "test", Category: "signup", Personal: true, Published: true}
	must(t, a.Do(ctx, "POST", path, private, &private))
	var list []api.Article
	must(t, a.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list) == 1 && list[0].Personal && list[0].Category == "signup", "lost scope")
	must(t, b.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list) == 0, "personal reply crossed staff")
	expect(t, b.Do(ctx, "POST", path, private, nil) != nil, "another seat changed private")
	private.Personal = false
	expect(t, b.Do(ctx, "POST", path, private, nil) != nil, "another seat made it shared")
	private.ID = "b-shared"
	private.Revision = 0
	must(t, b.Do(ctx, "POST", path, private, nil))
	must(t, a.Do(ctx, "GET", path, nil, &list))
	expect(t, len(list) == 2, "shared reply unavailable")
	must(t, a.Do(ctx, "GET", "/v1/public/articles/web", nil, &list))
	for _, v := range list {
		expect(t, v.Kind != "reply", "published internal content")
	}
}
