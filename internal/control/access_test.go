package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"testing"
	"time"
)

func TestDeviceSummary(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	phone, pc := f.device(t), f.device(t)
	phone.Platform = "ios"
	pc.Platform, pc.Version, pc.Build = "windows", "0.2.0", 13
	_, err := phone.Login(ctx, mail, pass, "Phone")
	must(t, err)
	session, err := pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	must(t, pc.Do(ctx, "POST", "/v1/account/notifications/sync", map[string]string{"platform": "windows"}, nil))
	var devices []api.Device
	load := func() {
		t.Helper()
		devices = nil // Decode each response into fresh records, including omitted optional fields.
		must(t, phone.Do(ctx, "GET", "/v1/devices", nil, &devices))
		expect(t, len(devices) == 2 && devices[0].Current && devices[0].Platform == "ios" && !devices[1].Current && devices[1].ID == session.Device, "wrong device order or count")
	}
	load()
	d := devices[1]
	expect(t, d.SessionState == "active" && d.Platform == "windows" && d.Version == "0.2.0" && d.Build == 13 && d.LastSeen > 0, "missing device metadata")
	must(t, pc.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	load()
	expect(t, devices[1].SessionState == "signed_out", "sign-out did not preserve registration")
	_, err = pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	load()
	expect(t, devices[1].Version == "" && devices[1].Build == 0 && devices[1].SessionState == "active", "stale version after re-login")
	_, err = f.db.Exec(ctx, "UPDATE sessions SET expires=0 WHERE device_id=$1 AND NOT revoked", session.Device)
	must(t, err)
	load()
	expect(t, devices[1].SessionState == "expired", "missing expired session")
	must(t, phone.Do(ctx, "DELETE", "/v1/devices/"+session.Device, nil, nil))
	must(t, phone.Do(ctx, "GET", "/v1/devices", nil, &devices))
	expect(t, len(devices) == 1 && devices[0].Current, "revoked device still counted")
}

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
