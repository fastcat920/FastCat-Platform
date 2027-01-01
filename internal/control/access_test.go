package control_test

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/devicegeo"
	"fastcat.local/platform/sdk/client"
	"net/http"
	"net/netip"
	"strings"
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
		must(t, phone.Do(ctx, "GET", "/v1/devices/roster", nil, &devices))
		expect(t, len(devices) == 2 && devices[0].Current && devices[0].Platform == "ios" && !devices[1].Current && devices[1].ID == session.Device, "wrong device order or count")
	}
	load()
	d := devices[1]
	expect(t, d.SessionState == "active" && d.Platform == "windows" && d.Version == "0.2.0" && d.Build == 13 && d.LastSeen > 0, "missing device metadata")
	must(t, pc.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	load()
	expect(t, devices[1].State == "removed" && devices[1].RemovedAt > 0 && devices[1].SessionState == "signed_out", "signed out device not in history")
	_, err = pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	load()
	expect(t, devices[1].Version == "" && devices[1].Build == 0 && devices[1].SessionState == "active", "stale version after re-login")
	_, err = f.db.Exec(ctx, "UPDATE sessions SET expires=0 WHERE device_id=$1 AND NOT revoked", session.Device)
	must(t, err)
	load()
	expect(t, devices[1].State == "removed" && devices[1].SessionState == "expired", "missing expired session")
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
	expect(t, web.Do(ctx, "POST", "/v1/devices/presence", map[string]any{"at_ms": time.Now().UnixMilli(), "foreground": true}, nil) != nil, "website forged device presence")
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
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 0)
	_, e = desktop.Login(ctx, mail, "fixture-changed-pass", "Mac")
	must(t, e)
}

func TestDeviceProfile(t *testing.T) {
	f := newFixture(t, time.Minute)
	c := f.device(t)
	c.Platform, c.Version, c.Build, c.OSVersion = "android", "4.5.6", 18, "16.0"
	ctx := t.Context()
	_, e := c.Login(ctx, mail, pass, "Android")
	must(t, e)
	read := func() api.Device {
		t.Helper()
		var list []api.Device
		must(t, c.Do(ctx, "GET", "/v1/devices", nil, &list))
		expect(t, len(list) == 1, "profile size")
		return list[0]
	}
	d := read()
	expect(t, d.Recent && d.OSVersion == "16.0" && d.Version == "4.5.6" && d.Build == 18, "profile incomplete %+v", d)
	c.OSVersion = "malformed device"
	c.Version = "4.5.7"
	c.Build = 19
	d = read()
	expect(t, d.OSVersion == "16.0" && d.Build == 19 && d.Version == "4.5.7", "upgrade or invalid os %+v", d)
	c.OSVersion = ""
	c.Version = ""
	c.Build = 0
	_, e = c.Login(ctx, mail, pass, "Android")
	must(t, e)
	d = read()
	expect(t, d.OSVersion == "" && d.Version == "" && d.Build == 0, "stale metadata %+v", d)
}

type deviceGeoStub struct{}

func (deviceGeoStub) Revision() string { return "local" }
func (deviceGeoStub) Lookup(ip netip.Addr) (devicegeo.Place, bool) {
	if ip.String() == "8.8.8.8" {
		return devicegeo.Place{Country: "CN", Region: "广东", City: "深圳", RegionEN: "Guangdong", CityEN: "Shenzhen", ISP: "中国移动", ISPEN: "China Mobile"}, true
	}
	return devicegeo.Place{Country: "JP", ISP: "Example"}, true
}

type peerTransport struct {
	http.RoundTripper
	peer string
}

func (p peerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Header.Set("X-Forwarded-For", p.peer)
	return p.RoundTripper.RoundTrip(c)
}
func TestDeviceNetworkSource(t *testing.T) {
	f := newFixture(t, time.Minute)
	f.publish(t, "127.0.0.1:8801")
	ctx := t.Context()
	f.svc.DeviceGeo = deviceGeoStub{}
	proxies, e := devicegeo.Trusted("127.0.0.1/32")
	must(t, e)
	f.svc.DeviceProxies = proxies
	c := f.device(t)
	c.Platform = "ios"
	c.Version = "1.0.0"
	c.Build = 1
	session, e := c.Login(ctx, mail, pass, "Phone")
	must(t, e)
	orig := c.HTTP.Transport
	read := func(peer string) api.Device {
		t.Helper()
		c.Build++
		c.HTTP = &http.Client{Transport: peerTransport{orig, peer}}
		var list []api.Device
		must(t, c.Do(ctx, "GET", "/v1/devices", nil, &list))
		return list[0]
	}
	expect(t, read("192.168.0.1").LocatedAt == 0, "private source")
	first := read("1.1.1.1, 8.8.8.8")
	expect(t, first.Location == "中国 · 广东 · 深圳" && first.ISPEN == "China Mobile" && first.LocatedAt != 0, "wrong location %+v", first)
	_, e = c.Grant(ctx, "direct")
	must(t, e)
	next := read("1.1.1.1")
	expect(t, next.Location == first.Location && next.LocatedAt == first.LocatedAt, "tunnel overwrote network")
	var raw string
	must(t, f.db.QueryRow(ctx, "SELECT network::text FROM device_profiles WHERE device_id=$1", session.Device).Scan(&raw))
	expect(t, !strings.Contains(raw, "8.8.8.8"), "raw IP retained")
	_, e = f.db.Exec(ctx, "UPDATE grants SET expires=0")
	must(t, e)
	expect(t, read("1.1.1.1").ISP == "Example", "new network not applied")
	_, e = f.db.Exec(ctx, "UPDATE devices SET revoked=true WHERE id=$1", session.Device)
	must(t, e)
	var count int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM device_profiles").Scan(&count))
	expect(t, count == 0, "revoked device retained")
}

func TestDevicePresence(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:33004")
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "Phone")
	must(t, e)
	state := func(want string) {
		t.Helper()
		var d []api.Device
		must(t, c.Do(ctx, "GET", "/v1/devices", nil, &d))
		expect(t, len(d) == 1 && d[0].VPNState == want, "want %s, got %+v", want, d)
	}
	state("offline")
	g, e := c.Grant(ctx, "direct")
	must(t, e)
	state("unknown")
	_, e = f.db.Exec(ctx, "INSERT INTO agent_status(agent_id,desired) VALUES('exit',1) ON CONFLICT(agent_id) DO UPDATE SET desired=1")
	must(t, e)
	report := func(ids ...string) error {
		t.Helper()
		o := api.AgentReport{Observation: api.Observation{Desired: 1, Applied: 1, Healthy: true, Reason: "ok"}}
		if ids != nil {
			o.ActiveGrants = &ids
		}
		return f.remote.Do(ctx, "POST", "/v1/agent/status", o, nil)
	}
	must(t, report(g.ID, g.ID, strings.Repeat("a", 48)))
	state("online")
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT cardinality(active_grants) FROM agent_status WHERE agent_id='exit'").Scan(&n))
	expect(t, n == 1, "accepted foreign grants or duplicates")
	_, e = f.db.Exec(ctx, "UPDATE agent_status SET seen=now()-interval '61 seconds'")
	must(t, e)
	state("unknown")
	must(t, report([]string{}...))
	state("offline")
	must(t, report(g.ID))
	state("online")
	must(t, report())
	state("unknown")
	expect(t, report("invalid") != nil, "accepted malformed ID")
	must(t, report(g.ID))
	_, e = f.db.Exec(ctx, "UPDATE grants SET expires=0")
	must(t, e)
	state("offline")
}

func TestDeviceAcrossLandings(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	f.publish(t, "127.0.0.1:33004")
	var other api.Agent
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/agents", api.Agent{ID: "other"}, &other))
	remote := f.remote
	remote.Agent = other.ID
	remote.Token = other.Secret
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/lines", api.Provision{Line: api.Line{ID: "alternate", Address: "127.0.0.1:33006", Name: "备用", ServerName: "example.com"}, Agent: "other", Plan: "test"}, nil))
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "One phone")
	must(t, e)
	a, e := c.Grant(ctx, "direct")
	must(t, e)
	b, e := c.Grant(ctx, "alternate")
	must(t, e)
	_, e = f.db.Exec(ctx, "INSERT INTO agent_status(agent_id,desired) VALUES('exit',1),('other',1) ON CONFLICT(agent_id) DO UPDATE SET desired=1")
	must(t, e)
	report := func(agent client.Client, ids []string) {
		o := api.AgentReport{Observation: api.Observation{Desired: 1, Applied: 1, Healthy: true, Reason: "ok"}, ActiveGrants: &ids}
		must(t, agent.Do(ctx, "POST", "/v1/agent/status", o, nil))
	}
	count := func(want int) {
		t.Helper()
		var got int
		must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM device_summary WHERE vpn_state='online'").Scan(&got))
		expect(t, got == want, "expected %d active devices, got %d", want, got)
	}
	report(remote, []string{a.ID})
	count(0)
	report(remote, []string{b.ID})
	report(f.remote, []string{a.ID})
	count(1)
	report(remote, []string{})
	count(1)
	report(f.remote, []string{})
	count(0)
}

// A registration can be revoked on the other device just after proof
// verification. Sampling has its own short deadline in that case. The
// signed request must still succeed and no late profile may survive.
func TestDeviceProfileDuringRemoval(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	c := f.device(t)
	c.Platform = "ios"
	session, e := c.Login(ctx, mail, pass, "Phone")
	must(t, e)
	tx, e := f.db.Begin(ctx)
	must(t, e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "UPDATE devices SET revoked=true WHERE id=$1", session.Device)
	must(t, e)
	var rows []api.Device
	must(t, c.Do(ctx, "GET", "/v1/devices", nil, &rows))
	must(t, tx.Commit(ctx))
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM device_profiles WHERE device_id=$1", session.Device).Scan(&n))
	expect(t, n == 0, "blocked activity restored revoked device")
	expect(t, c.Do(ctx, "GET", "/v1/devices", nil, &rows) != nil, "revoked session still active")
}
