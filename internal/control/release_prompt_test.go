package control_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func TestMobileReleaseStore(t *testing.T) {
	for _, platform := range []string{"ios", "tvos", "macos-store"} {
		t.Run(platform, func(t *testing.T) {
			f := newFixture(t, time.Minute)
			ctx := t.Context()
			c := f.device(t)
			_, err := c.Login(ctx, mail, pass, "store")
			must(t, err)
			type M = map[string]any
			target := remote.Host(platform, "1.0.0", 1)
			report := func(events []M) error {
				return c.Do(ctx, "POST", "/v1/account/release-report", M{"target": target, "events": events}, nil)
			}
			must(t, report(nil))
			p := &remote.PromptPolicy{Title: "日常更新", Mode: "normal", Ignore: true, ReminderHours: 24}
			r := remote.Release{Platform: platform, Build: 2, Version: "1.1.0", Prompt: p, Notes: "更新说明", Rollout: 10000, Artifacts: []remote.Artifact{{Format: "appstore", Arch: "universal", URL: "https://apps.apple.com/app/id123456789"}}}
			apply := func(action string, prev int, at int64) error {
				return f.admin.Do(ctx, "POST", "/v1/admin/releases/apply", M{"action": action, "release": r, "previous": prev, "publish_at": at}, nil)
			}
			p.Background = true
			expect(t, apply("publish", 0, 0) != nil, "store accepted background installer")
			p.Background = false
			now := time.Now().Unix()
			must(t, apply("publish", 0, now+120))
			must(t, f.svc.ReconcileReleases(ctx, now+119))
			noticeCount(t, f, "SELECT count(*) FROM release_offers", 0)
			must(t, f.svc.ReconcileReleases(ctx, now+120))
			noticeCount(t, f, "SELECT count(*) FROM release_funnel", 1)
			noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 0)
			var v struct {
				Catalog remote.Catalog `json:"client_releases"`
			}
			c.Platform = platform
			must(t, c.Do(ctx, "GET", "/v1/public/features", nil, &v))
			must(t, v.Catalog.Validate())
			expect(t, len(v.Catalog.Releases) == 1, "missing scheduled release")
			u := (remote.Document{Deployment: remote.PanelDeployment, Releases: v.Catalog.Releases}).Check(target, "phone")
			expect(t, u != nil && u.Prompt != nil && *u.Prompt == *p && u.Desktop == nil && !u.Required, "store policy did not round trip")
			expect(t, report([]M{{"step": "downloading", "build": 2}}) != nil, "store sent download telemetry")
			r.RequiredBelow = r.Build
			p.Ignore = false
			p.Notify = true
			must(t, apply("publish", 1, 0))
			noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 1)
			must(t, apply("pause", 2, 0))
			noticeCount(t, f, "SELECT count(*) FROM release_eligible", 0)
			must(t, apply("resume", 3, 0))
			noticeCount(t, f, "SELECT count(*) FROM release_eligible WHERE mandatory", 1)
			noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 1)
		})
	}
}

func TestMobileReleaseAPK(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	type M = map[string]any
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "phone")
	must(t, err)
	body := "apk"
	f.svc.ReleaseTransport = webFiles(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	})
	const api = "/v1/admin/releases/apply"
	p := &remote.PromptPolicy{Mode: "recommended", ReminderHours: 6, Notify: true, Background: true, AutoPause: true, MinSamples: 10, AutoRollout: true}
	r := remote.Release{Platform: "android", Build: 2, Version: "2.0.0", Notes: "升级", Rollout: 500, Artifacts: []remote.Artifact{{Format: "apk", Arch: "universal", URL: "https://example.org/fastcat.apk"}}, Prompt: p}
	now := time.Now().Unix()
	publish := func(prev int, at int64) error {
		return f.admin.Do(ctx, "POST", api, M{"previous": prev, "action": "publish", "release": r, "publish_at": at}, nil)
	}
	must(t, publish(0, now+90))
	body = "changed"
	must(t, f.svc.ReconcileReleases(ctx, now+100))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 0)
	noticeCount(t, f, "SELECT count(*) FROM desktop_release_schedule WHERE problem<>''", 1)
	var schedule int64
	must(t, f.db.QueryRow(ctx, "SELECT id FROM desktop_release_schedule").Scan(&schedule))
	must(t, f.admin.Do(ctx, "POST", api, M{"action": "unschedule", "schedule": schedule}, nil))
	must(t, publish(0, 0))
	sample := func(prefix, step string, at int64) {
		noticeExec(t, f, `INSERT INTO devices(id,account_id,name,public_key)
 SELECT $1::text||i,a.id,'tester',convert_to($1::text||i,'UTF8') FROM generate_series(1,20)i CROSS JOIN (SELECT id FROM accounts LIMIT 1)a`, prefix)
		noticeExec(t, f, `INSERT INTO release_funnel(deployment,platform,version,build,device)
 SELECT 'panel','android','2.0.0',2,$1::text||i FROM generate_series(1,20)i`, prefix)
		noticeExec(t, f, `INSERT INTO desktop_update_events
 SELECT 'panel','android',2,$1::text||i,step,$3 FROM generate_series(1,20)i CROSS JOIN unnest(ARRAY['downloading',$2::text]) step`, prefix, step, at)
	}
	sample("healthy", "verified", now+20)
	must(t, f.svc.ReconcileReleases(ctx, now+8000))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=500", 1)
	noticeExec(t, f, "UPDATE release_funnel SET upgraded=true WHERE device NOT IN ('healthy1','healthy2')")
	must(t, f.svc.ReconcileReleases(ctx, now+8100))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=500", 1)
	noticeExec(t, f, "UPDATE release_funnel SET upgraded=true WHERE device='healthy2'")
	must(t, f.svc.ReconcileReleases(ctx, now+8200))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=2000", 1)
	must(t, f.svc.ReconcileReleases(ctx, now+30000))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history WHERE action='advance'", 1)
	sample("failed", "download_failed", now+30001)
	for range 2 {
		must(t, f.svc.ReconcileReleases(ctx, now+30002))
	}
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=0", 1)
	noticeCount(t, f, "SELECT count(*) FROM client_release_history WHERE action='stop'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='desktop.alert'", 2)
	// A fresh release can collect Android transfer events, never a self-reported installation.
	r.Rollout = 10000
	r.Build = 3
	r.Version = "3.0.0"
	p.AutoRollout = false
	must(t, publish(3, 0))
	target := remote.Host("android", "2.0.0", 2)
	report := func(steps ...string) error {
		var events []M
		for _, step := range steps {
			events = append(events, M{"build": 3, "step": step})
		}
		return c.Do(ctx, "POST", "/v1/account/release-report", M{"target": target, "events": events}, nil)
	}
	expect(t, report("installed") != nil, "APK accepted install event")
	for range 2 {
		must(t, report("downloading", "download_failed", "verified"))
	}
	noticeCount(t, f, "SELECT count(*) FROM desktop_update_events WHERE build=3", 3)
	noticeCount(t, f, "SELECT count(*) FROM desktop_update_devices WHERE build=3 AND verified AND NOT download_failed", 1)
	noticeCount(t, f, "SELECT count(*) FROM release_funnel WHERE build=3 AND upgraded", 0)
	target.Build = 3
	must(t, report())
	noticeCount(t, f, "SELECT count(*) FROM release_funnel WHERE build=3 AND upgraded", 0)
	target.Version = "3.0.0"
	must(t, report())
	noticeCount(t, f, "SELECT count(*) FROM release_funnel WHERE build=3 AND upgraded", 1)
}
