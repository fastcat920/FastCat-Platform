package control_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func TestDesktopSignedPublication(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	payload := "fastcat package bytes"
	a := remote.Artifact{Arch: "x64", Format: "exe", URL: "https://example.org/client.exe", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
	policy := &remote.DesktopPolicy{Mode: "normal", AutoInstall: true, ReminderHours: 24, ResumeVPN: true, Ignore: true}
	r := remote.Release{Platform: "windows", Version: "1.1.2", Build: 12, Rollout: 10000, Notes: "修复连接", Artifacts: []remote.Artifact{a}, Desktop: policy}
	p, err := (remote.DesktopProof{MinimumUpdater: 1}).Sign(key, r.Platform, remote.Update{Version: r.Version, Build: r.Build, Artifact: a})
	must(t, err)
	raw, err := json.Marshal(p)
	must(t, err)
	proof := "{}"
	calls := 0
	f.svc.ReleaseTransport = webFiles(func(req *http.Request) (*http.Response, error) {
		calls++
		body := payload
		if req.URL.String() == a.URL+".fcp.json" {
			body = proof
		} else if req.URL.String() != a.URL {
			t.Error("unexpected URL")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	})
	var saved remote.Catalog
	publish := func(prev int, op string) error {
		return f.admin.Do(ctx, "POST", "/v1/admin/releases/apply", map[string]any{"previous": prev, "action": op, "release": r}, &saved)
	}
	expect(t, publish(0, "publish") != nil && calls == 0, "missing public key")
	f.svc.DesktopUpdateKey = base64.StdEncoding.EncodeToString(pub)
	r.Proofs = map[string]remote.DesktopProof{"x64": p}
	expect(t, publish(0, "publish") != nil, "editor supplied signature trusted")
	proof = string(raw)
	r.Build++
	expect(t, publish(0, "publish") != nil, "wrong build")
	r.Build--
	must(t, publish(0, "publish"))
	target := remote.Target{Platform: "windows", Build: 5, Version: "1.0.0", Arch: "x64"}
	u := (remote.Document{Deployment: remote.PanelDeployment, Releases: saved.Releases}).Check(target, "device")
	expect(t, u != nil && u.VerifyDesktop(f.svc.DesktopUpdateKey, target) == nil, "signed update")
	must(t, publish(1, "pause"))
	proof = "{}"
	expect(t, publish(2, "resume") != nil, "tampered proof on resume")
	proof = string(raw)
	must(t, publish(2, "resume"))
	must(t, publish(3, "withdraw"))
}

func TestDesktopReleaseMonitor(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	payload := "fastcat package bytes"
	a := remote.Artifact{Arch: "x64", Format: "exe", URL: "https://example.org/client.exe", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
	policy := &remote.DesktopPolicy{Mode: "normal", AutoInstall: true, ReminderHours: 24, ResumeVPN: true, Ignore: true}
	r := remote.Release{Platform: "windows", Version: "1.1.2", Build: 12, Rollout: 10000, Notes: "修复连接", Artifacts: []remote.Artifact{a}, Desktop: policy}
	p, err := (remote.DesktopProof{MinimumUpdater: 1}).Sign(key, r.Platform, remote.Update{Version: r.Version, Build: r.Build, Artifact: a})
	must(t, err)
	raw, err := json.Marshal(p)
	must(t, err)
	proof := "{}"
	calls := 0
	f.svc.ReleaseTransport = webFiles(func(req *http.Request) (*http.Response, error) {
		calls++
		body := payload
		if req.URL.String() == a.URL+".fcp.json" {
			body = proof
		} else if req.URL.String() != a.URL {
			t.Error("unexpected URL")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	})

	proof = string(raw)
	f.svc.DesktopUpdateKey = base64.StdEncoding.EncodeToString(pub)
	policy.AutoRollout, policy.AutoPause, policy.MinSamples, policy.FailurePercent = true, true, 10, 5
	r.Rollout = 500
	type M = map[string]any
	const api = "/v1/admin/releases/"
	now := time.Now().Unix()
	apply := func(prev int, action string, at int64) error {
		return f.admin.Do(ctx, "POST", api+"apply", M{"previous": prev, "action": action, "release": r, "publish_at": at}, nil)
	}
	must(t, apply(0, "publish", now+90))
	expect(t, apply(0, "publish", now+90) != nil, "overwritten schedule")
	must(t, f.svc.ReconcileReleases(ctx, now+30))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 0)
	proof = "{}"
	must(t, f.svc.ReconcileReleases(ctx, now+100))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 0)
	noticeCount(t, f, "SELECT count(*) FROM desktop_release_schedule WHERE problem<>''", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='desktop.alert'", 1)
	var id int64
	must(t, f.db.QueryRow(ctx, "SELECT id FROM desktop_release_schedule").Scan(&id))
	must(t, f.admin.Do(ctx, "POST", api+"apply", M{"previous": 0, "action": "unschedule", "schedule": id}, nil))
	proof = string(raw)
	must(t, apply(0, "publish", now+150))
	must(t, f.svc.ReconcileReleases(ctx, now+151))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history WHERE action='scheduled'", 1)
	must(t, apply(1, "pause", 0))
	must(t, apply(2, "resume", 0))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=500", 1)
	// Simulate different authenticated devices in non-overlapping cohorts.
	sample := func(prefix, outcome string, at int64) {
		noticeExec(t, f, `INSERT INTO devices(id,account_id,name,public_key)
 SELECT $1::text||i,a.id,'tester',convert_to($1::text||i,'UTF8') FROM generate_series(1,10)i CROSS JOIN (SELECT id FROM accounts LIMIT 1)a`, prefix)
		noticeExec(t, f, `INSERT INTO release_funnel(deployment,platform,version,build,device)
 SELECT 'panel','windows','1.1.2',12,$1::text||i FROM generate_series(1,10)i`, prefix)
		noticeExec(t, f, `INSERT INTO desktop_update_events
 SELECT 'panel','windows',12,$1::text||i,step,$3 FROM generate_series(1,10)i CROSS JOIN unnest(ARRAY['installing',$2::text]) step`, prefix, outcome, at)
	}
	must(t, f.svc.ReconcileReleases(ctx, now+8000))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 3)
	sample("good", "installed", now+350)
	must(t, f.svc.ReconcileReleases(ctx, now+3600))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 3)
	must(t, f.svc.ReconcileReleases(ctx, now+8100))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=2000", 1)
	must(t, f.svc.ReconcileReleases(ctx, now+30000))
	noticeCount(t, f, "SELECT count(*) FROM client_release_history", 4)
	sample("bad", "rollback", now+30001)
	for range 2 {
		must(t, f.svc.ReconcileReleases(ctx, now+30002))
	}
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=0", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='desktop.alert'", 2)
	noticeCount(t, f, "SELECT count(*) FROM client_release_history WHERE action='stop'", 1)
	must(t, apply(5, "resume", 0))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=2000", 1)
	// Start a fresh phase after the previous test's simulated timestamps.
	noticeExec(t, f, "UPDATE client_release_history SET published=$1 WHERE revision=6", now+30100)
	sample("same-second", "rollback", now+30100)
	must(t, f.svc.ReconcileReleases(ctx, now+30300))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=2000", 1)
	sample("pass", "installed", now+30200)
	proof = "{}"
	must(t, f.svc.ReconcileReleases(ctx, now+50000))
	noticeCount(t, f, "SELECT count(*) FROM release_offers WHERE rollout=0", 1)
	noticeCount(t, f, "SELECT count(*) FROM client_release_history WHERE action='stop'", 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='desktop.alert'", 3)
}

func TestDesktopReportEvents(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c := f.device(t)
	_, err := c.Login(ctx, mail, pass, "desktop")
	must(t, err)
	type M = map[string]any
	const path = "/v1/account/release-report"
	target := remote.Target{Platform: "linux", Build: 1, Version: "1.0.0", Arch: "x64"}
	must(t, c.Do(ctx, "POST", path, M{"target": target}, nil))
	f.svc.ReleaseTransport = webFiles(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data")), ContentLength: 4}, nil
	})
	r := remote.Release{Platform: "linux", Version: "2.0.0", Build: 2, Rollout: 10000, Notes: "测试", Desktop: &remote.DesktopPolicy{Mode: "normal", ReminderHours: 24}, Artifacts: []remote.Artifact{{Arch: "x64", Format: "appimage", URL: "https://example.org/update.AppImage"}}}
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/releases/apply", M{"action": "publish", "previous": 0, "release": r}, nil))
	noticeCount(t, f, "SELECT count(*) FROM release_funnel", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 0)
	target.Build = 2
	target.Version = r.Version
	events := []M{{"build": 300, "step": "rollback"}}
	for _, s := range []string{"downloading", "download_failed", "verified", "installing", "installed", "restoring", "restored"} {
		events = append(events, M{"build": 2, "step": s})
	}
	for range 2 {
		must(t, c.Do(ctx, "POST", path, M{"target": target, "events": events, "downloaded": 2}, nil))
	}
	noticeCount(t, f, "SELECT count(*) FROM desktop_update_events", 7)
	noticeCount(t, f, "SELECT count(*) FROM desktop_update_devices WHERE installed AND restored AND NOT download_failed", 1)
	expect(t, c.Do(ctx, "POST", path, M{"target": target, "events": []M{{"build": 2, "step": "raw path"}}}, nil) != nil, "freeform telemetry")
	var out struct {
		Stats []struct{ Installed, Restored, Attempts, Upgrades int }
	}
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/releases/studio", nil, &out))
	expect(t, len(out.Stats) == 1 && out.Stats[0].Installed == 1 && out.Stats[0].Restored == 1 && out.Stats[0].Attempts == 1 && out.Stats[0].Upgrades == 1, "desktop counters")
}
