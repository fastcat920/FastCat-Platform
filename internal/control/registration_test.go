package control_test

import (
	"fastcat.local/platform/api"
	"testing"
	"time"
)

func TestSignupEmailPolicy(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	mailer := &testMailer{}
	f.svc.Mailer = mailer
	client := f.device(t)
	const path = "/v1/admin/registration"
	policy := map[string]any{"revision": 0, "enabled": true, "verify": true, "block_aliases": true, "whitelist_enabled": true}
	save := func() error { return f.admin.Do(ctx, "POST", path, policy, nil) }
	for _, bad := range []string{"", "*.example.com", "bad..example.com", "https://mail.example.org"} {
		policy["email_domains"] = bad
		expect(t, save() != nil, "invalid whitelist accepted")
	}
	policy["email_domains"] = "@Example.Org, example.org，test.invalid\nqq.com"
	must(t, save())
	var cfg struct {
		Domains string `json:"email_domains"`
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &cfg))
	expect(t, cfg.Domains == "example.org,test.invalid,qq.com", "normalization %s", cfg.Domains)
	send := func(to string) error {
		return client.Do(ctx, "POST", "/v1/auth/register/code", map[string]string{"email": to}, nil)
	}
	register := func(to string) error {
		return client.Do(ctx, "POST", "/v1/auth/register", api.Signup{Email: to, Password: pass}, nil)
	}
	blocked := []string{"a+b@example.org", "a.b@EXAMPLE.ORG", "n@badexample.org", "n@sub.example.org", "n@example.org.bad"}
	for _, to := range blocked {
		expect(t, send(to) != nil, "code sent to blocked address %s", to)
	}
	noticeCount(t, f, "SELECT count(*) FROM registration_codes", 0)
	must(t, send("alice@Example.Org"))
	expect(t, mailer.message.Recipient == "alice@example.org", "accepted address not mailed")
	policy["revision"] = 1
	policy["verify"] = false
	must(t, save())
	for _, to := range blocked {
		expect(t, register(to) != nil, "blocked signup accepted %s", to)
	}
	must(t, register("bob@TEST.invalid"))
	policy["revision"] = 2
	policy["block_aliases"] = false
	policy["whitelist_enabled"] = false
	must(t, save())
	must(t, register("a.b+1@other.invalid"))
}

func TestRegistrationSettings(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	c := f.device(t)
	const cfg = "/v1/admin/registration"
	const signup = "/v1/auth/register"
	v := api.Signup{Email: "noplan@example.invalid", Password: pass}
	post := func() error { return c.Do(ctx, "POST", signup, v, nil) }
	expect(t, post() != nil, "disabled")
	settings := map[string]any{"enabled": true, "revision": 0}
	save := func() error { return f.admin.Do(ctx, "POST", cfg, settings, nil) }
	must(t, save())
	expect(t, save() != nil, "stale settings")
	must(t, post())
	_, e := c.Login(ctx, v.Email, pass, "new")
	must(t, e)
	var o api.WebOverview
	must(t, c.Do(ctx, "GET", "/v1/client/overview", nil, &o))
	expect(t, o.Account.Expires == 0 && o.Account.Plan == "未开通", "no plan")
	f.backupLine(t, "test")
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/products", api.Product{Plan: "test", Visible: true, Renewable: true, Prices: []api.Price{{Months: 1, Amount: 100}}}, nil))
	var quote api.Quote
	must(t, c.Do(ctx, "POST", "/v1/store/quote", api.Cart{Action: "purchase", Months: 1, Plan: "test"}, &quote))
	expect(t, quote.Payable == 100, "purchase")
	settings["revision"] = 1
	settings["plan"] = "test"
	settings["days"] = 7
	settings["invite"] = true
	settings["verify"] = true
	expect(t, save() != nil, "no mailer")
	m := &testMailer{}
	f.svc.Mailer = m
	must(t, save())
	c = f.device(t)
	v.Email = "gift@example.invalid"
	must(t, c.Do(ctx, "POST", signup+"/code", map[string]string{"email": v.Email}, nil))
	v.Code = m.message.Code
	expect(t, len(v.Code) == 6 && post() != nil, "requires invitation")
	v.Invite = o.Wallet.Code
	v.Code = "wrong"
	expect(t, post() != nil, "invalid code")
	v.Code = m.message.Code
	must(t, post())
	expect(t, post() != nil, "reused code")
	_, e = c.Login(ctx, v.Email, pass, "gift")
	must(t, e)
	must(t, c.Do(ctx, "GET", "/v1/client/overview", nil, &o))
	expect(t, o.Account.Plan == "test" && o.Account.Expires > time.Now().Unix()+6*86400, "gift")
	settings["revision"] = 2
	settings["enabled"] = false
	must(t, save())
}
