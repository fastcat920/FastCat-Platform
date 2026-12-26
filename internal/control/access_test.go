package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestWebAndQR(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:4567")
	web, mobile, desktop, copy := f.device(t), f.device(t), f.device(t), f.device(t)
	pub, e := web.Key.PublicKey()
	must(t, e)
	var session api.Session
	must(t, web.Do(ctx, "POST", "/v1/auth/web", api.Login{Email: mail, Password: pass, Name: "web", Public: pub}, &session))
	web.Token = session.Token
	must(t, web.Do(ctx, "GET", "/v1/account", nil, nil))
	expect(t, web.Do(ctx, "GET", "/v1/client/network", nil, nil) != nil, "website disclosed network")
	_, e = web.Grant(ctx, "direct")
	expect(t, e != nil, "website granted VPN")
	_, e = mobile.Login(ctx, mail, pass, "phone")
	must(t, e)
	var list []api.Device
	must(t, web.Do(ctx, "GET", "/v1/devices", nil, &list))
	expect(t, len(list) == 1, "web consumed slot")
	begin := func(c client.Client) api.QR {
		var r api.QR
		pub, e := c.Key.PublicKey()
		must(t, e)
		must(t, c.Do(ctx, "POST", "/v1/auth/qr/start", api.QRStart{Name: "Mac", Public: pub}, &r))
		return r
	}
	approve := func(c client.Client, r api.QR) error {
		return c.Do(ctx, "POST", "/v1/auth/qr/approve", api.QRApproval{ID: r.ID, Check: r.Check}, nil)
	}
	claim := func(c client.Client, r api.QR) error {
		return c.Do(ctx, "POST", "/v1/auth/qr/claim", api.Code{Code: r.ID}, &session)
	}
	r := begin(desktop)
	expect(t, errors.Is(claim(desktop, r), api.Error{Code: "pending"}), "unapproved")
	expect(t, approve(web, r) != nil, "web approved device")
	var shown api.QR
	must(t, mobile.Do(ctx, "GET", "/v1/auth/qr/"+r.ID, nil, &shown))
	expect(t, shown == r, "mismatched challenge")
	wrong := r
	wrong.Check = "xxxxxx"
	expect(t, approve(mobile, wrong) != nil, "accepted wrong confirmation")
	must(t, approve(mobile, r))
	expect(t, approve(mobile, r) != nil, "second confirmation allowed")
	expect(t, claim(copy, r) != nil, "copied QR yielded session")
	must(t, claim(desktop, r))
	desktop.Token = session.Token
	expect(t, claim(copy, r) != nil, "used twice")
	_, e = desktop.Grant(ctx, "direct")
	must(t, e)
	r = begin(copy)
	must(t, approve(mobile, r))
	expect(t, errors.Is(claim(copy, r), api.Error{Code: "device_limit"}), "QR bypassed quota")
	_, e = f.db.Exec(ctx, "UPDATE qr_sessions SET expires=0")
	must(t, e)
	expect(t, claim(copy, r) != nil, "expired code")
	expect(t, errors.Is(mobile.Do(ctx, "GET", "/v1/auth/qr/"+r.ID, nil, &shown), api.Error{Code: "qr_expired"}), "stale QR must not expire phone session")
	must(t, mobile.Do(ctx, "GET", "/v1/account", nil, nil))
	must(t, mobile.Do(ctx, "POST", "/v1/auth/password", api.PasswordChange{Old: pass, New: "fixture-changed-pass"}, nil))
	for _, c := range []client.Client{mobile, web, desktop} {
		expect(t, c.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "old session retained")
	}
	_, e = desktop.Login(ctx, mail, "fixture-changed-pass", "Mac")
	must(t, e)
}
