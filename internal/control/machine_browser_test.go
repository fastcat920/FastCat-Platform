//go:build web

package control_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/install"
	"fastcat.local/platform/internal/maintenance"
	"fastcat.local/platform/internal/release"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	webui "fastcat.local/platform/apps/web"
)

func TestServerManagementBrowser(t *testing.T) {
	runMachineBrowser(t, "test/server-management.mjs")
}

func TestMachineBrowser(t *testing.T) {
	runMachineBrowser(t, "test/machines.mjs", "测试直连")
}

func TestChainBrowser(t *testing.T) {
	runMachineBrowser(t, "test/chain.mjs", "测试直连", "测试链路")
}

func runMachineBrowser(t *testing.T, script string, lines ...string) {
	if os.Getenv("FCP_MACHINE_BROWSER") != "1" {
		t.Skip("run tools/test-machines.sh")
	}
	old := service.Version
	service.Version = "1.0.0+1"
	defer func() { service.Version = old }()
	f, hosts := routeFixture(t, "exit-1", "front-1", "relay-1", "outlet-1")
	// This fixture runs all logical machines in one network namespace.
	// Report the default UDP listener held by exit-1 on front-1 as well,
	// including after repeated heartbeats on macOS without /proc/net.
	_, err := f.db.Exec(t.Context(), `CREATE FUNCTION fixture_front_ports() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
	  NEW.info := jsonb_set(NEW.info,'{ports}',coalesce(NEW.info->'ports','[]'::jsonb)||'["udp/30501"]'::jsonb);
	  RETURN NEW;
	END $$;
	CREATE TRIGGER fixture_shared_listener BEFORE UPDATE OF info ON machines
	FOR EACH ROW WHEN (NEW.id='front-1') EXECUTE FUNCTION fixture_front_ports();
	UPDATE machines SET info=info WHERE id='front-1'`)
	must(t, err)
	if len(lines) == 0 {
		// Fixed counters make cross-group totals testable on a host without Linux /proc.
		_, err = f.db.Exec(t.Context(), `CREATE FUNCTION fleet_sample() RETURNS trigger LANGUAGE plpgsql AS $$
    BEGIN
      NEW.info := NEW.info || CASE NEW.id
      WHEN 'front-1' THEN '{"cpu":28,"ram":61,"disk":42,"rx":12500000,"tx":25000000,"connections":129,"uptime":91860}'::jsonb
      WHEN 'exit-1' THEN '{"cpu":85,"ram":53,"disk":36,"rx":3750000,"tx":5000000,"connections":48}'::jsonb
      WHEN 'relay-1' THEN '{"cpu":58,"ram":95,"disk":40,"rx":1250000,"tx":2500000,"connections":24}'::jsonb
      ELSE '{"cpu":11,"ram":27,"disk":52,"rx":0,"tx":0,"connections":0}'::jsonb END;
      RETURN NEW;
    END $$;
    CREATE TRIGGER fleet_sample BEFORE UPDATE OF info ON machines FOR EACH ROW EXECUTE FUNCTION fleet_sample();`)
		must(t, err)
		f.staffAccount(t, "consoleops", "ops")
	} else {
		// Route creation now requires permission groups and new routes start disabled.
		must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/access-groups", map[string]any{"name": "测试权限组", "lines": []string{}, "plans": []string{"test"}}, nil))
		must(t, f.admin.Do(t.Context(), "POST", "/v1/admin/staff", api.StaffWrite{Email: "consoleops@example.invalid", Name: "consoleops", Password: "Dedicated-test-only-consoleops", Roles: []string{"ops", "operator"}}, nil))
	}
	mux := f.server.Config.Handler.(*http.ServeMux)
	webui.Register(mux)
	user := f.device(t)
	_, loginErr := user.Login(t.Context(), mail, pass, "ui-check")
	must(t, loginErr)
	target, _ := echo(t)
	live := &client.Connection{API: user, Timeout: 3 * time.Second}
	defer live.Close()
	// Only this test fixture has a trigger. It carries no secrets or telemetry
	// to the browser. Route test values come from real Agent reports.
	var start sync.Once
	mux.HandleFunc("POST /_fixture/entry", func(w http.ResponseWriter, r *http.Request) {
		start.Do(func() {
			if err := f.db.QueryRow(r.Context(), "SELECT id FROM lines WHERE name='测试直连'").Scan(&live.Line); err != nil {
				t.Errorf("fixture line: %v", err)
				return
			}
			stream, err := live.Open(r.Context(), "tcp", target)
			if err != nil {
				t.Errorf("fixture connection: %v", err)
				return
			}
			defer stream.Close()
			stream.SetDeadline(time.Now().Add(4 * time.Second))
			payload := bytes.Repeat([]byte("data"), 128)
			if _, err = stream.Write(payload); err != nil {
				t.Errorf("fixture write: %v", err)
				return
			}
			reply := make([]byte, len(payload))
			if _, err = io.ReadFull(stream, reply); err != nil || !bytes.Equal(payload, reply) {
				t.Errorf("fixture echo: %v", err)
			}
		})
		w.WriteHeader(http.StatusNoContent)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	wg.Go(func() { f.svc.RunRoutes(ctx) })
	for _, m := range hosts {
		work := testWorker(t, m)
		wg.Go(func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := work(ctx); err != nil && ctx.Err() == nil {
						t.Errorf("worker: %v", err)
					}
					if e := m.Sync(ctx); e != nil && ctx.Err() == nil {
						t.Logf("heartbeat: %v", e)
					}
				}
			}
		})
	}
	cmd := exec.CommandContext(ctx, "node", script, f.server.URL)
	// Only a public certificate request is passed to the local test browser.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	must(t, err)
	cmd.Env = append(os.Environ(), "FCP_TEST_CSR="+base64.StdEncoding.EncodeToString(csr))
	cmd.Dir = "../../apps/web"
	out, e := cmd.CombinedOutput()
	t.Logf("%s", out)
	if e != nil {
		var state string
		if err := f.db.QueryRow(t.Context(), `SELECT json_agg(row(j.plan->'input'->>'name',j.state,j.reason,ms.host_id,ms.port,a.reason))::text FROM route_jobs j LEFT JOIN machine_services ms ON ms.job=j.id LEFT JOIN agent_status a ON a.agent_id=ms.agent_id WHERE j.state IN ('failed','pending')`).Scan(&state); err == nil {
			t.Logf("test deployment details %s", state)
		}
	}
	must(t, e)
	for _, label := range lines {
		var id string
		must(t, f.db.QueryRow(ctx, "SELECT id FROM lines WHERE name=$1", label).Scan(&id))
		echoLine(t, user, id)
	}
}

// Exercise real signed handoffs. Only the platform-specific systemd actions
// are replaced. No interaction with the workstation's services or release keys.
func testWorker(t *testing.T, m *service.Machine) func(context.Context) error {
	dir := t.TempDir()
	m.MaintenanceDir = dir
	data, err := json.Marshal(api.CommandPin{Host: m.Host.Remote.Agent, Key: m.Host.Public})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "control.json"), data, 0600))
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	signed, err := release.Sign(private, release.Metadata{Version: "1.0.0", Build: 1, OS: runtime.GOOS, Arch: runtime.GOARCH, Component: "agent"}, strings.NewReader("test-agent"))
	must(t, err)
	restart := func() error { return nil }
	inst := install.Installer{Dir: dir, Key: public, Restart: restart}
	must(t, inst.Apply(signed, strings.NewReader("test-agent")))
	w := maintenance.Worker{Dir: dir, Key: public, Restart: restart, Health: func() error { return nil }}
	must(t, w.Process(t.Context(), nil))
	must(t, m.Sync(t.Context()))
	return func(ctx context.Context) error {
		raw, err := os.ReadFile(filepath.Join(m.Host.StateDir, "command.json"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		return w.Process(ctx, raw)
	}
}
