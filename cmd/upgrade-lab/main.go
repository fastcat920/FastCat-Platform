//go:build fcplab

// One-use, loopback-only update origin. No service, employee or account keys.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"fastcat.local/platform/sdk/remote"
)

func must(e error) {
	if e != nil {
		log.Fatal(e)
	}
}

func main() {
	dir := flag.String("out", "", "new isolated fixture")
	build := flag.Int64("build", 0, "candidate build")
	version := flag.String("version", "0.1.0", "candidate version")
	flag.Parse()
	if *build < 2 || *build > 2100000000 || *dir == "" {
		log.Fatal("invalid arguments")
	}
	must(os.Mkdir(*dir, 0700))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, end := context.WithTimeout(ctx, 25*time.Minute)
	defer end()
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	base := server.URL
	u, _ := url.Parse(base)
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	b := remote.Bootstrap{Deployment: "upgrade-lab", PublicKey: pub, Minimum: 1, URLs: []string{base + "/oss/fastcat.json"}}
	now := time.Now()
	d := remote.Document{Deployment: b.Deployment, Format: remote.Format, Issued: now.Unix(), Expires: now.Add(25 * time.Minute).Unix(), Revision: 1, API: base, Sites: []string{base}, Privacy: base + "/privacy", Terms: base + "/terms", Features: remote.Features{Latency: "number"}, Releases: []remote.Release{}}
	raw, e := json.Marshal(map[string]any{"oss": b, "base": base, "root": server.Certificate().Raw, "test_target": u.Host})
	must(e)
	must(os.WriteFile(filepath.Join(*dir, "client.json"), raw, 0600))
	path := filepath.Join(*dir, "candidate.apk")
	for {
		if f, e := os.Lstat(path); e == nil && f.Mode().IsRegular() && f.Size() > 0 && f.Size() <= 160<<20 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	apk, e := os.ReadFile(path)
	must(e)
	a := remote.Artifact{Arch: "universal", Format: "apk", Size: int64(len(apk)), URL: base + "/build.apk", SHA256: fmt.Sprintf("%x", sha256.Sum256(apk))}
	d.Releases = []remote.Release{{Platform: "android", Version: *version, Build: *build, RequiredBelow: *build, Rollout: 10000, Notes: "仅用于本机安装验收", Artifacts: []remote.Artifact{a}}}
	signed, e := remote.Sign(d, key)
	must(e)
	withdrawn := d
	withdrawn.Revision = 2
	withdrawn.Releases = []remote.Release{}
	hold, e := remote.Sign(withdrawn, key)
	must(e)
	d.Revision = 3
	resumed, e := remote.Sign(d, key)
	must(e)
	// Only the operator of the private fixture can advance its policy.
	visible := func(name string) bool {
		f, err := os.Lstat(filepath.Join(*dir, name))
		return err == nil && f.Mode().IsRegular()
	}
	mux.HandleFunc("GET /oss/fastcat.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case visible("resume"):
			w.Write(resumed)
			log.Print("served revision 3")
		case visible("pause"):
			w.Write(hold)
			log.Print("served revision 2")
		default:
			w.Write(signed)
			log.Print("served revision 1")
		}
	})
	mux.HandleFunc("GET /build.apk", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			http.Error(w, "unexpected credentials", 400)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		log.Print("served isolated upgrade package")
		http.ServeContent(w, r, "build.apk", now, bytes.NewReader(apk))
	})
	must(os.WriteFile(filepath.Join(*dir, "port"), []byte(u.Port()), 0600))
	<-ctx.Done()
}
