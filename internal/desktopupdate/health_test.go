package desktopupdate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEarlyCrashGuard(t *testing.T) {
	a := activation{ID: id()}
	if a.begin(1) || a.begin(11) || a.begin(20) || !a.begin(31) {
		t.Fatal("incorrect threshold")
	}
	if a.begin(1000) || a.Count != 0 {
		t.Fatal("long session counted as a crash")
	}
	g := &Guard{file: filepath.Join(t.TempDir(), journalName), a: a}
	if e := writeJSON(g.file, g.a); e != nil {
		t.Fatal(e)
	}
	g.Clean()
	if readJSON(g.file, &a) != nil || a.Running || a.begin(1001) || a.Count != 0 {
		t.Fatal("clean exit counted")
	}
}
func TestExpiredLock(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lock")
	if acquire(file, id()) != nil {
		t.Fatal("lock")
	}
	old := time.Now().Add(-time.Hour)
	if os.Chtimes(file, old, old) != nil || acquire(file, id()) != nil {
		t.Fatal("stale lock")
	}
}
