package staging

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/sdk/remote"
)

var payload = bytes.Repeat([]byte("abc123"), 8192)

func artifact(base string) remote.Update {
	return remote.Update{Build: 38, Version: "1.0.1", Artifact: remote.Artifact{Arch: "arm64", SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), Format: "apk", Size: int64(len(payload)), URL: base + "/object"}}
}
func TestTransfers(t *testing.T) {
	for _, mode := range []string{"full", "partial", "ignored", "range", "stale", "badresume", "network", "corrupt", "size", "short", "redirect", "http", "encoded", "certificate"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			const offset = 281
			prior := map[string]bool{"partial": true, "ignored": true, "range": true, "stale": true, "badresume": true}[mode]
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-FCP-Proof") != "" || r.Header.Get("Accept-Encoding") != "identity" || r.URL.Path != "/object" || r.Method != "GET" {
					t.Error("unexpected request")
				}
				expected := ""
				if n == 1 && prior || mode == "network" && n == 2 {
					expected = "bytes=281-"
				}
				if r.Header.Get("Range") != expected {
					t.Errorf("range %q, want %q", r.Header.Get("Range"), expected)
				}
				if expected != "" && mode != "ignored" {
					if mode == "range" {
						w.WriteHeader(416)
						return
					}
					if mode != "badresume" {
						w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(payload)-1, len(payload)))
					}
					w.WriteHeader(206)
					w.Write(payload[offset:])
					return
				}
				switch mode {
				case "network":
					w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
					w.Write(payload[:offset])
					return
				case "corrupt":
					w.Write(bytes.Repeat([]byte{'x'}, len(payload)))
					return
				case "size":
					w.(http.Flusher).Flush()
					w.Write(payload)
					w.Write([]byte{1})
					return
				case "short":
					w.Write(payload[:10])
					return
				case "redirect":
					http.Redirect(w, r, "/redirect", 302)
					return
				case "http":
					w.WriteHeader(403)
					return
				case "encoded":
					w.Header().Set("Content-Encoding", "gzip")
				}
				w.Write(payload)
			}))
			defer srv.Close()
			dir := t.TempDir()
			u := artifact(srv.URL)
			name, _ := Name(u)
			part := filepath.Join(dir, name) + ".part"
			if prior {
				prefix := payload[:offset]
				if mode == "stale" {
					prefix = bytes.Repeat([]byte{0}, offset)
				}
				if err := os.WriteFile(part, prefix, 0600); err != nil {
					t.Fatal(err)
				}
			}
			tr := srv.Client().Transport
			if mode == "certificate" {
				tr = &http.Transport{}
			}
			p, e := Fetch(t.Context(), dir, u, tr, nil)
			bad := map[string]Failure{"redirect": {"http", 302}, "http": {"http", 403}, "size": Size, "short": Size, "corrupt": Digest, "encoded": Size, "certificate": {"certificate", 0}}
			if want, ok := bad[mode]; ok {
				if p != "" || e != want {
					t.Fatalf("%s result %q %v", mode, p, e)
				}
				if _, e = os.Stat(filepath.Join(dir, name)); !os.IsNotExist(e) {
					t.Error("untrusted file published")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			want := int32(1)
			if mode == "network" || mode == "badresume" || mode == "range" || mode == "stale" {
				want = 2
			}
			b, e := os.ReadFile(p)
			if e != nil || !bytes.Equal(b, payload) || hits.Load() != want {
				t.Fatalf("unexpected delivery, hits=%d", hits.Load())
			}
			if _, e = Fetch(t.Context(), dir, u, tr, nil); e != nil || hits.Load() != want {
				t.Fatal("cache hit refetched")
			}
			if e = os.WriteFile(p, make([]byte, len(payload)), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = Check(t.Context(), dir, u); e != Digest {
				t.Fatal("tampered file passed reopening check")
			}
		})
	}
}

func TestCancelAndIsolate(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload[:301])
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	u := artifact(srv.URL)
	dir := t.TempDir()
	tx := Start(dir, u, srv.Client().Transport)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		tx.Stop()
		t.Fatal("start timeout")
	}
	tx.Stop()
	if !tx.Matches(&u) || tx.Snapshot().State != "cancelled" {
		t.Fatal("cancel or identity")
	}
	u.Artifact.URL = srv.URL + "/other"
	if tx.Matches(&u) {
		t.Error("stale download")
	}
	for _, extension := range []string{"apk.part", "../apk", "appstore", "apk/x", "tar.gz"} {
		u.Artifact.Format = extension
		if _, e := Name(u); e == nil {
			t.Errorf("permitted %s", extension)
		}
	}
	u = artifact("http://localhost")
	if _, e := Fetch(context.Background(), dir, u, nil, nil); e == nil {
		t.Fatal("cleartext accepted")
	}
	u = artifact(srv.URL)
	u.Artifact.SHA256 = strings.Repeat("x", 64)
	if _, e := Name(u); e == nil {
		t.Error("bad filename")
	}
}

func TestCleanupAbandonedTransfers(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".partial-212", ".partial-old", ".partial-202"} {
		p := filepath.Join(dir, name)
		if e := os.WriteFile(p, []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
		past := time.Now().Add(-48 * time.Hour)
		if name != ".partial-202" {
			if e := os.Chtimes(p, past, past); e != nil {
				t.Fatal(e)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = Fetch(ctx, dir, artifact("https://example.invalid"), nil, nil)
	if _, e := os.Stat(filepath.Join(dir, ".partial-212")); !os.IsNotExist(e) {
		t.Fatalf("abandoned file %v", e)
	}
	for _, n := range []string{".partial-202", ".partial-old"} {
		if _, e := os.Stat(filepath.Join(dir, n)); e != nil {
			t.Fatal(e)
		}
	}
}
