package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/internal/release"
	"os"
	"path/filepath"
	"strings"
)

func agentReleases(dir string) map[string]release.Manifest {
	contents := map[string]release.Manifest{}
	if dir == "" {
		return contents
	}
	raw, err := os.ReadFile(filepath.Join(dir, "release.pub"))
	if err != nil {
		return contents
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return contents
	}
	script, err := os.ReadFile(filepath.Join(dir, "install.sh"))
	if err != nil || !strings.Contains(string(script), "# fastcat-managed-install-v1\n") || !strings.Contains(string(script), "echo '"+hex.EncodeToString(key)+"' >release.pub") {
		return nil
	}
	for _, arch := range []string{"amd64", "arm64"} {
		cli, e := os.ReadFile(filepath.Join(dir, arch, "fastcat"))
		expected := sha256.Sum256(cli)
		if e != nil || len(cli) == 0 || !strings.Contains(string(script), "arch="+arch+"; expected="+hex.EncodeToString(expected[:])+";;") {
			continue
		}
		var m release.Manifest
		raw, e := os.ReadFile(filepath.Join(dir, arch, "agent.json"))
		if e != nil || json.Unmarshal(raw, &m) != nil || m.Verify(key) != nil || m.Component != "agent" || m.OS != "linux" || m.Arch != arch {
			continue
		}
		file, e := os.Open(filepath.Join(dir, arch, "agent"))
		if e != nil {
			continue
		}
		e = m.Check(file)
		file.Close()
		if e == nil {
			contents[arch] = m
		}
	}
	if len(contents) != 2 || contents["amd64"].Build != contents["arm64"].Build || contents["amd64"].Version != contents["arm64"].Version {
		return nil
	}
	return contents
}
