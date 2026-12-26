//go:build linux && managedlab

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/sdk/client"
)

// This test binary is built specifically for tools/test-managed-linux.sh.
// It runs only inside its disposable, network-isolated container.
func requireInstallLab(t *testing.T) {
	t.Helper()
	if os.Getenv("FCP_MANAGED_LAB") != "1" {
		t.Skip("use tools/test-managed-linux.sh")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil || os.Getuid() != 0 {
		t.Fatal("expected disposable install container")
	}
}

// The minimal postgres image has no curl. Substitute only the HTTPS transport,
// pin the test endpoint and still fetch each file from the real distribution.
func TestFixtureDownload(t *testing.T) {
	requireInstallLab(t)
	raw := os.Getenv("FCP_LAB_REQUEST")
	if raw == "" {
		t.Skip("this helper is called by the installer")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/agent-dist/"+runtime.GOARCH+"/") {
		t.Fatal("invalid lab origin")
	}
	httpc := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := httpc.Get(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	filename := os.Getenv("FCP_LAB_FILE")
	if filename != filepath.Base(u.Path) || (filename != "agent" && filename != "fastcat" && filename != "agent.json") {
		t.Fatal("unexpected download")
	}
	f, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(f, resp.Body)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
}

func TestManagedInstall(t *testing.T) {
	requireInstallLab(t)
	if _, err := os.Stat("/opt/fastcat"); !os.IsNotExist(err) {
		t.Fatal("requires empty container")
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	db, clean, e := testenv.Open(ctx, "postgres://postgres@127.0.0.1/fcp_lab?sslmode=disable")
	check(e)
	defer func() { check(clean()) }()
	_, key, e := ed25519.GenerateKey(rand.Reader)
	check(e)
	ca, e := authority.New(key.Seed())
	check(e)
	_, key, e = ed25519.GenerateKey(rand.Reader)
	check(e)
	const dir = "/lab/dist"
	srv := control.Server{DB: db, Admin: testenv.Random(32), Key: key, CA: ca, Simulation: true, AgentReleases: agentReleases(dir)}
	// The fixture maps only this name to loopback. A real Agent must apply
	// its normal private-address policy and never contact that address.
	srv.Diagnostics = []api.DiagnosticTarget{{Name: "lab", Host: "check.example.test", Path: "/health"}}
	if len(srv.AgentReleases) != 2 {
		t.Fatal("invalid distribution")
	}
	check(srv.Migrate(ctx))
	mux := http.NewServeMux()
	srv.Register(mux)
	nodeDistribution(mux, dir, true)
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	const cert = "/lab/control.pem"
	check(os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0644))
	check(os.Chmod(cert, 0644))
	t.Setenv("SSL_CERT_FILE", cert)
	admin := client.Client{Base: ts.URL, Token: srv.Admin, HTTP: ts.Client()}
	post := func(path string, in, out any) { t.Helper(); check(admin.Do(ctx, "POST", "/v1/admin/"+path, in, out)) }
	var ticket api.MachineTicket
	post("machines/invite", api.MachineInput{ID: "lab-agent", Name: "Demo", Address: "linux.example.invalid"}, &ticket)
	get := func(name string) []byte {
		t.Helper()
		resp, e := ts.Client().Get(ts.URL + "/agent-dist/" + name)
		check(e)
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		check(e)
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		return b
	}
	script := get("install.sh")
	hash := sha256.Sum256(script)
	if string(get("managed/sha256")) != hex.EncodeToString(hash[:]) {
		t.Fatal("checksum mismatch")
	}
	check(os.WriteFile("/lab/start-agent", script, 0700))
	installer := "/lab/start-agent"
	// Optional previous installer is supplied only by an offline test fixture.
	const previous = "/lab/start-previous"
	_, previousErr := os.Stat(previous)
	if previousErr == nil {
		installer = previous
	}
	install := func(token string, managed bool, wantError string) {
		t.Helper()
		args := []string{installer, ts.URL}
		if managed {
			args = append(args, "managed")
		}
		cmd := exec.CommandContext(ctx, "/bin/bash", args...)
		cmd.Stdin = strings.NewReader(token + "\n")
		out, err := cmd.CombinedOutput()
		if (err == nil) != (wantError == "") || !strings.Contains(string(out), wantError) {
			t.Fatalf("installer wanted %q, got %v %s", wantError, err, strings.ReplaceAll(string(out), token, "[hidden]"))
		}
	}
	// A single-role installation uses the same Unix account as the managed
	// agent. Exercise the original menu and both retry and reinstall paths.
	var old api.Invitation
	post("enrollments", api.EnrollRequest{ID: "legacy-example", Role: "exit"}, &old)
	install(strings.Repeat("0", 48), false, "unauthorized")
	install(old.Token, false, "")
	original, e := user.Lookup("fastcat")
	check(e)
	const menu = "/usr/local/sbin/fcp-node"
	const identity = "/var/lib/fastcat/identity.json"
	before, e := os.ReadFile(identity)
	check(e)
	install(ticket.Token, true, "发现已有安装")
	var review api.LegacyRemoval
	check(admin.Do(ctx, "GET", "/v1/admin/agents/legacy-example/removal", nil, &review))
	post("agents/legacy-example/remove", api.LegacyConfirmation{ID: review.ID, Digest: review.Digest}, nil)
	uninstall := exec.CommandContext(ctx, menu, "uninstall")
	uninstall.Stdin = strings.NewReader("UNINSTALL\n")
	if out, err := uninstall.CombinedOutput(); err != nil {
		t.Fatalf("uninstall %v %s", err, out)
	}
	for _, path := range []string{menu, identity, "/opt/fastcat"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("uninstall did not archive", path)
		}
	}
	backups, e := filepath.Glob("/var/backups/fastcat-????????")
	check(e)
	if len(backups) != 1 {
		t.Fatal("missing backup")
	}
	backup := backups[0]
	if previousErr == nil {
		install(ticket.Token, true, "已有同名系统账号，请先核实")
		t.Log("PASS previous installer reproduced same-name conflict after uninstall")
		installer = "/lab/start-agent"
	}
	// None of these failed checks may consume the pending ticket or
	// touch the original identity. Simulate conflicts only inside the lab.
	check(os.Rename(backup, backup+".hidden"))
	install(ticket.Token, true, "未找到与其属主和发布公钥匹配")
	check(os.Rename(backup+".hidden", backup))
	public := backup + "/program/release.pub"
	check(os.Rename(public, public+".saved"))
	check(os.WriteFile(public, []byte("other signer\n"), 0644))
	install(ticket.Token, true, "未找到与其属主和发布公钥匹配")
	check(os.Rename(public+".saved", public))
	changeShell := func(shell string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, "usermod", "-s", shell, "fastcat").CombinedOutput(); err != nil {
			t.Fatalf("change shell %v %s", err, out)
		}
	}
	changeShell("/bin/sh")
	install(ticket.Token, true, "禁登录服务账号")
	changeShell("/usr/sbin/nologin")
	beforeUID, e := strconv.ParseUint(original.Uid, 10, 32)
	check(e)
	beforeGID, e := strconv.ParseUint(original.Gid, 10, 32)
	check(e)
	held := exec.CommandContext(ctx, "sleep", "30")
	held.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(beforeUID), Gid: uint32(beforeGID)}}
	check(held.Start())
	func() {
		defer func() { _ = held.Process.Kill(); _ = held.Wait() }()
		install(ticket.Token, true, "仍有进程运行")
	}()
	install(ticket.Token, true, "")
	after, e := os.ReadFile(identity)
	check(e)
	saved, e := os.ReadFile(backup + "/fastcat/identity.json")
	check(e)
	if !bytes.Equal(saved, before) || bytes.Equal(before, after) {
		t.Fatal("old identity modified or reused")
	}
	if info, e := os.Stat(menu); e != nil || info.Mode().Perm() != 0755 {
		t.Fatal("menu not reinstalled")
	}
	t.Log("PASS expired ticket retry, old menu uninstall, unrelated user, missing archive and mismatched release rejected; managed reinstall with fresh identity")
	// Run the installed binary as the system user created by the installer.
	u, e := user.Lookup("fastcat")
	check(e)
	if u.Uid != original.Uid || u.Gid != original.Gid {
		t.Fatal("service account replaced")
	}
	uid, e := strconv.ParseUint(u.Uid, 10, 32)
	check(e)
	gid, e := strconv.ParseUint(u.Gid, 10, 32)
	check(e)
	if uid == 0 || gid == 0 {
		t.Fatal("privileged agent")
	}
	const root = "/opt/fastcat/"
	var log bytes.Buffer
	agent := exec.CommandContext(ctx, root+"agent", "-managed", "/var/lib/fastcat")
	agent.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	agent.Stdout = &log
	agent.Stderr = &log
	check(agent.Start())
	defer func() {
		at := time.Now()
		if err := agent.Process.Signal(syscall.SIGTERM); err != nil {
			t.Errorf("lab cannot signal the non-root Agent: %v", err)
			return
		}
		e := agent.Wait()
		if time.Since(at) > 20*time.Second {
			t.Error("Agent exceeded the systemd stop grace period")
		}
		if t.Failed() || e != nil {
			t.Errorf("agent %v %s", e, log.String())
		}
	}()
	// The outer runner is a different UID. Verify signal permissions
	// separately from service shutdown so a restrictive sandbox is visible.
	check(syscall.Kill(agent.Process.Pid, 0))
	tick := func() {
		t.Helper()
		cmd := exec.CommandContext(ctx, root+"maintenance.sh")
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("maintenance %v %s", e, out)
		}
	}
	waitFor := func(what string, ready func() bool) {
		t.Helper()
		start := time.Now()
		for !ready() {
			if time.Since(start) > 24*time.Second || ctx.Err() != nil {
				t.Fatal("timeout", what)
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	tick()
	version := srv.AgentReleases[runtime.GOARCH]
	expectedBuild := fmt.Sprintf("%s+%d", version.Version, version.Build)
	waitFor("heartbeat", func() bool {
		var inventory []api.Machine
		check(admin.Do(ctx, "GET", "/v1/admin/machines", nil, &inventory))
		return len(inventory) == 1 && inventory[0].Online && inventory[0].Info.Receipt != nil && inventory[0].Info.Build == expectedBuild
	})
	// The address override is limited to this simulation fixture's private schema.
	_, e = db.Exec(ctx, "UPDATE machines SET address='127.0.0.1' WHERE id='lab-agent'")
	check(e)
	post("plans", api.Plan{ID: "demo", Name: "Demo", Devices: 1, Quota: 1 << 30}, nil)
	for n := range 2 {
		var p api.RoutePlan
		post("routes/preview", api.RouteInput{Key: fmt.Sprintf("linux-managed-test-%02d", n), Mode: "direct", Name: fmt.Sprintf("test%02d", n), Exit: ticket.ID, Rate: 10000, Plans: []string{"demo"}}, &p)
		post("routes/apply", api.RouteApproval{Input: p.Input, Digest: p.Digest}, nil)
	}
	waitFor("both QUIC listeners", func() bool {
		check(srv.ReconcileRoutes(ctx))
		var count int
		check(db.QueryRow(ctx, "SELECT count(*) FROM available_lines").Scan(&count))
		return count == 2
	})
	for n := range 2 {
		var r api.RouteReport
		post(fmt.Sprintf("routes/linux-managed-test-%02d/diagnose", n), struct{}{}, &r)
		if !r.Available || len(r.Entrances) != 1 || r.Entrances[0].State != "ok" || len(r.Entrances[0].Checks) != 4 {
			t.Fatalf("incomplete installed Agent diagnosis: %+v", r)
		}
		checks := r.Entrances[0].Checks
		for i, kind := range []string{"authorization", "transfer", "internet", "meter"} {
			state := "ok"
			if kind == "internet" {
				state = "policy"
				if checks[i].Target != srv.Diagnostics[0].Host || checks[i].Status != 0 {
					t.Fatal("unexpected HTTPS target or contact")
				}
			}
			if checks[i].Kind != kind || checks[i].State != state {
				t.Fatalf("installed Agent %s: %+v", kind, checks[i])
			}
		}
		if checks[3].Up != api.ProbeBytes || checks[3].Down != api.ProbeBytes {
			t.Fatal("bad installed Agent usage receipt")
		}
	}
	var batches int
	check(db.QueryRow(ctx, "SELECT (SELECT count(*) FROM usage_batches)+(SELECT count(*) FROM route_probe_receipts)").Scan(&batches))
	if batches != 0 {
		t.Fatal("diagnostic left billable or unconsumed usage")
	}
	var plan api.MaintenancePlan
	post("maintenance/preview", api.MaintenanceInput{Key: "linux-lab-self-test", Action: "check", Machines: []string{ticket.ID}}, &plan)
	post("maintenance/apply", api.MaintenanceApproval{Input: plan.Input, Digest: plan.Digest}, nil)
	waitFor("signed self-test receipt", func() bool {
		if _, e := os.Stat("/var/lib/fastcat/command.json"); e == nil {
			tick()
		}
		var status string
		check(db.QueryRow(ctx, "SELECT state FROM maintenance_tasks WHERE batch=$1", plan.Input.Key).Scan(&status))
		if status == "failed" {
			t.Fatal("self-test rejected")
		}
		return status == "succeeded"
	})
	t.Log("PASS isolated Linux signed install, non-root Agent, HTTPS registration, 2 live QUIC listeners, device proofs, echo, blocked private target, non-billable receipts and signed self-test")
}
