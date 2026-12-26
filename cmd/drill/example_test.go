//go:build fcplab

package main

import (
	"os"
	"path/filepath"
	"testing"

	"fastcat.local/platform/internal/cutover"
)

func TestPrivateExample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.json")
	if e := writeExample(path, 20); e != nil {
		t.Fatal(e)
	}
	if e := writeExample(path, 20); !os.IsExist(e) {
		t.Fatal("sample replaced", e)
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("public permissions")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	_, summary, e := cutover.Parse(raw)
	if e != nil || summary.Accounts != 20 || summary.Waves != 3 {
		t.Fatal("unusable sample", e)
	}
}
