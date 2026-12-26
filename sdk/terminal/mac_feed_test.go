package terminal

import (
	"bytes"
	"fastcat.local/platform/sdk/remote"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsolatedSparkleFeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payload")
	payload := []byte("isolated dmg for test")
	if e := os.WriteFile(path, payload, 0600); e != nil {
		t.Fatal(e)
	}
	s, urls, e := openLocalInstaller(path, remote.Update{Version: "1.2.3", Build: 23, Artifact: remote.Artifact{Size: int64(len(payload))}, Proof: &remote.DesktopProof{Sparkle: "example"}})
	if e != nil {
		t.Fatal(e)
	}
	m := &Engine{macFeed: s}
	defer m.stopLocalInstaller()
	fetch := func(url string, code int) []byte {
		resp, e := http.Get(url)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != code {
			t.Fatal(resp.StatusCode)
		}
		b, _ := io.ReadAll(resp.Body)
		return b
	}
	feed := string(fetch(urls["feed"], 200))
	if !strings.Contains(feed, urls["file"]) || !strings.Contains(feed, "<sparkle:version>23</sparkle:version>") || strings.Contains(feed, path) {
		t.Fatal(feed)
	}
	if !bytes.Equal(fetch(urls["file"], 200), payload) {
		t.Fatal("different file")
	}
	fetch(urls["feed"]+"?query", 404)
	fetch(strings.Replace(urls["file"], "FastCat.dmg", "other", 1), 404)
	m.stopLocalInstaller()
	if r, e := http.Get(urls["file"]); e == nil {
		r.Body.Close()
		t.Fatal("feed still listening")
	}
}
