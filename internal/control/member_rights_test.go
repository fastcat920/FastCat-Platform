package control_test

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestMemberRightsLifecycle(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	manager, actor := f.staffAccount(t, "primary", "manager")
	noticeExec(t, f, "UPDATE staff SET pending_review=true WHERE id=$1", actor.ID)
	var duty struct{ Allowed, Supervisor bool }
	must(t, manager.Do(ctx, "GET", "/v1/admin/support/duty", nil, &duty))
	expect(t, duty.Allowed && duty.Supervisor, "manager unable to receive support")
	f.svc.BootstrapManagerOnly = true
	for range 2 {
		must(t, f.svc.Migrate(ctx))
	}
	noticeCount(t, f, "SELECT count(*) FROM staff WHERE id=$1 AND pending_review", 0, actor.ID)
	noticeCount(t, f, "SELECT count(*) FROM audit_events WHERE action='staff.review.retired' AND target=$1", 1, actor.ID)
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/staff", api.StaffWrite{Name: "old", Email: "old@example.invalid", Password: pass, Role: "finance"}, nil) != nil, "old job provisioned")
	var users api.MemberPage
	must(t, manager.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{Query: mail}, &users))
	u := users.Members[0]
	change := func(c client.Client, rev int64, a, b bool) error {
		return c.Do(ctx, "POST", "/v1/admin/members/"+u.ID+"/rights", map[string]any{"is_admin": a, "is_staff": b, "revision": rev}, nil)
	}
	login := func() (client.Client, error) {
		c := f.device(t)
		pub, e := c.Key.PublicKey()
		must(t, e)
		var auth api.StaffAuth
		e = c.Do(ctx, "POST", "/v1/staff/login", api.Login{Email: mail, Password: pass, Name: "staff", Public: pub}, &auth)
		c.Token = auth.Token
		return c, e
	}
	_, e := login()
	expect(t, e != nil, "ordinary account admitted")
	must(t, change(manager, u.Revision, false, true))
	staff, e := login()
	must(t, e)
	must(t, staff.Do(ctx, "GET", "/v1/admin/support", nil, nil))
	var nav struct {
		Pages      []string
		Supervisor bool
	}
	must(t, staff.Do(ctx, "GET", "/v1/admin/navigation", nil, &nav))
	expect(t, len(nav.Pages) == 2 && nav.Pages[1] == "desk" && !nav.Supervisor, "employee pages %+v", nav)
	for _, path := range []string{"members/search", "members/batch", "content", "announcements"} {
		err := staff.Do(ctx, "POST", "/v1/admin/"+path, map[string]any{}, nil)
		expect(t, err != nil, "employee accessed %s", path)
	}
	expect(t, change(staff, u.Revision+1, true, true) != nil, "staff self promotion")
	expect(t, staff.Do(ctx, "GET", "/v1/admin/network", nil, nil) != nil, "staff topology access")
	must(t, change(manager, u.Revision+1, true, true))
	expect(t, staff.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "old session active")
	both, e := login()
	must(t, e)
	must(t, both.Do(ctx, "GET", "/v1/admin/network", nil, nil))
	expect(t, change(both, u.Revision+2, false, false) != nil, "self removal")
	must(t, change(manager, u.Revision+2, false, false))
	expect(t, both.Do(ctx, "GET", "/v1/admin/me", nil, nil) != nil, "demoted session active")
	_, e = login()
	expect(t, e != nil, "demoted login")
	c := f.device(t)
	_, e = c.Login(ctx, mail, pass, "device")
	must(t, e)
}

func TestMemberNumberPaging(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	_, err := f.db.Exec(ctx, `INSERT INTO accounts(id,email,secret,plan_id,expires) SELECT 'test'||n,'page'||n||'@example.invalid',secret,plan_id,expires FROM (SELECT * FROM accounts LIMIT 1) a CROSS JOIN generate_series(1,32) n`)
	must(t, err)
	var first, second api.MemberPage
	query := api.MemberFilter{Query: "page"}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", query, &first))
	expect(t, len(first.Members) == 30 && first.Next != "", "missing first page")
	var summary struct {
		Total   int
		Members []api.MemberInfo
	}
	filter := map[string]any{"query": "page", "count_only": true}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", filter, &summary))
	expect(t, summary.Total == 32 && summary.Members == nil, "count only must cover all matching pages")
	filter["after"] = first.Next
	expect(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", filter, nil) != nil, "partial page must not be reported as a full count")
	query.After = first.Next
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", query, &second))
	expect(t, len(second.Members) == 2 && second.Next == "", "missing second page")
	var prev int64
	for _, u := range append(first.Members, second.Members...) {
		expect(t, u.Number > 0 && (prev == 0 || u.Number < prev), "incorrect member order")
		prev = u.Number
	}
}

func TestBatchMailProtectedRecipients(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	f.svc.Mailer = &testMailer{}
	manager, _ := f.staffAccount(t, "batchmanager", "manager")
	var users api.MemberPage
	must(t, manager.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{Query: mail}, &users))
	u := users.Members[0]
	// A malformed selection must not enqueue duplicate messages. A later
	// independent batch to the same account is still allowed.
	target := map[string]any{"id": u.ID, "revision": u.Revision}
	err := manager.Do(ctx, "POST", "/v1/admin/members/batch", map[string]any{
		"reason": "selection check", "action": "mail", "subject": "test", "body": "test", "members": []any{target, target},
	}, nil)
	noticeCount(t, f, "SELECT count(*) FROM member_messages", 0)
	expect(t, err != nil, "duplicate account accepted in one batch")
	batch := func(action string) error {
		return manager.Do(ctx, "POST", "/v1/admin/members/batch", map[string]any{"reason": "test", "action": action, "subject": "test", "body": "test", "members": []map[string]any{{"id": u.ID, "revision": u.Revision}}}, nil)
	}
	for range 2 {
		must(t, manager.Do(ctx, "POST", "/v1/admin/members/batch", map[string]any{"reason": "service", "action": "broadcast", "batchKey": "delivery-test-123456", "subject": "service", "body": "hello", "members": []any{target}}, nil))
	}
	noticeDrain(t, f, time.Now().Unix()+3)
	noticeCount(t, f, "SELECT count(*) FROM notification_messages WHERE recipient=$1 AND title='service' AND body='hello'", 1, u.ID)
	for _, admin := range []bool{false, true} {
		must(t, manager.Do(ctx, "POST", "/v1/admin/members/"+u.ID+"/rights", map[string]any{"revision": u.Revision, "is_admin": admin, "is_staff": !admin}, nil))
		u.Revision++
		must(t, batch("mail"))
		for _, action := range []string{"suspend", "group", "signout", "close", "restore"} {
			expect(t, batch(action) != nil, "protected user accepted %s", action)
		}
	}
	var n int
	must(t, f.svc.DB.QueryRow(ctx, "SELECT count(*) FROM member_messages WHERE account_id=$1", u.ID).Scan(&n))
	expect(t, n == 2, "queued %d notifications", n)
}

func TestPendingMemberReview(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mgr, _ := f.staffAccount(t, "reviewer", "manager")
	var page api.MemberPage
	lookup := func() api.MemberInfo {
		must(t, mgr.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{Query: mail}, &page))
		return page.Members[0]
	}
	u := lookup()
	path := "/v1/admin/members/" + u.ID + "/rights"
	grant := func() error {
		return mgr.Do(ctx, "POST", path, map[string]any{"revision": u.Revision, "is_staff": true}, nil)
	}
	must(t, grant())
	noticeExec(t, f, "UPDATE staff SET pending_review=true WHERE account_id=$1", u.ID)
	u = lookup()
	expect(t, u.PendingReview, "review flag absent")
	must(t, grant())
	expect(t, grant() != nil, "accepted stale review")
	u = lookup()
	expect(t, !u.PendingReview && u.Employee && !u.Admin, "review changed rights")
}
