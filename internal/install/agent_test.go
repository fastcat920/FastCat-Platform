package install

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fastcat.local/platform/internal/release"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpgradeAndRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("installer targets Unix Agent hosts")
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	root := t.TempDir()
	active := func() string { b, _ := os.ReadFile(filepath.Join(root, "agent")); return string(b) }
	i := Installer{Dir: root, Key: pub, Restart: func() error {
		if active() == "broken" {
			return errors.New("not ready")
		}
		return nil
	}}
	mk := func(build int64, content string) release.Manifest {
		m, e := release.Sign(priv, release.Metadata{Component: "agent", Version: "1.0.0", OS: runtime.GOOS, Arch: runtime.GOARCH, Build: build}, strings.NewReader(content))
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	apply := func(n int64, v string) error { return i.Apply(mk(n, v), strings.NewReader(v)) }
	if e := apply(1, "one"); e != nil {
		t.Fatal(e)
	}
	if e := apply(2, "broken"); !errors.Is(e, ErrRollback) || active() != "one" {
		t.Fatal(active(), e)
	}
	if e := apply(3, "three"); e != nil || active() != "three" {
		t.Fatal(e)
	}
	m := mk(4, "valid")
	if e := i.Apply(m, strings.NewReader("other")); !errors.Is(e, release.ErrInvalid) {
		t.Fatal(e)
	}
	m.Build = 5
	if e := i.Apply(m, strings.NewReader("valid")); !errors.Is(e, release.ErrInvalid) {
		t.Fatal(e)
	}
	if e := i.Rollback(); e != nil || active() != "one" {
		t.Fatal(e)
	}
	if apply(2, "old") == nil || active() != "one" {
		t.Fatal("silent downgrade")
	}
	if e := i.Rollback(); e != nil || active() != "three" {
		t.Fatal(e)
	}
	// Simulate a partial switch to a different, correctly signed binary.
	activePath := filepath.Join(root, "agent")
	replace := func(m release.Manifest) {
		t.Helper()
		if e := os.Remove(activePath); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(filepath.Join("releases", m.SHA), activePath); e != nil {
			t.Fatal(e)
		}
	}
	replace(mk(1, "one"))
	if _, e := i.Status(); !errors.Is(e, release.ErrInvalid) {
		t.Fatal("accepted a different active binary", e)
	}
	if apply(4, "four") == nil {
		t.Fatal("updated an inconsistent installation")
	}
	replace(mk(3, "three"))
	if _, e := i.Status(); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(i.path(mk(1, "one")), []byte("corrupt"), 0700); e != nil {
		t.Fatal(e)
	}
	if i.Rollback() == nil || active() != "three" {
		t.Fatal("unverified rollback")
	}
}
