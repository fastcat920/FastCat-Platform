package sysproxy

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

type desktop struct {
	current state
	fail    int
	count   int
}

func (*desktop) primary() (string, error) { return "test", nil }
func (d *desktop) read(scope string) (state, error) {
	if scope != "test" {
		return nil, ErrConflict
	}
	return maps.Clone(d.current), nil
}
func (d *desktop) change(scope string, a, b state) error {
	if !maps.Equal(d.current, a) {
		return ErrConflict
	}
	d.current = maps.Clone(b)
	d.count++
	if d.count == d.fail {
		return ErrUnavailable
	}
	return nil
}
func (*desktop) sequence(s state, n int) ([]state, error) {
	if s["on"] != "0" || len(s) != 2 {
		return nil, ErrConflict
	}
	return sequence(s, state{"on": "1", "server": "127.0.0.1:" + strconv.Itoa(n)}, "server", "on"), nil
}
func TestProxyLease(t *testing.T) {
	before := state{"on": "0", "server": "disabled.example:6543"}
	d := &desktop{current: maps.Clone(before)}
	file := filepath.Join(t.TempDir(), "lease")
	a, b := &Lease{path: file, os: d}, &Lease{path: file, os: d}
	const local = "127.0.0.1:41415"
	for _, addr := range []string{"127.0.0.1:443", "192.0.2.1:8888", ":8888", "localhost:8888"} {
		if a.Start(addr) == nil {
			t.Fatal("unsafe address", addr)
		}
	}
	if e := a.Start(local); e != nil {
		t.Fatal(e)
	}
	if d.current["server"] != local || d.current["on"] != "1" || b.Recover() == nil || b.Start(local) == nil {
		t.Fatal("missing ownership")
	}
	if fi, e := os.Stat(file); e != nil || fi.Mode().Perm()&0077 != 0 {
		t.Fatal("public journal")
	}
	if a.Restore() != nil || !maps.Equal(d.current, before) {
		t.Fatal("restore")
	}
	for i := 1; i <= 2; i++ {
		d.count = 0
		d.fail = i
		if a.Start(local) == nil || !maps.Equal(d.current, before) {
			t.Fatal("partial", i, d.current)
		}
	}
	d.fail = 0
	if e := a.Start(local); e != nil {
		t.Fatal(e)
	}
	a.release() // OS releases the lock when an application crashes.
	if b.Recover() != nil || !maps.Equal(d.current, before) {
		t.Fatal("recovery")
	}
	if e := b.Start(local); e != nil {
		t.Fatal(e)
	}
	d.current["server"] = "user-change.example:6789"
	if !errors.Is(b.Restore(), ErrConflict) || d.current["server"] != "user-change.example:6789" {
		t.Fatal("overwrote user edits")
	}
	if !errors.Is(a.Start(local), ErrConflict) {
		t.Fatal("overwrote active proxy")
	}
}
