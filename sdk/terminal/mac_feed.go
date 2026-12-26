package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

// Sparkle verifies its own signature and Apple identity. The temporary
// appcast exposes just this already verified DMG to this host, never a
// filesystem path from a request, and never an account credential.
type localInstaller struct {
	http    *http.Server
	payload *os.File
	expire  *time.Timer
}

func (s *localInstaller) close() { _ = s.http.Close(); _ = s.payload.Close() }
func (m *Engine) stopLocalInstaller() {
	if s := m.macFeed; s != nil {
		s.expire.Stop()
		s.close()
		m.macFeed = nil
	}
}
func (m *Engine) installerFeed(ctx context.Context, op string, b json.RawMessage) (any, error) {
	if m.options.Desk || m.updateTarget().Platform != "macos" {
		return nil, invalid
	}
	m.stopLocalInstaller()
	if op == "updateFeedClose" {
		return map[string]bool{"closed": true}, nil
	}
	result, e := m.upgrade(ctx, "updateReady", b)
	if e != nil {
		return nil, e
	}
	u := m.targetUpdate(m.feed.Last)
	if u == nil || u.Installation != "verified" || u.Proof == nil || u.Artifact.Format != "dmg" {
		return nil, invalid
	}
	s, urls, e := openLocalInstaller(result.(staging.Progress).Path, *u)
	if e != nil {
		return nil, invalid
	}
	m.macFeed = s
	return urls, nil
}
func openLocalInstaller(path string, u remote.Update) (*localInstaller, map[string]string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != u.Artifact.Size {
		f.Close()
		return nil, nil, invalid
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		f.Close()
		return nil, nil, e
	}
	var b [32]byte
	_, _ = rand.Read(b[:])
	dir := "/" + hex.EncodeToString(b[:]) + "/"
	host := l.Addr().String()
	base := "http://" + host
	file := dir + "FastCat.dmg"
	xml := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?><rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel><title>FastCat</title><sparkle:bundleIdentifier>com.fastcat.platform.mac</sparkle:bundleIdentifier><item><title>FastCat %s</title><sparkle:version>%d</sparkle:version><sparkle:shortVersionString>%s</sparkle:shortVersionString><enclosure url="%s" length="%d" type="application/octet-stream" sparkle:edSignature="%s"/></item></channel></rss>`, u.Version, u.Build, u.Version, base+file, st.Size(), u.Proof.Sparkle)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != host || r.URL.RawQuery != "" || r.Method != "GET" && r.Method != "HEAD" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case dir + "feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			fmt.Fprint(w, xml)
		case file:
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "FastCat.dmg", st.ModTime(), io.NewSectionReader(f, 0, st.Size()))
		default:
			http.NotFound(w, r)
		}
	})
	s := &localInstaller{http: &http.Server{Handler: h, ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 15 * time.Second, WriteTimeout: 10 * time.Minute, MaxHeaderBytes: 8192}, payload: f}
	s.expire = time.AfterFunc(12*time.Minute, s.close)
	go func() { _ = s.http.Serve(l) }()
	return s, map[string]string{"feed": base + dir + "feed.xml", "file": base + file}, nil
}
