package control_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

type testMailer struct {
	key     string
	message control.VerificationMessage
	fail    bool
}

func (m *testMailer) Send(_ context.Context, key string, v any) error {
	m.key = key
	m.message = v.(control.VerificationMessage)
	if m.fail {
		return errors.New("simulated mail outage")
	}
	return nil
}
func TestRecoverAndChange(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "device")
	must(t, e)
	web := f.device(t)
	pub, e := web.Key.PublicKey()
	must(t, e)
	var ws api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Name: "web", Email: mail, Password: pass, Public: pub}, &ws))
	web.Token = ws.Token
	anonymous := f.device(t)
	m := &testMailer{fail: true}
	request := func(email string) error {
		return anonymous.Do(ctx, "POST", "/v1/auth/recover/code", api.IdentityRequest{Email: email}, nil)
	}
	dispatch := func() bool { more, e := f.svc.DispatchVerification(ctx); must(t, e); return more }
	expect(t, errors.Is(request(mail), api.Error{Code: "mail_disabled"}), "unconfigured")
	f.svc.Mailer = m
	must(t, request("nobody@example.invalid"))
	expect(t, !dispatch(), "leaked missing account")
	must(t, request(mail))
	must(t, request(mail))
	_, e = f.svc.DispatchVerification(ctx)
	expect(t, e != nil && !dispatch(), "lease")
	first := m.message
	key := m.key
	expect(t, len(first.Code) == 6 && first.Recipient == mail && len(key) == 64 && first.Purpose == "reset", "mail")
	m.fail = false
	_, e = f.db.Exec(ctx, "UPDATE identity_challenges SET due=1")
	must(t, e)
	expect(t, dispatch() && !dispatch() && m.message == first && m.key == key, "delivery idempotency")
	const next = "Changed-test-password"
	complete := func(code string) error {
		return anonymous.Do(ctx, "POST", "/v1/auth/recover", api.IdentityProof{Email: mail, Password: next, Code: code}, nil)
	}
	for range 5 {
		expect(t, errors.Is(complete("------"), api.Error{Code: "invalid_code"}), "accepted bad code")
	}
	expect(t, errors.Is(complete(first.Code), api.Error{Code: "invalid_code"}), "attempt limit")
	_, e = f.db.Exec(ctx, "UPDATE verification_limits SET last_sent=1")
	must(t, e)
	must(t, request(mail))
	expect(t, dispatch(), "reissue")
	_, e = f.db.Exec(ctx, "UPDATE identity_challenges SET expires=1")
	must(t, e)
	expect(t, errors.Is(complete(m.message.Code), api.Error{Code: "invalid_code"}), "expired code")
	_, e = f.db.Exec(ctx, "UPDATE verification_limits SET last_sent=1")
	must(t, e)
	must(t, request(mail))
	expect(t, dispatch(), "reissue")
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- complete(m.message.Code) }()
	}
	a, b := <-results, <-results
	expect(t, (a == nil) != (b == nil), "one-use %v %v", a, b)
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil && web.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "old session")
	_, e = c.Login(ctx, mail, pass, "device")
	expect(t, e != nil, "old password")
	_, e = c.Login(ctx, mail, next, "device")
	must(t, e)
	const to = "moved@example.invalid"
	emailCode := func(pw string) error {
		return c.Do(ctx, "POST", "/v1/account/email/code", api.IdentityRequest{Email: to, Password: pw}, nil)
	}
	expect(t, errors.Is(emailCode(pass), api.Error{Code: "wrong_password"}), "wrong password")
	must(t, emailCode(next))
	expect(t, errors.Is(emailCode(next), api.Error{Code: "retry_later"}) && dispatch() && m.message.Recipient == to && m.message.Purpose == "email", "resend cooldown")
	proof := api.IdentityProof{Email: to, Password: next, Code: m.message.Code}
	must(t, c.Do(ctx, "POST", "/v1/account/email", proof, nil))
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "stale email session")
	_, e = c.Login(ctx, mail, next, "device")
	expect(t, e != nil, "old email")
	_, e = c.Login(ctx, to, next, "device")
	must(t, e)
}
func TestMemberStateFilters(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	const path = "/v1/admin/members/search"
	check := func(want string) {
		t.Helper()
		for _, state := range []string{"active", "no_plan", "expired", "quota_exhausted", "suspended", "closed"} {
			for _, query := range []any{api.MemberFilter{State: state}, map[string]any{"conditions": []map[string]string{{"field": "state", "op": "=", "value": state}}}} {
				var page api.MemberPage
				must(t, f.admin.Do(ctx, "POST", path, query, &page))
				expect(t, (len(page.Members) == 1) == (state == want), "want %s, queried %s got %d", want, state, len(page.Members))
			}
		}
	}
	check("active")
	noticeExec(t, f, "UPDATE accounts a SET used=p.quota FROM plans p WHERE p.id=a.plan_id")
	check("quota_exhausted")
	noticeExec(t, f, "UPDATE accounts SET bonus_bytes=1")
	check("active")
	noticeExec(t, f, "UPDATE accounts SET used=used+2")
	check("quota_exhausted")
	noticeExec(t, f, "UPDATE accounts SET expires=1")
	check("expired")
	noticeExec(t, f, "INSERT INTO plans(id,name,device_limit,quota) VALUES('未开通','未开通',3,1) ON CONFLICT DO NOTHING")
	noticeExec(t, f, "UPDATE accounts SET plan_id='未开通',expires=0,used=0,bonus_bytes=0")
	check("no_plan")
	noticeExec(t, f, "UPDATE accounts SET suspended=true")
	check("suspended")
	noticeExec(t, f, "UPDATE accounts SET closed_at=1")
	check("closed")
}

func TestMemberLifecycle(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "device")
	must(t, e)
	search := func(state string) api.MemberInfo {
		var page api.MemberPage
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/search", api.MemberFilter{State: state}, &page))
		expect(t, len(page.Members) == 1 && page.Next == "", "member list %+v", page)
		return page.Members[0]
	}
	v := search("active")
	expect(t, v.Devices == 1 && v.Email == mail && v.Revision == 1, "list %+v", v)
	action := func(op string, rev int64, reason string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/members/"+v.ID+"/manage", api.MemberAction{Revision: rev, Action: op, Reason: reason}, nil)
	}
	expect(t, action("suspend", 1, "") != nil, "missing reason")
	must(t, action("suspend", 1, "support review"))
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil && search("suspended").Devices == 0, "disabled session")
	expect(t, action("restore", 1, "stale") != nil, "stale write")
	must(t, action("restore", 2, "reviewed"))
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "restored session")
	_, e = c.Login(ctx, mail, pass, "device")
	must(t, e)
	var logs []api.Audit
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/audit", nil, &logs))
	found := false
	for _, a := range logs {
		if a.Target == v.ID && a.Outcome == "ok" && a.Reason == "suspend · support review" {
			found = true
		}
	}
	expect(t, found, "missing audit reason")
	var buf bytes.Buffer
	must(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 300, 220))))
	upload := func(photo []byte) error {
		return c.Do(ctx, "POST", "/v1/account/avatar", api.Avatar{Image: photo}, nil)
	}
	expect(t, upload([]byte("invalid")) != nil, "accepted invalid image")
	must(t, upload(buf.Bytes()))
	var view api.Account
	must(t, c.Do(ctx, "GET", "/v1/account", nil, &view))
	cfg, e := jpeg.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(view.Avatar)))
	must(t, e)
	expect(t, cfg.Width == 160 && cfg.Height == 160, "avatar size")
	must(t, upload([]byte{}))
	view = api.Account{}
	must(t, c.Do(ctx, "GET", "/v1/account", nil, &view))
	expect(t, view.Avatar == "", "reset avatar")
	closeAccount := func(confirm bool) error {
		return c.Do(ctx, "POST", "/v1/account/close", api.CloseAccount{Password: pass, Confirm: confirm}, nil)
	}
	expect(t, closeAccount(false) != nil, "confirmation")
	_, e = f.db.Exec(ctx, "UPDATE accounts SET balance=100")
	must(t, e)
	expect(t, errors.Is(closeAccount(true), api.Error{Code: "unsettled"}), "money")
	_, e = f.db.Exec(ctx, "UPDATE accounts SET balance=0")
	must(t, e)
	must(t, closeAccount(true))
	closed := search("closed")
	expect(t, closed.Email != mail && closed.Closed && closed.Suspended && action("restore", closed.Revision, "no") != nil, "closure")
	expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "closure session")
}
