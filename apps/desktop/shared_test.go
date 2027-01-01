//go:build fcplab

package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/sdk/client"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
)

// This exercises the Windows host controller. It is not a Win32 window test.
// The normal Keychain/DPAPI adapters never receive synthetic lab credentials.
func TestSharedDesktop(t *testing.T) {
	root := os.Getenv("FCP_LAB_DIR")
	profile := os.Getenv("FCP_DESKTOP_TMP")
	mode := os.Getenv("FCP_EXERCISE")
	if profile == "" || root == "" {
		t.Skip("run tools/test-config-change.sh")
	}
	if mode != "fresh" && mode != "resume" {
		t.Fatal("unknown step")
	}
	get := func(name string) []byte {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(root, name+".json"))
		must(t, e)
		return b
	}
	build, e := strconv.ParseInt(os.Getenv("FCP_BUILD"), 10, 64)
	must(t, e)
	a := &app{settings: get("client"), lab: true, dir: profile, vault: labVault(filepath.Join(profile, "lab-session.json")), target: remote.Host("windows", "0.1.0", build)}
	must(t, a.setup())
	defer a.close()
	step := func(op string, fields map[string]string) {
		t.Helper()
		p, err := a.handle(event{action: op, fields: fields})
		if err != nil || p.err {
			t.Fatalf("desktop %s failed: %v", op, err)
		}
	}
	name, latency := "public", "number"
	if mode == "fresh" {
		if a.status.Logged {
			t.Fatal("unexpected existing device")
		}
		step("signup", map[string]string{"agree": "yes", "email": nonce() + "@example.invalid", "password": nonce()})
		step("profile", nil)
		step("avatar", nil)
		sample, err := base64.StdEncoding.DecodeString(testPhoto)
		must(t, err)
		file := filepath.Join(t.TempDir(), "sample.png")
		must(t, os.WriteFile(file, sample, 0600))
		step("save-avatar", map[string]string{"file": file})
		step("store", nil)
		step("purchase:pair", nil)
		step("checkout", nil)
		var orders []api.Order
		must(t, a.call("orders", nil, &orders))
		if len(orders) != 1 {
			t.Fatal("checkout")
		}
		step("receipt:"+orders[0].ID, nil)
		step("receiptPay", nil)
	} else {
		name, latency = "candidate", "icon"
		if !a.status.Logged || a.status.Remote.Source != "cache" || a.cache != string(get("public")) {
			t.Fatal("failed to relaunch with revision 1 and original session")
		}
	}
	// Exercise the ordinary first overview before any manual check.
	step("home", nil)
	if a.cache != string(get(name)) {
		t.Fatal("automatic refresh did not persist the new revision")
	}
	must(t, a.statusOnly())
	if a.cache != string(get(name)) || a.status.Remote.Features.Latency != latency || a.status.Remote.Platform != "windows" {
		t.Fatal("unexpected revision")
	}
	if len(a.thumbnail()) == 0 || len(a.overview.Devices) != 1 || a.overview.Account.Plan != "pair" {
		t.Fatal("device or purchase lost")
	}
	step("lines", nil)
	for a.latency.Running {
		time.Sleep(20 * time.Millisecond)
		step("@latency", nil)
	}
	if len(a.overview.Network.Lines) == 0 {
		t.Fatal("missing routes")
	}
	label := a.delayLabel(a.overview.Network.Lines[0].ID)
	if latency == "icon" && label != "⚡" || latency == "number" && !strings.HasSuffix(label, " ms") {
		t.Fatal("missing route latency")
	}
	var results []client.Result
	must(t, a.call("diagnose", nil, &results))
	var checked bool
	for _, r := range results {
		checked = checked || r.HTTP == 204 && r.Region == "ZZ"
	}
	if !checked {
		t.Fatal("missing HTTPS check")
	}
	step("home", nil)
	step("connect", nil)
	if a.status.Proxy == "" || a.status.System {
		t.Fatal("proxy")
	}
	step("disconnect", nil)
	step("check", nil)
	b, e := os.ReadFile(filepath.Join(profile, "remote.json"))
	must(t, e)
	if !bytes.Equal(b, get(name)) {
		t.Fatal("incorrect cached bytes")
	}
	summary := "PASS windows controller " + mode + " paid=1 devices=1 oss=" + a.status.Remote.Digest
	must(t, os.WriteFile(filepath.Join(profile, mode+".txt"), []byte(summary+"\n"), 0600))
	t.Log(summary)
}
