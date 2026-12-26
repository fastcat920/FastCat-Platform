package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"fastcat.local/platform/sdk/remote"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrepareAndRenew(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	now := time.Now()
	if initialize(dir, "fastcat-demo", "http://unsafe.invalid", now) == nil {
		t.Fatal("invalid URL")
	}
	if err := initialize(dir, "fastcat-demo", "https://files.example.invalid/fastcat.json", now); err != nil {
		t.Fatal(err)
	}
	if initialize(dir, "fastcat-demo", "https://files.example.invalid/fastcat.json", now) == nil {
		t.Fatal("overwrote trust root")
	}
	var b publicFile
	var d remote.Document
	if load(filepath.Join(dir, "bootstrap.json"), &b) != nil || load(filepath.Join(dir, "document.json"), &d) != nil || d.Validate() != nil {
		t.Fatal("invalid template")
	}
	file := filepath.Join(dir, "seed.b64")
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(file)
	if st.Mode().Perm()&077 != 0 {
		t.Fatal("private seed permissions")
	}
	key, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if e != nil {
		t.Fatal(e)
	}
	if e = load("../../deploy/oss/document.example.json", &d); e != nil || len(d.Releases) != 7 {
		t.Fatal("example", e)
	}
	d.Issued = now.Unix()
	d.Expires = now.Add(24 * time.Hour).Unix()
	signed, e := remote.Sign(d, ed25519.NewKeyFromSeed(key))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.OSS.Verify(signed, now); e != nil {
		t.Fatal(e)
	}
	next := now.Add(48 * time.Hour)
	if _, e = b.OSS.Verify(signed, next); e == nil {
		t.Fatal("expired content accepted")
	}
	draft, e := nextDraft(b.OSS, signed, next)
	if e != nil || !draft.Fresh(next) || draft.Revision != d.Revision+1 {
		t.Fatal(e)
	}
	signed[37] ^= 1
	if _, e = nextDraft(b.OSS, signed, next); e == nil {
		t.Fatal("invalid base")
	}
}
