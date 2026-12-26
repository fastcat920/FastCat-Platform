package control_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
)

func TestReleaseStudio(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	root := "/v1/admin/releases"
	c := f.device(t)
	_, e := c.Login(ctx, mail, pass, "mobile")
	must(t, e)
	type M = map[string]any
	must(t, c.Do(ctx, "POST", "/v1/account/notifications/sync", M{"platform": "ios", "local": true}, nil))
	report := func(build int, version string) {
		must(t, c.Do(ctx, "POST", "/v1/account/release-report", M{"target": M{"platform": "ios", "version": version, "build": build, "arch": "universal"}}, nil))
	}
	report(1, "1.0.0")
	r := remote.Release{Platform: "ios", Notes: "新增功能", Version: "1.1.0", Build: 2, Rollout: 10000, Artifacts: []remote.Artifact{{Arch: "universal", Format: "testflight", URL: "https://testflight.apple.com/join/abcd"}}}
	step := func(action string, rev int) {
		t.Helper()
		in := M{"action": action, "release": r, "previous": rev}
		must(t, f.admin.Do(ctx, "POST", root+"/apply", in, nil))
		expect(t, f.admin.Do(ctx, "POST", root+"/apply", in, nil) != nil, "stale release accepted")
	}
	step("publish", 0)
	noticeDrain(t, f, time.Now().Unix()+2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='push' AND endpoint LIKE 'local/%'", 1)
	step("pause", 1)
	noticeCount(t, f, "SELECT count(*) FROM release_eligible", 0)
	step("resume", 2)
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='client.update'", 1)
	report(2, "1.1.0")
	noticeCount(t, f, "SELECT count(*) FROM release_funnel WHERE upgraded", 1)
	step("withdraw", 3)
	var result struct {
		Current int

		Stats []struct{ Upgrades int }
	}
	must(t, f.admin.Do(ctx, "GET", root+"/studio", nil, &result))
	expect(t, result.Current == 4 && len(result.Stats) == 1 && result.Stats[0].Upgrades == 1, "studio aggregation")

	body := "fake binary"
	f.svc.ReleaseTransport = webFiles(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	})
	r = remote.Release{Platform: "android", Build: 3, Version: "2.0.0", Notes: "修复连接", Rollout: 10000, Artifacts: []remote.Artifact{{Format: "apk", Arch: "universal", URL: "https://example.org/app.apk"}}}
	step("publish", 4)
	var links []api.WebDownload
	must(t, f.admin.Do(ctx, "GET", "/v1/public/downloads", nil, &links))
	expect(t, len(links) == 1 && links[0].Artifacts[0].Size == int64(len(body)) && len(links[0].Artifacts[0].SHA256) == 64, "installer integrity")
	c.Platform = "android"
	var features struct {
		Catalog remote.Catalog `json:"client_releases"`
	}
	must(t, c.Do(ctx, "GET", "/v1/public/features", nil, &features))
	expect(t, features.Catalog.Owns("ios") && len(features.Catalog.Releases) == 1 && features.Catalog.Releases[0].Notes == r.Notes, "panel catalog")
	body = "changed"
	expect(t, f.admin.Do(ctx, "POST", root+"/apply", M{"action": "publish", "previous": 5, "release": r}, nil) != nil, "build reuse")
	body = "new binary"
	r.Rollout = 500
	r.Build = 4
	step("publish", 5)
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/releases/links", nil, &links))
	expect(t, len(links) == 1 && links[0].Build == 3, "gray release replaced public download")
	step("pause", 6)
	must(t, f.admin.Do(ctx, "GET", "/v1/public/downloads", nil, &links))
	expect(t, len(links) == 0, "paused public")
}
