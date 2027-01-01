package control_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

const deviceStatsPath = "/v1/admin/device-stats"

func TestDeviceStats(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	read := func(in api.DeviceStatsFilter) api.DeviceStats {
		t.Helper()
		var out api.DeviceStats
		if in.Page == 0 {
			in.Page = 1
		}
		must(t, f.admin.Do(ctx, "POST", deviceStatsPath, in, &out))
		return out
	}
	empty := read(api.DeviceStatsFilter{Group: "platform"})
	expect(t, empty.Users == 0 && empty.Groups != nil && empty.Rows != nil, "invalid empty report")
	var trend api.DeviceTrends
	must(t, f.admin.Do(ctx, "POST", deviceTrendPath, api.DeviceTrendQuery{Period: "today"}, &trend))
	auditCount := func(want int) {
		t.Helper()
		var n int
		must(t, f.db.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('POST /v1/admin/device-stats','POST /v1/admin/device-trends')`).Scan(&n))
		expect(t, n == want, "unexpected device audits %d, want %d", n, want)
	}
	auditCount(0)
	read(api.DeviceStatsFilter{Group: "devices"})
	read(api.DeviceStatsFilter{Group: "version", Query: "test"})
	read(api.DeviceStatsFilter{Group: "region", Value: "test"})
	auditCount(3)
	f.publish(t, "127.0.0.1:33014")
	phone, pc := f.device(t), f.device(t)
	phone.Platform = "ios"
	phone.OSVersion = "18.0"
	phone.Version = "2.1.0"
	phone.Build = 17
	pc.Platform = "windows"
	pc.Version = "1.2.0"
	pc.Build = 25
	a, e := phone.Login(ctx, mail, pass, "Phone")
	must(t, e)
	b, e := pc.Login(ctx, mail, pass, "PC")
	must(t, e)
	ga, e := phone.Grant(ctx, "direct")
	must(t, e)
	gb, e := pc.Grant(ctx, "direct")
	must(t, e)
	_, e = f.db.Exec(ctx, `INSERT INTO agent_status(agent_id,desired,applied,healthy,seen,active_grants)
 VALUES('exit',1,1,true,now(),$1) ON CONFLICT(agent_id) DO UPDATE SET desired=1,applied=1,healthy=true,seen=now(),active_grants=$1`, []string{ga.ID, gb.ID})
	must(t, e)
	_, e = f.db.Exec(ctx, `UPDATE device_profiles SET network='{"label":"中国 · 广东 · 深圳","country":"CN","region":"广东","isp":"中国移动"}',located_at=seen,seen=seen+5 WHERE device_id=$1`, a.Device)
	must(t, e)
	_, e = f.db.Exec(ctx, `UPDATE device_profiles SET network='{"label":"日本 · 东京","country":"JP","region":"东京","isp":"Example"}',located_at=seen WHERE device_id=$1`, b.Device)
	must(t, e)
	snap := read(api.DeviceStatsFilter{Group: "platform"})
	expect(t, snap.Users == 1 && snap.OnlineUsers == 1 && snap.Devices == 2 && snap.ActiveUsers == 1 && snap.SignedIn == 2 && snap.OnlineDevices == 2 && snap.VPNUsers == 1 && snap.VPNDevices == 2 && len(snap.Groups) == 2, "invalid snapshot %+v", snap)
	vs := read(api.DeviceStatsFilter{Group: "version"})
	expect(t, len(vs.Groups) == 2 && vs.Groups[0].OnlineUsers == 1 && vs.Groups[1].OnlineUsers == 1, "version users %+v", vs)
	for group, key := range map[string]string{"country": "中国", "region": "中国 · 广东", "isp": "中国移动"} {
		data := read(api.DeviceStatsFilter{Group: group})
		expect(t, len(data.Groups) == 1 && data.Groups[0].Key == key && data.Groups[0].Users == 1, "region duplicated %+v", data)
		list := read(api.DeviceStatsFilter{Group: group, Value: key})
		expect(t, list.Total == 1 && len(list.Rows) == 1 && list.Rows[0].Name == "Phone", "drill-down %+v", list)
	}
	d := read(api.DeviceStatsFilter{Group: "version", Value: "ios/2.1.0/17", State: "online"})
	expect(t, len(d.Rows) == 1 && d.Rows[0].OS == "18.0" && d.Rows[0].Email == mail, "version filter %+v", d)
	expect(t, read(api.DeviceStatsFilter{Group: "devices", Query: "%"}).Total == 0, "wildcard")
	expect(t, read(api.DeviceStatsFilter{Group: "devices", Page: 2}).Total == 2, "wrong page count")
	expect(t, read(api.DeviceStatsFilter{Group: "devices", Query: "phone"}).Total == 1, "case insensitive search")
	expect(t, read(api.DeviceStatsFilter{Group: "devices", Platform: "ios"}).Total == 1, "platform filter")
	expect(t, read(api.DeviceStatsFilter{Group: "devices", State: "offline"}).Total == 0, "wrong state")
	_, e = f.db.Exec(ctx, "UPDATE device_profiles SET platform='ios',version='2.1.0',build=17 WHERE device_id=$1", b.Device)
	must(t, e)
	vs = read(api.DeviceStatsFilter{Group: "version"})
	expect(t, len(vs.Groups) == 1 && vs.Groups[0].Users == 1 && vs.Groups[0].Devices == 2 && vs.Groups[0].OnlineUsers == 1, "same version double counted")
	for _, bad := range []api.DeviceStatsFilter{{Group: "devices", Page: -1}, {Group: "sql", Page: 1}, {Group: "devices", Platform: "n/a", Page: 1}} {
		expect(t, f.admin.Do(ctx, "POST", deviceStatsPath, bad, nil) != nil, "invalid report filter")
	}
	support, _ := f.staffAccount(t, "devicehelp", "support")
	err := support.Do(ctx, "POST", deviceStatsPath, api.DeviceStatsFilter{Group: "devices", Page: 1}, nil)
	expect(t, errors.Is(err, api.Error{Code: "forbidden"}), "support gained access %v", err)
}

// Opt-in capacity gate on the disposable PostgreSQL database. Does not rely
// on browsing any real user profiles and never prints records or identifiers.
func TestDeviceStatsScale(t *testing.T) {
	if os.Getenv("FCP_TEST_DEVICE_SCALE") != "1" {
		t.Skip("set FCP_TEST_DEVICE_SCALE=1")
	}
	f := newFixture(t, time.Hour)
	f.publish(t, "127.0.0.1:33211")
	ctx := t.Context()
	_, err := f.db.Exec(ctx, `
 INSERT INTO accounts(id,email,secret,plan_id,expires)
 SELECT 'user-'||i,'load-'||i||'@example.invalid','\x01','test',extract(epoch from now())::bigint+3600
 FROM generate_series(1,5000)i;
 INSERT INTO devices(id,name,public_key,account_id,last_seen,platform)
 SELECT 'device-'||lpad(i::text,8,'0'),'Tablet '||i,decode(lpad(to_hex(i),8,'0'),'hex'),'user-'||((i+1)/2),
 extract(epoch FROM now())::bigint,CASE WHEN i%2=1 THEN 'android' ELSE 'ios' END
 FROM generate_series(1,10000)i;
 INSERT INTO sessions(digest,device_id,expires) SELECT 'session-'||id,id,extract(epoch FROM now())::bigint+3600 FROM devices;
 INSERT INTO device_profiles(device_id,session_digest,platform,version,build,seen)
 SELECT id,'session-'||id,platform,'1.0.0',1,last_seen FROM devices;
 INSERT INTO grants(id,session_digest,agent_id,line_id,expires,period)
 SELECT lpad(row_number()OVER(ORDER BY device_id)::text,48,'0'),digest,'exit','direct',expires,1
 FROM sessions ORDER BY device_id LIMIT 512;
 INSERT INTO agent_status(agent_id,desired,applied,healthy,seen,active_grants)
 VALUES('exit',1,1,true,now(),ARRAY(SELECT id FROM grants))
 ON CONFLICT(agent_id) DO UPDATE SET desired=1,applied=1,healthy=true,seen=now(),active_grants=excluded.active_grants;
 ANALYZE devices; ANALYZE device_profiles; ANALYZE sessions; ANALYZE grants; ANALYZE accounts;`)
	must(t, err)
	for _, group := range []string{"platform", "version", "region", "devices"} {
		page := 1
		if group == "devices" {
			page = 334
		}
		start := time.Now()
		var out api.DeviceStats
		must(t, f.admin.Do(ctx, "POST", deviceStatsPath, api.DeviceStatsFilter{Group: group, Page: page}, &out))
		t.Log(group, time.Since(start))
		expect(t, out.Users == 5000 && out.ActiveUsers == 5000 && out.OnlineUsers == 256, "wrong user counts")
		if group != "region" {
			expect(t, out.Devices == 10000 && out.OnlineDevices == 512, "wrong device counts")
		}
		if group == "devices" {
			expect(t, len(out.Rows) == 10 && out.Total == 10000, "pagination")
		}
	}

	start := time.Now()
	var registered int
	must(t, f.db.QueryRow(ctx, `SELECT count(*) FROM device_summary WHERE account_id='user-1' AND vpn_state='online'`).Scan(&registered))
	expect(t, registered == 2, "member-specific device query")
	t.Log("one member device lookup", time.Since(start))
	start = time.Now()
	must(t, f.svc.SampleDeviceStats(ctx))
	t.Log("online sampler", time.Since(start))
	start = time.Now()
	var trend api.DeviceTrends
	must(t, f.admin.Do(ctx, "POST", deviceTrendPath, api.DeviceTrendQuery{Period: "30d"}, &trend))
	t.Log("30d with one active day", time.Since(start))
	if os.Getenv("FCP_TEST_DEVICE_MONTH") == "1" {
		_, err = f.db.Exec(ctx, `INSERT INTO device_active_days(day,device_id,platform,hours)
    SELECT day-n*86400,device_id,platform,16777215 FROM device_active_days CROSS JOIN generate_series(1,29) n
    ON CONFLICT DO NOTHING; ANALYZE device_active_days;`)
		must(t, err)
		start = time.Now()
		must(t, f.admin.Do(ctx, "POST", deviceTrendPath, api.DeviceTrendQuery{Period: "30d"}, &trend))
		t.Log("30d with 300000 device-days", time.Since(start))
		expect(t, len(trend.Points) == 30 && trend.Points[0].ActiveUsers == 5000 && trend.Points[0].ActiveDevices == 10000, "first day counts")
	}
	expect(t, trend.Total.ActiveUsers == 5000 && trend.Total.ActiveDevices == 10000 && trend.Total.PeakUsers == 256 && trend.Total.PeakDevices == 512, "wrong trend counts %+v", trend.Total)
}

func TestDeviceStatusFilters(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	phone, pc := f.device(t), f.device(t)
	phone.Platform, pc.Platform = "ios", "windows"
	_, err := phone.Login(ctx, mail, pass, "Phone")
	must(t, err)
	laptop, err := pc.Login(ctx, mail, pass, "Laptop")
	must(t, err)
	read := func(group, state, vpn string) api.DeviceStats {
		t.Helper()
		var data api.DeviceStats
		must(t, f.admin.Do(ctx, "POST", deviceStatsPath, api.DeviceStatsFilter{Page: 1, Group: group, State: state, VPNState: vpn}, &data))
		return data
	}
	d := read("platform", "", "")
	expect(t, d.Users == 1 && d.OnlineUsers == 1 && d.OnlineDevices == 2 && d.VPNUsers == 0 && d.VPNDevices == 0 && d.SignedIn == 2, "two logins are not two users or VPN tunnels: %+v", d)
	must(t, pc.Do(ctx, "POST", "/v1/devices/presence", map[string]any{"foreground": false, "at_ms": time.Now().UnixMilli()}, nil))
	d = read("devices", "online", "offline")
	expect(t, len(d.Rows) == 1 && d.Rows[0].State == "online" && d.Rows[0].Name == "Phone" && d.Rows[0].LastOnline > 0, "foreground without VPN: %+v", d)
	d = read("devices", "offline", "")
	expect(t, len(d.Rows) == 1 && d.Rows[0].State == "offline" && d.Rows[0].Name == "Laptop" && d.SignedIn == 1 && d.OnlineUsers == 0, "offline still consumes a slot: %+v", d)
	must(t, f.svc.SampleDeviceStats(ctx))
	var trends api.DeviceTrends
	must(t, f.admin.Do(ctx, "POST", deviceTrendPath, api.DeviceTrendQuery{Period: "today"}, &trends))
	expect(t, trends.Total.OnlinePeakUsers == 1 && trends.Total.OnlinePeakDevices == 1 && trends.Total.OnlineSamples > 0 && trends.Total.PeakUsers == 0, "foreground peak counted as VPN %+v", trends.Total)
	must(t, pc.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
	for _, group := range []string{"devices", "version", "platform", "country", "region", "isp"} {
		d = read(group, "", "")
		expect(t, d.Devices == 1 && d.Users == 1 && d.OnlineUsers == 1, "removed counted in %s: %+v", group, d)
	}
	d = read("devices", "removed", "")
	expect(t, d.Total == 1 && d.SignedIn == 0 && d.Rows[0].State == "removed" && d.Rows[0].RemovedAt > 0 && d.Rows[0].Location == "", "invalid removed record: %+v", d)
	for _, bad := range []api.DeviceStatsFilter{{Group: "devices", Page: 1, VPNState: "removed"}, {Group: "devices", Page: 1, State: "removed", VPNState: "online"}, {Group: "version", Page: 1, State: "removed"}} {
		expect(t, f.admin.Do(ctx, "POST", deviceStatsPath, bad, nil) != nil, "invalid filter accepted %+v", bad)
	}
	noticeExec(t, f, "UPDATE devices SET removed_at=$1 WHERE id=$2", time.Now().Unix()-91*86400, laptop.Device)
	expect(t, read("devices", "removed", "").Total == 0, "old removal still visible")
}
