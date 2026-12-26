package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func sample(now time.Time) Document {
	return Document{Format: Format, Deployment: "dev-lab", Revision: 5, Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), API: "https://api.example.invalid", Sites: []string{"https://www.example.invalid"}, Terms: "https://www.example.invalid/terms", Privacy: "https://www.example.invalid/privacy", Features: Features{true, true, "number"}, Releases: []Release{}}
}
func TestDocument(t *testing.T) {
	now := time.Now()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	b := Bootstrap{"dev-lab", []string{"https://oss.example.invalid/fcp.json"}, pub, 5}
	doc := sample(now)
	signed, e := Sign(doc, key)
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{
		bytes.Replace(signed, []byte("number"), []byte("icon"), 1),
		bytes.Replace(signed, []byte(`"revision":5`), []byte(`"revision":7,"revision":5`), 1),
		bytes.Replace(signed, []byte(`"revision":5`), []byte(`"Revision":5`), 1),
		bytes.Replace(signed, []byte(`"revision":5`), []byte(`"token":"oops","revision":5`), 1),
		append(bytes.Clone(signed), '0'),
		bytes.Repeat([]byte(" "), MaxSize+1),
	} {
		if _, e := b.Verify(bad, now); e == nil {
			t.Error("malformed config accepted")
		}
	}
	var pretty bytes.Buffer
	if e = json.Indent(&pretty, signed, "", "  "); e != nil {
		t.Fatal(e)
	}
	if v, e := b.Verify(pretty.Bytes(), now); e != nil || v.Digest() != doc.Digest() {
		t.Fatal(e)
	}
	if _, e := b.Verify(signed, now.Add(time.Hour)); !errors.Is(e, ErrExpired) {
		t.Fatal(e)
	}
	if _, e := b.Verify(signed, now.Add(-3*time.Minute)); !errors.Is(e, ErrExpired) {
		t.Fatal(e)
	}
	b.Minimum = 6
	if _, e := b.Verify(signed, now); !errors.Is(e, ErrRollback) {
		t.Fatal(e)
	}
	b.Deployment = "other"
	if _, e := b.Verify(signed, now); !errors.Is(e, ErrSignature) {
		t.Fatal(e)
	}
	for _, u := range []string{"http://host", "https://user:pass@evil", "https://host:0", "https://host:222222", "https://host?secret", "https://example.invalid/path", "https://host#", "https://host\\path"} {
		doc.API = u
		if _, e = Sign(doc, key); e == nil {
			t.Error("accepted", u)
		}
	}
}
func TestMirrors(t *testing.T) {
	now := time.Now()
	pub, k, _ := ed25519.GenerateKey(rand.Reader)
	d := sample(now)
	sign := func(v int64) []byte {
		d.Revision = v
		data, e := Sign(d, k)
		if e != nil {
			t.Fatal(e)
		}
		return data
	}
	var contents sync.Map
	contents.Store("/a", sign(5))
	contents.Store("/b", sign(6))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("private data sent to mirror")
		}
		if v, ok := contents.Load(r.URL.Path); ok {
			w.Write(v.([]byte))
			return
		}
		if r.URL.Path == "/redirected" {
			t.Error("redirect followed")
		}
		http.Redirect(w, r, "/redirected", 302)
	}))
	defer server.Close()
	boot := Bootstrap{"dev-lab", []string{server.URL + "/a", server.URL + "/b", server.URL + "/redirect"}, pub, 1}
	feed := &Loader{Bootstrap: boot}
	run := func() error { return feed.Refresh(context.Background(), server.Client().Transport, now) }
	if e := run(); e != nil || feed.Last.Revision != 6 || feed.Due(now.Add(299*time.Second)) || !feed.Due(now.Add(300*time.Second)) {
		t.Fatal(e)
	}
	cache := feed.Raw
	d.Features.Latency = "icon"
	contents.Store("/a", sign(6))
	if e := run(); !errors.Is(e, ErrConflict) {
		t.Error("expected conflict", e)
	}
	contents.Store("/a", sign(7))
	if e := run(); e != nil || feed.Last.Features.Latency != "icon" {
		t.Error(e)
	}
	contents.Store("/a", sign(2))
	if e := run(); !errors.Is(e, ErrRollback) {
		t.Error(e)
	}
	if feed.Restore(cache, now) {
		t.Error("restored rollback")
	}
	latest := feed.Raw
	feed = &Loader{Bootstrap: boot}
	if !feed.Restore(latest, now) || !feed.Due(now) || feed.Source != "cache" {
		t.Error("cache")
	}
	if feed.Restore(latest, now.Add(time.Hour)) {
		t.Fatal("expired loaded")
	}
	if e := run(); !errors.Is(e, ErrRollback) {
		t.Error("expired floor", e)
	}
}
func TestSingleFileSixPlatforms(t *testing.T) {
	now := time.Now()
	d := sample(now)
	for platform, format := range map[string]string{"android": "apk", "linux": "deb", "windows": "exe", "macos": "dmg", "ios": "appstore", "tvos": "testflight"} {
		r := Release{Platform: platform, Version: "1.1.0", Build: 24, Rollout: 10000, RequiredBelow: 19, Notes: "更新说明"}
		for _, arch := range []string{"universal", "arm64", "x64", "armv7"} {
			if !supported(platform, arch) {
				continue
			}
			a := Artifact{Arch: arch, Format: format, Size: 120, SHA256: strings.Repeat("b", 64), URL: fmt.Sprintf("https://cdn.example.invalid/%s-%s.%s", platform, arch, format)}
			if format == "appstore" {
				a = Artifact{Arch: arch, Format: format, URL: "https://apps.apple.com/us/app/fastcat/id123456789"}
			}
			if format == "testflight" {
				a = Artifact{Arch: arch, Format: format, URL: "https://testflight.apple.com/join/fastcat"}
			}
			r.Artifacts = append(r.Artifacts, a)
		}
		d.Releases = append(d.Releases, r)
	}
	pub, k, _ := ed25519.GenerateKey(rand.Reader)
	b := Bootstrap{d.Deployment, []string{"https://oss.example.invalid/d.json"}, pub, 1}
	raw, e := Sign(d, k)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range d.Releases {
		for _, a := range r.Artifacts {
			v, e := b.Verify(raw, now)
			if e != nil {
				t.Fatal(e)
			}
			target := Target{r.Platform, 18, "1.0.5", a.Arch}
			update := v.Check(target, "device1")
			if update == nil || update.Artifact != a || !update.Required {
				t.Fatal(target, update)
			}
			target.Build = 23
			target.Version = r.Version
			if u := v.Check(target, "device1"); u == nil || u.Required {
				t.Fatal("same version upgrade", target)
			}
			target.Build = 24
			if v.Check(target, "device1") != nil {
				t.Fatal("stale update")
			}
		}
	}
	d.Releases[0].Rollout = 0
	if d.Validate() == nil {
		t.Fatal("partial rollout cannot force upgrade")
	}
	d.Releases[0].RequiredBelow = 0
	if d.Check(Target{d.Releases[0].Platform, 15, "1.0.3", "universal"}, "member") != nil {
		t.Fatal("rollout")
	}
}

func TestNearExpiryRefresh(t *testing.T) {
	now := time.Now()
	l := Loader{Last: sample(now), Checked: now}
	l.Last.Expires = now.Add(20 * time.Second).Unix()
	if l.Due(now) || l.Due(now.Add(time.Second)) || !l.Due(now.Add(15*time.Second)) {
		t.Error("near-expiry polling should be bounded")
	}
	l.Checked = now.Add(18 * time.Second)
	if !l.Due(now.Add(20 * time.Second)) {
		t.Error("expired configuration must not be delayed")
	}
}
