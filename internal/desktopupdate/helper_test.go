package desktopupdate

import (
	"errors"
	"fastcat.local/platform/sdk/remote"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) (string, *Pending) {
	t.Helper()
	root := t.TempDir()
	current := filepath.Join(root, "FastCat.AppImage")
	key := id()
	dir := jobDir(current, key)
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	p := &Pending{dir: dir, manifest: manifest{ID: key, Name: filepath.Base(current), Update: remote.Update{Installation: "verified", Artifact: remote.Artifact{Format: "appimage"}}}}
	if err := os.WriteFile(current, []byte("previous build"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, p.filename()), []byte("next build"), 0700); err != nil {
		t.Fatal(err)
	}
	p.Prior, _ = duplicate(current, filepath.Join(dir, "previous"))
	p.Update.Artifact.SHA256, _ = digest(filepath.Join(dir, p.filename()))
	return current, p
}
func TestInstallAndRollback(t *testing.T) {
	for _, ok := range []bool{true, false} {
		current, p := fixture(t)
		calls := 0
		err := p.apply(current, func(name, arg, checkpoint string) bool {
			calls++
			if name != current {
				t.Fatal("path")
			}
			if calls == 1 && (arg != receipt+p.ID || checkpoint == "") {
				t.Fatal("handoff")
			}
			if calls == 2 && (arg != reverted+p.ID || checkpoint != "") {
				t.Fatal("rollback")
			}
			return ok
		})
		if ok && err != nil || !ok && !errors.Is(err, ErrLaunch) {
			t.Fatal(err)
		}
		actual, e := digest(current)
		if e != nil || ok && (actual != p.Update.Artifact.SHA256 || calls != 1) || !ok && (actual != p.Prior || calls != 2) {
			t.Fatal("incorrect binary after health check", calls, e)
		}
	}
}
func TestTamperAndPaths(t *testing.T) {
	current, p := fixture(t)
	if err := os.WriteFile(filepath.Join(p.dir, p.filename()), []byte("tampered file"), 0700); err != nil {
		t.Fatal(err)
	}
	if p.apply(current, func(string, string, string) bool { t.Fatal("ran modified file"); return false }) != ErrInvalid {
		t.Fatal("tamper")
	}
	if sha, _ := digest(current); sha != p.Prior {
		t.Fatal("current changed")
	}
	for _, name := range []string{"../../FastCat.AppImage", "other.exe", "cmd.exe", "FastCat.AppImage/../../AppImage", strings.Repeat("z", 900)} {
		if allowedName(name, "linux") || allowedName(name, "windows") {
			t.Fatal(name)
		}
	}
	if ReadReceipt(remote.Target{}, []string{receipt + "../../etc"}) != nil {
		t.Fatal("path in receipt")
	}
	lock := filepath.Join(t.TempDir(), "lock")
	if acquire(lock, id()) != nil || acquire(lock, id()) != ErrBusy {
		t.Fatal("concurrent update")
	}
}
