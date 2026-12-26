package control_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
)

type webFiles func(*http.Request) (*http.Response, error)

func (f webFiles) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFormalDownloads(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Minute)
	admin, _ := f.staffAccount(t, "web", "publisher")
	ops, _ := f.staffAccount(t, "check", "ops")
	const path = "/v1/admin/releases/downloads"
	expect(t, ops.Do(ctx, "GET", path, nil, nil) != nil, "publisher access required")
	view := func(want string) {
		t.Helper()
		res, e := f.server.Client().Get(f.server.URL + "/v1/public/downloads")
		must(t, e)
		defer res.Body.Close()
		body, e := io.ReadAll(res.Body)
		must(t, e)
		var published []api.WebDownload
		must(t, json.Unmarshal(body, &published))
		got := ""
		for _, r := range published {
			got += fmt.Sprintf("%s-%d ", r.Platform, r.Build)
			expect(t, len(r.Artifacts) == 2 && r.Artifacts[1].Arch == "arm64" && r.Artifacts[0].SHA256 == api.Hash([]byte("abcd")), "incomplete files")
		}
		expect(t, res.StatusCode == 200 && published != nil && strings.TrimSpace(got) == want && !strings.Contains(string(body), "hidden"), "wrong public catalog %s, want %s", string(body), want)
	}
	view("")
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	b := remote.Bootstrap{URLs: []string{f.server.URL + "/oss/fastcat.json"}, Deployment: "web-lab", PublicKey: pub, Minimum: 1}
	must(t, f.svc.ConfigurePublic(b))
	now := time.Now()
	doc := remote.Document{Format: remote.Format, Deployment: b.Deployment, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), Sites: []string{f.server.URL}, API: f.server.URL, Terms: f.server.URL + "/terms", Privacy: f.server.URL + "/privacy", Features: remote.Features{Latency: "icon"}}
	publish := func(releases ...remote.Release) {
		t.Helper()
		doc.Releases = append([]remote.Release{}, releases...)
		doc.Revision++
		raw, e := remote.Sign(doc, key)
		must(t, e)
		must(t, admin.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Previous: doc.Revision - 1, Digest: doc.Digest(), Document: string(raw)}, nil))
	}
	file := func(platform, format string, build int64, ratio int) remote.Release {
		v := remote.Release{Platform: platform, Version: fmt.Sprintf("1.0.%d", build), Build: build, Rollout: ratio, Notes: "hidden"}
		for _, arch := range []string{"x64", "arm64"} {
			v.Artifacts = append(v.Artifacts, remote.Artifact{Arch: arch, URL: fmt.Sprintf("https://files.example.invalid/%s/%d/%s.%s", platform, build, arch, format), Format: format, Size: 4, SHA256: api.Hash([]byte("abcd"))})
		}
		return v
	}
	var count atomic.Int32
	var corrupt atomic.Bool
	tr := webFiles(func(req *http.Request) (*http.Response, error) {
		count.Add(1)
		data := "abcd"
		if corrupt.Load() && req.URL.Path == "/windows/2/arm64.exe" {
			data = "bad!"
		}
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	check := func() { t.Helper(); must(t, f.svc.VerifyDownloads(ctx, tr)) }
	windows := file("windows", "exe", 1, 10000)
	android := file("android", "apk", 1, 10000)
	publish(windows, android)
	view("")
	check()
	view("windows-1 android-1")
	check()
	expect(t, count.Load() == 4, "duplicate transfer")
	publish(windows, android) // renewed signature, identical file stamp
	check()
	var verifiedRevision int64
	must(t, f.db.QueryRow(ctx, "SELECT revision FROM release_checks WHERE platform='windows' AND build=1").Scan(&verifiedRevision))
	expect(t, count.Load() == 4 && verifiedRevision == doc.Revision, "same file should retain approval and use its latest signed proof")
	windows = file("windows", "exe", 2, 1250)
	android = file("android", "apk", 2, 10000)
	publish(windows, android)
	check()
	expect(t, count.Load() == 6, "gray update was downloaded")
	view("windows-1 android-2")
	windows.Rollout = 10000
	publish(windows, android)
	view("windows-1 android-2")
	corrupt.Store(true)
	check()
	view("windows-1 android-2")
	var rows []api.WebCheck
	must(t, admin.Do(ctx, "GET", path, nil, &rows))
	expect(t, len(rows) == 2 && rows[0].Status == "digest" && rows[0].PublicBuild == 1 && rows[1].Status == "ok", "invalid failure report %+v", rows)
	corrupt.Store(false)
	_, e = f.db.Exec(ctx, "UPDATE release_checks SET checked=0 WHERE platform='windows' AND build=2")
	must(t, e)
	check()
	view("windows-2 android-2")
	// Pausing a published build restores only a still-verified earlier release.
	windows.Rollout = 0
	publish(windows, android)
	view("windows-1 android-2")
	// A slow or duplicated job cannot replace the last good release after a new revision.
	windows.Rollout = 10000
	publish(windows, android)
	started, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan error, 1)
	pause := webFiles(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "x64.exe") {
			started <- struct{}{}
			<-release
		}
		return tr(req)
	})
	go func() { done <- f.svc.VerifyDownloads(ctx, pause) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("check did not start")
	}
	check()
	view("windows-1 android-2")
	publish(file("windows", "exe", 3, 100), android)
	close(release)
	must(t, <-done)
	view("windows-1 android-2")
	_, e = f.db.Exec(ctx, "UPDATE release_checks SET checked=0 WHERE platform='windows' AND build=1")
	must(t, e)
	view("android-2")
	check()
	view("windows-1 android-2")
	// An obsolete proof is irrelevant. The most recent full, verified
	// release must still be signed to qualify as a fallback.
	_, e = f.db.Exec(ctx, "UPDATE release_history SET raw='{}'::bytea WHERE revision=1")
	must(t, e)
	view("windows-1 android-2")
	_, e = f.db.Exec(ctx, "UPDATE release_history SET raw='{}'::bytea WHERE revision=$1", verifiedRevision)
	must(t, e)
	view("android-2")
	publish()
	view("")
	publish(android)
	view("")
	check()
	view("android-2")
	_, e = f.db.Exec(ctx, "UPDATE release_history SET raw='{}'::bytea WHERE revision=$1", doc.Revision)
	must(t, e)
	view("")
}
