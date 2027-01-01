package control_test

import (
	"errors"
	"testing"
	"time"

	"fastcat.local/platform/api"
)

const deviceTrendPath = "/v1/admin/device-trends"

func TestDeviceTrends(t *testing.T) {
	f := newFixture(t, time.Hour)
	ctx := t.Context()
	run := func(sql string, args ...any) {
		t.Helper()
		_, err := f.db.Exec(ctx, sql, args...)
		must(t, err)
	}
	read := func(q api.DeviceTrendQuery) api.DeviceTrends {
		t.Helper()
		var out api.DeviceTrends
		must(t, f.admin.Do(ctx, "POST", deviceTrendPath, q, &out))
		return out
	}
	yesterday := read(api.DeviceTrendQuery{Period: "yesterday"})
	expect(t, yesterday.Hourly && len(yesterday.Points) == 24 && yesterday.Total.Samples == 0, "absent data presented as measured")
	day := yesterday.Points[0].At
	zone := time.FixedZone("UTC+8", 28800)
	date := func(offset int) string { return time.Unix(day, 0).In(zone).AddDate(0, 0, offset).Format("2006-01-02") }
	expect(t, (day+28800)%86400 == 0 && yesterday.Points[23].At == day+23*3600, "wrong timezone")
	f.publish(t, "127.0.0.1:33801")
	a, b := f.device(t), f.device(t)
	a.Platform, b.Platform = "ios", "windows"
	phone, err := a.Login(ctx, mail, pass, "phone")
	must(t, err)
	desk, err := b.Login(ctx, mail, pass, "pc")
	must(t, err)
	ga, err := a.Grant(ctx, "direct")
	must(t, err)
	gb, err := b.Grant(ctx, "direct")
	must(t, err)
	run(`INSERT INTO agent_status(agent_id,desired,applied,healthy,seen,active_grants)
 VALUES('exit',1,1,true,now(),$1) ON CONFLICT(agent_id) DO UPDATE SET desired=1,applied=1,healthy=true,seen=now(),active_grants=$1`, []string{ga.ID, gb.ID})
	run(`INSERT INTO device_active_days VALUES($1,$2,'ios',1)`, day-90*86400, phone.Device)
	run(`INSERT INTO device_vpn_hours VALUES($1,'',5,6,1,0,0)`, day-90*86400)
	must(t, f.svc.SampleDeviceStats(ctx))
	must(t, f.svc.SampleDeviceStats(ctx))
	var old int
	must(t, f.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM device_active_days WHERE day<$1)+(SELECT count(*) FROM device_vpn_hours WHERE bucket<$1)`, day).Scan(&old))
	expect(t, old == 0, "retention failed")
	today := read(api.DeviceTrendQuery{Period: "today"})
	expect(t, today.Total.PeakUsers == 1 && today.Total.PeakDevices == 2 && today.Total.ActiveUsers == 1 && today.Total.ActiveDevices == 2 && today.Total.Samples >= 1 && today.Total.Samples <= 2 && today.Total.Incomplete == 0, "wrong peaks %+v", today.Total)
	ios := read(api.DeviceTrendQuery{Period: "today", Platform: "ios"})
	expect(t, ios.Total.ActiveDevices == 1 && ios.Total.PeakUsers == 1 && ios.Total.PeakDevices == 1, "platform counts %+v", ios.Total)
	linux := read(api.DeviceTrendQuery{Period: "today", Platform: "linux"})
	expect(t, linux.Total.ActiveDevices == 0 && linux.Total.PeakUsers == 0 && linux.Total.Samples >= 1, "missing zero")
	run(`UPDATE device_profiles SET seen=$1 WHERE device_id=$2`, day, phone.Device)
	run(`UPDATE device_profiles SET seen=$1 WHERE device_id=$2`, day+10, phone.Device)
	run(`UPDATE device_profiles SET seen=$1 WHERE device_id=$2`, day+86399, phone.Device)
	run(`UPDATE device_profiles SET seen=$1 WHERE device_id=$2`, day+86399, desk.Device)
	run(`INSERT INTO device_vpn_hours VALUES($1,'',3,3,5,0,0),($2,'',2,4,3,1,0)`, day, day+23*3600)
	detail := read(api.DeviceTrendQuery{Period: "custom", From: date(0), Until: date(0)})
	expect(t, len(detail.Points) == 24 && detail.Points[0].ActiveDevices == 1 && detail.Points[1].ActiveDevices == 0 && detail.Points[23].ActiveDevices == 2, "hourly activity mismatch")
	expect(t, detail.Total.OnlineSamples == 0 && detail.Total.OnlinePeakUsers == 0 && detail.Total.PeakUsers == 3 && detail.Total.PeakDevices == 4 && detail.Total.Incomplete == 1 && detail.Total.Samples == 8, "hourly peaks %+v", detail.Total)
	for period, n := range map[string]int{"7d": 7, "30d": 30, "custom": 90} {
		q := api.DeviceTrendQuery{Period: period}
		if period == "custom" {
			q.From, q.Until = date(-88), date(1)
		}
		out := read(q)
		expect(t, !out.Hourly && len(out.Points) == n && out.Points[n-2].ActiveUsers == 1 && out.Total.ActiveUsers == 1 && out.Total.ActiveDevices == 2 && out.Total.PeakUsers == 3, "dedup %s %+v", period, out.Total)
	}
	run(`UPDATE agent_status SET active_grants=NULL`)
	run(`UPDATE device_vpn_hours SET last_minute=0 WHERE bucket>=$1`, day+86400)
	must(t, f.svc.SampleDeviceStats(ctx))
	check := read(api.DeviceTrendQuery{Period: "today"})
	expect(t, check.Total.Incomplete == 1 && check.Total.PeakUsers == 1, "agent loss reset the peak or lost status %+v", check.Total)
	for _, q := range []api.DeviceTrendQuery{{Period: "all"}, {Period: "7d", From: date(0)}, {Period: "today", Platform: "not-an-os"}, {Period: "custom", From: date(-89), Until: date(0)}, {Period: "custom", From: date(0), Until: date(2)}, {Period: "custom", From: date(1), Until: date(0)}, {Period: "custom", From: "bad", Until: date(0)}} {
		expect(t, f.admin.Do(ctx, "POST", deviceTrendPath, q, nil) != nil, "bad trend filter accepted %+v", q)
	}
	support, _ := f.staffAccount(t, "trendhelp", "support")
	err = support.Do(ctx, "POST", deviceTrendPath, api.DeviceTrendQuery{Period: "today"}, nil)
	expect(t, errors.Is(err, api.Error{Code: "forbidden"}), "support gained access %v", err)
}
