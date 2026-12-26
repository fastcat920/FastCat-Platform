package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func TestOfflineDraftAndStagedRelease(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	boot := remote.Bootstrap{Deployment: "fastcat-demo", URLs: []string{"https://example.invalid/config.json"}, Minimum: 1, PublicKey: pub}
	var n, mode atomic.Int32
	data := []byte("complete signed package fixture")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.URL.Path != "/releases/v2/android/demo.apk" || r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected fetch")
			w.WriteHeader(400)
			return
		}
		switch mode.Load() {
		case 0:
			w.Write(data)
		case 1:
			w.Write(bytes.Repeat([]byte{'x'}, len(data)))
		case 2:
			http.Redirect(w, r, "/stop", 302)
		case 3:
			w.Write(data[1:])
		}
	}))
	defer server.Close()
	url := server.URL + "/releases/v2/android/demo.apk"
	newDraft := func() remote.Document {
		var d remote.Document
		if e := load("../../deploy/oss/document.example.json", &d); e != nil {
			t.Fatal(e)
		}
		d.Releases = d.Releases[:3]
		d.Releases[0].Artifacts = []remote.Artifact{{Arch: "arm64", Format: "apk", URL: url}}
		d.Issued = now.Unix()
		d.Expires = d.Issued + 3600
		return d
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "android")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "demo.apk"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("demo.apk", filepath.Join(dest, "alias.apk")); err != nil {
		t.Fatal(err)
	}
	d := newDraft()
	if err := prepare(boot, &d, dir, now); err != nil {
		t.Fatal(err)
	}
	a := d.Releases[0].Artifacts[0]
	if a.Size != int64(len(data)) || a.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || n.Load() != 0 || d.Releases[1].Artifacts[0].SHA256 != "" {
		t.Fatal("unsafe preparation")
	}
	for _, v := range []string{"../demo.apk", "alias.apk", "missing.apk", "demo.exe", "%2e%2e%2fdemo.apk"} {
		x := newDraft()
		x.Releases[0].Artifacts[0].URL = server.URL + "/" + v
		if prepare(boot, &x, dir, now) == nil {
			t.Error("unsafe package", v)
		}
	}
	x := newDraft()
	x.Releases[0].Artifacts = append(x.Releases[0].Artifacts, a)
	x.Releases[0].Artifacts[1].Arch = "armv7"
	if prepare(boot, &x, dir, now) == nil {
		t.Fatal("duplicate source")
	}
	sign := func(d remote.Document) []byte {
		b, e := remote.Sign(d, key)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	raw := sign(d)
	check := func(b []byte, want string, fail bool) {
		var out bytes.Buffer
		err := checkArtifacts(context.Background(), boot, b, server.Client().Transport, &out)
		if (err != nil) != fail || !strings.Contains(out.String(), want) {
			t.Fatalf("%v %s", err, out.String())
		}
	}
	check([]byte("{}"), "", true)
	if n.Load() != 0 {
		t.Fatal("unsigned download")
	}
	for i, want := range []string{"state=ok", "state=digest", "state=http-302", "state=size"} {
		mode.Store(int32(i))
		check(raw, want, i > 0)
	}
	if n.Load() != 4 {
		t.Fatal("fetched redirect or store")
	}
	for _, s := range []string{"-1", "0", "10%", "010", "10001"} {
		if _, e := rollout(boot, raw, "android", s, now); e == nil {
			t.Error("invalid rollout", s)
		}
	}
	target := remote.Target{Platform: "android", Version: "0.1.0", Build: 1, Arch: "arm64"}
	selected := map[int]bool{}
	for i, bps := range []int{1000, 5000, 10000, 0} {
		next, e := rollout(boot, raw, "android", strconv.Itoa(bps), now)
		if e != nil || next.Revision != int64(2+i) || next.Releases[0].Artifacts[0] != a || next.Releases[2].Rollout != 0 {
			t.Fatal("rollout", e)
		}
		raw = sign(next)
		count := 0
		for j := 0; j < 10000; j++ {
			chosen := next.Check(target, strconv.Itoa(j)) != nil
			if bps > 0 && selected[j] && !chosen {
				t.Fatal("cohort drift")
			}
			if chosen {
				count++
			}
			selected[j] = chosen
		}
		if bps == 0 && count != 0 || bps == 10000 && count != 10000 || bps == 1000 && (count < 800 || count > 1200) || bps == 5000 && (count < 4600 || count > 5400) {
			t.Fatal("wrong audience", count)
		}
		t.Logf("rollout=%d selected=%d/10000", bps, count)
	}
	d.Releases[0].Rollout = 10000
	d.Releases[0].RequiredBelow = d.Releases[0].Build
	if _, e := rollout(boot, sign(d), "android", "0", now); e == nil {
		t.Fatal("mandatory release suppressed")
	}
	if _, e := rollout(boot, raw, "android", "1", now.Add(8*24*time.Hour)); e == nil {
		t.Fatal("expired")
	}
}
