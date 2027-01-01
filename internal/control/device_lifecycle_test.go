package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestDeviceForegroundLifecycle(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	f.publish(t, "127.0.0.1:33004")
	c := f.device(t)
	login, err := c.Login(ctx, mail, pass, "Phone")
	must(t, err)
	check := func(state, vpn string) {
		t.Helper()
		var list []api.Device
		must(t, c.Do(ctx, "GET", "/v1/devices", nil, &list))
		expect(t, len(list) == 1 && list[0].Current && list[0].State == state && list[0].VPNState == vpn && list[0].LastOnline > 0, "expected %s/%s, got %+v", state, vpn, list)
	}
	at := time.Now().UnixMilli()
	signal := func(fg bool, seq int64) error {
		return c.Do(ctx, "POST", "/v1/devices/presence", map[string]any{"at_ms": seq, "foreground": fg}, nil)
	}
	check("online", "offline")
	must(t, signal(false, at))
	check("offline", "offline")
	must(t, signal(true, at-1))
	check("offline", "offline")
	must(t, signal(true, at+1))
	check("online", "offline")
	expect(t, signal(false, at+600000) != nil && signal(false, at-600000) != nil, "out-of-range clock accepted")
	expect(t, c.Do(ctx, "POST", "/v1/devices/presence", map[string]int64{"at_ms": at + 2}, nil) != nil, "missing lifecycle accepted")
	noticeExec(t, f, "UPDATE sessions SET presence_at=floor(extract(epoch FROM now()))::bigint-120")
	// Ordinary app requests, a pending grant or a stale Agent never renew the app heartbeat.
	must(t, c.Do(ctx, "GET", "/v1/account", nil, nil))
	check("offline", "offline")
	g, err := c.Grant(ctx, "direct")
	must(t, err)
	check("offline", "unknown")
	noticeExec(t, f, "INSERT INTO agent_status(agent_id,desired) VALUES('exit',1) ON CONFLICT(agent_id) DO UPDATE SET desired=1")
	report := api.AgentReport{Observation: api.Observation{Desired: 1, Applied: 1, Healthy: true, Reason: "ok"}, ActiveGrants: &[]string{g.ID}}
	must(t, f.remote.Do(ctx, "POST", "/v1/agent/status", report, nil))
	must(t, signal(false, at+3))
	check("online", "online")
	noticeExec(t, f, "UPDATE agent_status SET seen=now()-interval '61 seconds'")
	check("offline", "unknown")
	must(t, signal(true, at+4))
	check("online", "unknown")
	must(t, f.remote.Do(ctx, "POST", "/v1/agent/status", report, nil))
	must(t, c.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 0)
	noticeCount(t, f, "SELECT count(*) FROM grants WHERE expires>extract(epoch FROM now())", 0)
	noticeCount(t, f, "SELECT count(*) FROM device_summary WHERE device_state='removed' AND vpn_state='offline' AND id=$1", 1, login.Device)
	expect(t, signal(true, at+5) != nil, "revoked session resurrected presence")
}

func TestDeviceReturningSlot(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	phone, pc, other := f.device(t), f.device(t), f.device(t)
	_, err := phone.Login(ctx, mail, pass, "Phone")
	must(t, err)
	first, err := pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	stale := pc
	must(t, pc.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	var list []api.Device
	must(t, phone.Do(ctx, "GET", "/v1/devices", nil, &list))
	expect(t, len(list) == 1 && list[0].Current, "removed registration counted by legacy API")
	otherLogin, err := other.Login(ctx, mail, pass, "Tablet")
	must(t, err)
	_, err = pc.Login(ctx, mail, pass, "Laptop")
	expect(t, errors.Is(err, api.Error{Code: "device_limit"}), "removed device bypassed limit: %v", err)
	noticeExec(t, f, "UPDATE sessions SET expires=$1 WHERE device_id=$2", time.Now().Unix()-1, otherLogin.Device)
	second, err := pc.Login(ctx, mail, pass, "Returned")
	must(t, err)
	expect(t, second.Device == first.Device && second.Token != first.Token, "return created a duplicate or reused credentials")
	_, err = other.Login(ctx, mail, pass, "Tablet")
	expect(t, errors.Is(err, api.Error{Code: "device_limit"}), "expired device bypassed limit: %v", err)
	expect(t, stale.Do(ctx, "POST", "/v1/auth/logout", nil, nil) != nil, "old token still authorized")
	must(t, pc.Do(ctx, "GET", "/v1/account", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 2)
	must(t, phone.Do(ctx, "DELETE", "/v1/devices/"+second.Device, nil, nil))
	must(t, phone.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 3 && list[0].Current && list[1].State == "removed" && list[2].State == "removed", "history missing: %+v", list)
	noticeExec(t, f, "UPDATE devices SET removed_at=$1 WHERE revoked", time.Now().Unix()-91*86400)
	noticeExec(t, f, "UPDATE sessions SET expires=$1 WHERE device_id=$2", time.Now().Unix()-91*86400, otherLogin.Device)
	must(t, phone.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 1 && list[0].Current, "old history visible: %+v", list)
	noticeCount(t, f, "SELECT count(*) FROM devices", 3)
}

// A signed logout ends only the corresponding live tunnel. The other
// device must continue to pass traffic without obtaining another grant.
func TestDeviceLogoutDisconnect(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	tcp, udp := echo(t)
	roots := f.node(t, tcp, udp)
	phone, pc := f.device(t), f.device(t)
	old, err := phone.Login(ctx, mail, pass, "Phone")
	must(t, err)
	_, err = pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	a, err := phone.Connect(ctx, f.line, roots)
	must(t, err)
	defer a.CloseWithError(0, "done")
	b, err := pc.Connect(ctx, f.line, roots)
	must(t, err)
	defer b.CloseWithError(0, "done")
	roundtrip(t, a, tcp, false)
	roundtrip(t, b, udp, true)
	start := time.Now()
	must(t, phone.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 1)
	select {
	case <-a.Context().Done():
		t.Log("signed logout disconnected one tunnel", time.Since(start))
	case <-time.After(2 * time.Second):
		t.Fatal("logged-out tunnel is still open")
	}
	roundtrip(t, b, tcp, false)
	var view api.WebOverview
	must(t, pc.Do(ctx, "GET", "/v1/client/overview", nil, &view))
	expect(t, len(view.Devices) == 1 && view.Devices[0].Current && len(view.RemovedDevices) == 1 && view.RemovedDevices[0].ID == old.Device && view.RemovedDevices[0].State == "removed", "overview mixed history with occupied slots")
	replacement, err := phone.Login(ctx, mail, pass, "Returned")
	must(t, err)
	expect(t, replacement.Device == old.Device && replacement.Token != old.Token, "registration reuse")
	var list []api.Device
	must(t, pc.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 2 && list[1].ID == old.Device && list[1].State == "online" && list[1].VPNState == "offline" && list[1].RemovedAt == 0, "new login inherited old device state: %+v", list)
	roundtrip(t, b, udp, true)
}

func TestDeviceRemovalHistoryDoesNotRestartOnSignout(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	old, current := f.device(t), f.device(t)
	login, err := old.Login(ctx, mail, pass, "Expired")
	must(t, err)
	_, err = current.Login(ctx, mail, pass, "Current")
	must(t, err)
	past := time.Now().Add(-91 * 24 * time.Hour).Unix()
	noticeExec(t, f, "UPDATE sessions SET expires=$1 WHERE device_id=$2", past, login.Device)
	var uid string
	var rev int64
	must(t, f.db.QueryRow(ctx, "SELECT id,management_revision FROM accounts WHERE email=$1", mail).Scan(&uid, &rev))
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/members/"+uid+"/manage", api.MemberAction{Action: "signout", Reason: "test", Revision: rev}, nil))
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 0)
	noticeCount(t, f, "SELECT count(*) FROM device_summary WHERE device_state='removed' AND removed_at=$1 AND id=$2", 1, past, login.Device)
	var stat api.DeviceStats
	must(t, f.admin.Do(ctx, "POST", deviceStatsPath, api.DeviceStatsFilter{Page: 1, Group: "devices", State: "removed"}, &stat))
	expect(t, len(stat.Rows) == 1 && stat.Rows[0].Name == "Current", "signout revived expired history: %+v", stat.Rows)
}

func TestOfflineDeviceExpiryAndSelfRemoval(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	idle, recent := f.device(t), f.device(t)
	one, err := idle.Login(ctx, mail, pass, "Old")
	must(t, err)
	two, err := recent.Login(ctx, mail, pass, "Active VPN")
	must(t, err)
	now := time.Now().Unix()
	noticeExec(t, f, "UPDATE sessions SET presence_at=$1,foreground=false", now-31*86400)
	noticeExec(t, f, "UPDATE sessions SET vpn_seen=$1 WHERE device_id=$2", now-60, two.Device)
	// An ordinary authenticated poll does not mean the app was brought to the foreground.
	must(t, idle.Do(ctx, "GET", "/v1/account", nil, nil))
	must(t, f.svc.SampleDeviceStats(ctx))
	expect(t, idle.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "inactive session still authorized")
	var list []api.Device
	must(t, recent.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 2 && list[0].Current && list[1].ID == one.Device && list[1].RemovedBy == "idle" && list[1].RemovedAt == now-86400, "inactive roster %+v", list)
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 1)
	noticeExec(t, f, "UPDATE devices SET removed_at=$1 WHERE id=$2", now-89*86400, one.Device)
	must(t, recent.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 2, "lost history before 90 days")
	noticeExec(t, f, "UPDATE devices SET removed_at=$1 WHERE id=$2", now-91*86400, one.Device)
	must(t, recent.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 1 && list[0].Current, "history still visible after 90 days")
	_, err = idle.Login(ctx, mail, pass, "Returned")
	must(t, err)
	must(t, recent.Do(ctx, "DELETE", "/v1/devices/"+two.Device, nil, nil))
	expect(t, recent.Do(ctx, "GET", "/v1/account", nil, nil) != nil, "self-removal kept the session")
	list = nil
	must(t, idle.Do(ctx, "GET", "/v1/devices/roster", nil, &list))
	expect(t, len(list) == 2 && list[0].Current && list[0].RemovedBy == "" && list[1].RemovedBy == "member", "wrong removal source %+v", list)
}

// Check the production 30-day login interval as well as older sessions whose
// expiry precedes the inactivity cutoff. A sweep must not extend their history.
func TestOfflineDeviceExpiryBoundaries(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	recent, expired := f.device(t), f.device(t)
	one, err := recent.Login(ctx, mail, pass, "Recent")
	must(t, err)
	two, err := expired.Login(ctx, mail, pass, "Expired")
	must(t, err)
	var now int64
	must(t, f.db.QueryRow(ctx, "SELECT floor(extract(epoch FROM now()))::bigint").Scan(&now))
	const month = 30 * 86400
	// One registration is still five minutes short, the other timed out
	// before it could have been offline for a full month.
	noticeExec(t, f, "UPDATE sessions SET presence_at=$1,foreground=false,expires=$2 WHERE device_id=$3", now-month+300, now+300, one.Device)
	noticeExec(t, f, "UPDATE sessions SET presence_at=$1,foreground=false,expires=$2 WHERE device_id=$3", now-month-300, now-600, two.Device)
	must(t, f.svc.SampleDeviceStats(ctx))
	noticeCount(t, f, "SELECT count(*) FROM device_summary WHERE device_state='offline' AND id=$1", 1, one.Device)
	noticeCount(t, f, "SELECT count(*) FROM device_roster WHERE removed_by='expired' AND removed_at=$1 AND id=$2", 1, now-600, two.Device)
	must(t, recent.Do(ctx, "GET", "/v1/account", nil, nil))

	// Model the next sampling cycle and a login whose expiry and idle
	// boundary coincide, even though the task only ran after that instant.
	noticeExec(t, f, "UPDATE sessions SET presence_at=$1,expires=$2 WHERE device_id=$3", now-month-10, now-10, one.Device)
	noticeExec(t, f, "UPDATE device_vpn_hours SET last_minute=last_minute-1")
	must(t, f.svc.SampleDeviceStats(ctx))
	noticeCount(t, f, "SELECT count(*) FROM device_roster WHERE removed_by='idle' AND removed_at=$1 AND id=$2", 1, now-10, one.Device)
	noticeCount(t, f, "SELECT count(*) FROM device_roster WHERE removed_by='expired' AND removed_at=$1 AND id=$2", 1, now-600, two.Device)
	noticeCount(t, f, "SELECT count(*) FROM active_devices", 0)
}
