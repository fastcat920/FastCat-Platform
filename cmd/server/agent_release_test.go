package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fastcat.local/platform/internal/release"
)

func TestManagedDistribution(t *testing.T) {
	dir := t.TempDir()
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	put := func(file string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("release.pub", []byte(hex.EncodeToString(key)))
	script := "# fastcat-managed-install-v1\n" + "echo '" + hex.EncodeToString(key) + "' >release.pub\n"
	for _, arch := range []string{"amd64", "arm64"} {
		if e := os.Mkdir(filepath.Join(dir, arch), 0700); e != nil {
			t.Fatal(e)
		}
		bin := "agent-" + arch
		m, e := release.Sign(signer, release.Metadata{Component: "agent", OS: "linux", Arch: arch, Build: 1, Version: "1.0.0"}, strings.NewReader(bin))
		if e != nil {
			t.Fatal(e)
		}
		encoded, e := json.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		put(arch+"/agent", []byte(bin))
		put(arch+"/agent.json", encoded)
		cli := []byte("installer-" + arch)
		put(arch+"/fastcat", cli)
		script += fmt.Sprintf("arch=%s; expected=%x;;\n", arch, sha256.Sum256(cli))
	}
	put("install.sh", []byte("old"))
	if len(agentReleases(dir)) != 0 {
		t.Fatal("old installer accepted")
	}
	assertServed := func(ready bool) {
		t.Helper()
		mux := http.NewServeMux()
		nodeDistribution(mux, dir, ready)
		for _, path := range []string{"sha256", "managed/sha256"} {
			r := httptest.NewRecorder()
			mux.ServeHTTP(r, httptest.NewRequest("GET", "/agent-dist/"+path, nil))
			if path == "managed/sha256" && !ready {
				if r.Code != 404 {
					t.Fatal("legacy installer eligible")
				}
				continue
			}
			if r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" || len(r.Body.String()) != 64 {
				t.Fatal("missing immutable checksum")
			}
		}
	}
	assertServed(false)
	put("install.sh", []byte(script))
	if len(agentReleases(dir)) != 2 {
		t.Fatal("signed versions not detected")
	}
	assertServed(true)
	put("amd64/fastcat", []byte("other"))
	if len(agentReleases(dir)) != 0 {
		t.Fatal("wrong CLI accepted")
	}
	put("amd64/fastcat", []byte("installer-amd64"))
	put("arm64/agent", []byte("corrupt"))
	if len(agentReleases(dir)) != 0 {
		t.Fatal("bad Agent release accepted")
	}
}
