package maintenance

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/install"
	"fastcat.local/platform/internal/release"
)

func TestWorkerSignedRollout(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	reg, authority, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	pub, signer, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	manifest := func(build int64, data string) release.Manifest {
		m, e := release.Sign(signer, release.Metadata{Version: "1.0.0", Build: build, Component: "agent", OS: runtime.GOOS, Arch: runtime.GOARCH}, strings.NewReader(data))
		must(e)
		return m
	}
	current, update := manifest(1, "old"), manifest(2, "new")
	pin := api.CommandPin{Host: "server-1", Key: reg}
	pinData, e := json.Marshal(pin)
	must(e)
	must(os.WriteFile(filepath.Join(dir, "control.json"), pinData, 0600))
	setup := install.Installer{Dir: dir, Key: pub, Restart: func() error { return nil }}
	must(setup.Apply(current, strings.NewReader("old")))
	// No external request. The release and task keys must both verify.
	serve := func(m release.Manifest, data string) *http.Client {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/agent-dist/" + runtime.GOARCH + "/agent.json":
				_ = json.NewEncoder(w).Encode(m)
			case "/agent-dist/" + runtime.GOARCH + "/agent":
				_, _ = fmt.Fprint(w, data)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)
		must(os.WriteFile(filepath.Join(dir, "download"), []byte(server.URL+"/agent-dist/"+runtime.GOARCH), 0600))
		return server.Client()
	}
	checks, restarts := 0, 0
	failNext := false
	w := Worker{Dir: dir, Key: pub, Health: func() error { checks++; return nil }, Restart: func() error {
		restarts++
		if failNext {
			failNext = false
			return fmt.Errorf("self-test")
		}
		return nil
	}}
	read := func() api.AgentReceipt {
		t.Helper()
		var r api.AgentReceipt
		raw, e := os.ReadFile(filepath.Join(dir, "maintenance.json"))
		must(e)
		must(json.Unmarshal(raw, &r))
		if !ValidReceipt(r) {
			t.Fatalf("invalid receipt %+v", r)
		}
		return r
	}
	must(w.Process(ctx, nil))
	first := read()
	if first.Current != Tag(current) || first.Highest != 1 || first.Previous != "" {
		t.Fatal(first)
	}
	command := func(seq int64, action string, to release.Manifest) api.AgentCommand {
		now := time.Now().Unix()
		c := api.AgentCommand{ID: fmt.Sprintf("%048x", seq), Seq: seq, Host: pin.Host, Issued: now, Expires: now + 120, Action: action, From: read().Current, To: Tag(to)}
		if action == "upgrade" {
			c.SHA = to.SHA
		}
		return c
	}
	encode := func(c api.AgentCommand) []byte { raw, e := json.Marshal(Sign(authority, c)); must(e); return raw }
	reject := func(raw []byte) {
		t.Helper()
		if err := w.Process(ctx, raw); !errors.Is(err, release.ErrInvalid) {
			t.Fatalf("invalid input accepted: %v", err)
		}
	}
	for _, modify := range []func(*api.AgentCommand){
		func(c *api.AgentCommand) { c.Host = "server-2" },
		func(c *api.AgentCommand) { c.Issued -= 180; c.Expires -= 180 },
		func(c *api.AgentCommand) { c.Action = "unknown" },
		func(c *api.AgentCommand) { c.Expires++ },
	} {
		c := command(1, "check", current)
		modify(&c)
		reject(encode(c))
	}
	reject([]byte(strings.Replace(string(encode(command(1, "restart", current))), "restart", "check", 1)))
	reject(append(encode(command(1, "check", current)), []byte("{}")...))
	reject(make([]byte, 4097))
	if read() != first || checks+restarts > 0 {
		t.Fatal("invalid request modified installation")
	}
	check := encode(command(1, "check", current))
	must(w.Process(ctx, check))
	must(w.Process(ctx, check))
	if checks != 1 || read().State != "succeeded" {
		t.Fatal("duplicate self-test")
	}
	restart := encode(command(2, "restart", current))
	must(w.Process(ctx, restart))
	must(w.Process(ctx, restart))
	if restarts != 1 {
		t.Fatal("duplicate restart")
	}
	reject(check)
	w.HTTP = serve(update, "bad")
	must(w.Process(ctx, encode(command(3, "upgrade", update))))
	if r := read(); r.Reason != "verification" || r.Current != Tag(current) || restarts != 1 {
		t.Fatal("bad payload", r)
	}
	w.HTTP = serve(update, "new")
	badDigest := command(4, "upgrade", update)
	badDigest.SHA = strings.Repeat("a", 64)
	must(w.Process(ctx, encode(badDigest)))
	if r := read(); r.Reason != "verification" || r.Current != Tag(current) || restarts != 1 {
		t.Fatal("manifest changed", r)
	}
	failNext = true
	must(w.Process(ctx, encode(command(5, "upgrade", update))))
	if r := read(); r.Reason != "restored" || r.Current != Tag(current) || restarts != 3 {
		t.Fatal("automatic rollback", r)
	}
	must(w.Process(ctx, encode(command(6, "upgrade", update))))
	if r := read(); r.State != "succeeded" || r.Current != Tag(update) || r.Previous != Tag(current) || r.Highest != 2 {
		t.Fatal("upgrade", r)
	}
	must(w.Process(ctx, encode(command(7, "rollback", current))))
	if r := read(); r.State != "succeeded" || r.Current != Tag(current) || r.Previous != Tag(update) || r.Highest != 2 {
		t.Fatal("rollback", r)
	}
	must(w.Process(ctx, encode(command(8, "upgrade", update))))
	if r := read(); r.Reason != "version_changed" || r.Current != Tag(current) {
		t.Fatal("reused build", r)
	}
	interrupted := read()
	interrupted.State = "running"
	interrupted.Reason = ""
	must(writeReceipt(dir, interrupted))
	must(w.Process(ctx, nil))
	if r := read(); r.Reason != "interrupted" || r.State != "failed" {
		t.Fatal("interrupted", r)
	}
}
