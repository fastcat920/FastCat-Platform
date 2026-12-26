package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fastcat.local/platform/sdk/remote"
)

func TestDetachedProof(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "signer.key")
	var output bytes.Buffer
	if e := run([]string{"-generate", key}, nil, &output); e != nil {
		t.Fatal(e)
	}
	if e := run([]string{"-generate", key}, nil, &output); e == nil {
		t.Fatal("overwrote key")
	}
	public := strings.TrimSpace(output.String())
	t.Setenv("FCP_UPDATE_PUBLIC_KEY", public)
	seed, e := os.Open(key)
	if e != nil {
		t.Fatal(e)
	}
	defer seed.Close()
	file := filepath.Join(dir, "release")
	if e = os.WriteFile(file, []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = run([]string{"-file", file, "-format", "appimage", "-arch", "arm64", "-platform", "linux", "-version", "1.2.3", "-build", "16"}, seed, io.Discard); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(file + ".fcp.json")
	if e != nil {
		t.Fatal(e)
	}
	var p remote.DesktopProof
	if e = json.Unmarshal(raw, &p); e != nil {
		t.Fatal(e)
	}
	a := remote.Artifact{Arch: "arm64", Size: 4, Format: "appimage", URL: "https://example.org/test", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("data")))}
	u := remote.Update{Version: "1.2.3", Build: 16, Artifact: a, Proof: &p, Desktop: &remote.DesktopPolicy{AutoInstall: true}}
	target := remote.Target{Platform: "linux", Arch: "arm64", Version: "1.2.2", Build: 15}
	if e = u.VerifyDesktop(public, target); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*remote.Update){func(x *remote.Update) { x.Build++ }, func(x *remote.Update) { x.Version = "3.1.1" }, func(x *remote.Update) { x.Artifact.Size++ }, func(x *remote.Update) { x.Artifact.SHA256 = strings.Repeat("c", 64) }, func(x *remote.Update) { x.Artifact.Format = "rpm" }, func(x *remote.Update) { x.Artifact.Arch = "x64" }, func(x *remote.Update) { x.Proof = nil }} {
		v := u
		change(&v)
		if v.VerifyDesktop(public, target) == nil {
			t.Fatal("accepted changed identity")
		}
	}
}
