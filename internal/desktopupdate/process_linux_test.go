package desktopupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fastcat.local/platform/sdk/remote"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The disposable fixture implements only the AppImage ELF marker and
// receipt protocol. The real helper, parent pipe, swaps and launches run
// inside a networkless tmpfs as a non-root user.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Getenv("FCP_FIXTURE_PUBLIC") != "" {
		remote.DesktopKey = os.Getenv("FCP_FIXTURE_PUBLIC")
		arg := os.Args[1]
		if arg == Helper {
			if RunHelper(remote.Host("linux", "1.0.0", 1)) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
		current, _ := os.Executable()
		key, ok := strings.CutPrefix(arg, receipt)
		if ok && txPattern.MatchString(key) {
			if os.Getenv("FCP_FIXTURE_FAIL") == "yes" {
				os.Exit(12)
			}
			(&Receipt{dir: jobDir(current, key)}).Healthy()
			os.Exit(0)
		}
		if key, ok = strings.CutPrefix(arg, reverted); ok && txPattern.MatchString(key) {
			_ = os.WriteFile(filepath.Join(jobDir(current, key), "rollback"), []byte("ok"), 0600)
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}
func TestUpdateProcess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("non-root only")
	}
	for _, mode := range []string{"no", "yes", "abort"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			exe, _ := os.Executable()
			old := filepath.Join(root, "FastCat.AppImage")
			src := filepath.Join(root, "payload")
			prior, e := duplicate(exe, old)
			if e != nil {
				t.Fatal(e)
			}
			data, e := os.ReadFile(exe)
			if e != nil {
				t.Fatal(e)
			}
			copy(data[8:11], []byte("AI\x02"))
			if err := os.WriteFile(src, data, 0700); err != nil {
				t.Fatal(err)
			}
			sum, _ := digest(src)
			host := remote.Host("linux", "1.0.0", 1)
			pub, priv, _ := ed25519.GenerateKey(rand.Reader)
			t.Setenv("FCP_FIXTURE_PUBLIC", base64.StdEncoding.EncodeToString(pub))
			t.Setenv("FCP_FIXTURE_FAIL", mode)
			update := remote.Update{Installation: "verified", Version: "1.0.1", Build: 2, Desktop: &remote.DesktopPolicy{Mode: "normal", AutoInstall: true, ReminderHours: 24}, Artifact: remote.Artifact{Format: "appimage", Arch: host.Arch, URL: "https://downloads.example.invalid/FastCat.AppImage", Size: int64(len(data)), SHA256: sum}}
			proof, e := (remote.DesktopProof{MinimumUpdater: 1}).Sign(priv, "linux", update)
			if e != nil {
				t.Fatal(e)
			}
			update.Proof = &proof
			p, e := buildJob(host, update, old, exe, src)
			if e != nil {
				t.Fatal(e)
			}
			h, e := p.Arm()
			if e != nil {
				t.Fatal(e)
			}
			if mode == "abort" {
				h.Abort()
				if v, _ := digest(old); v != prior {
					t.Fatal("aborted handoff changed binary")
				}
				return
			}
			h.Commit()
			mark := "healthy"
			expected := sum
			if mode == "yes" {
				mark = "rollback"
				expected = prior
			}
			limit := time.Now().Add(20 * time.Second)
			for !exists(filepath.Join(p.dir, mark)) || exists(filepath.Join(root, ".fastcat-update.lock")) {
				if time.Now().After(limit) {
					t.Fatal("missing result", mark)
				}
				time.Sleep(40 * time.Millisecond)
			}
			if actual, e := digest(old); e != nil || actual != expected {
				t.Fatal("unexpected installed file", e)
			}
		})
	}
}
