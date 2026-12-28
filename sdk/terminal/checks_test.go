package terminal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"os"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/sdk/client"
)

func TestProbeTargets(t *testing.T) {
	valid := api.DiagnosticTarget{Name: "Sample", Host: "service.fastcat.invalid", Path: "/status"}
	for _, host := range []string{"127.0.0.1", "[::1]", "localhost", "test.local", "a.example:443", "auth@sample.example", "site.example/#", "a.123", "name..test"} {
		bad := valid
		bad.Host = host
		if api.CheckTargets([]api.DiagnosticTarget{bad}) {
			t.Fatal(host)
		}
	}
	for _, path := range []string{"//example.test", "/../secret", "/check?token=1", "/check#anchor"} {
		bad := valid
		bad.Path = path
		if api.CheckTargets([]api.DiagnosticTarget{bad}) {
			t.Fatal(path)
		}
	}
	if !api.CheckTargets([]api.DiagnosticTarget{valid}) || api.CheckTargets([]api.DiagnosticTarget{valid, valid}) {
		t.Fatal("target validation")
	}
}

func TestServiceChecks(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("needs lab database")
	}
	err := experience.RunDiagnostics(t.Context(), "127.0.0.1", dsn, func(scene experience.Scene) error {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return e
		}
		cfg := scene.Config
		b, _ := json.Marshal(config{Name: "diagnostics", Base: cfg.Base, Root: cfg.DER, TestTarget: cfg.Target})
		engine, e := New(string(b), liveIdentity{key}, "")
		if e != nil {
			return e
		}
		defer engine.Close()
		credentials, _ := json.Marshal(map[string]string{"email": cfg.Email, "password": cfg.Password})
		engine.Invoke("login", string(credentials))
		var health struct {
			Items  []client.Result
			Repair bool
		}
		if raw := engine.Invoke("toolStatus", "{}"); json.Unmarshal([]byte(raw), &health) != nil || len(health.Items) != 9 || health.Items[1].Status != "ok" || health.Items[2].Status != "ok" || !health.Repair {
			t.Fatal(raw)
		}
		var layers struct{ Items []client.Result }
		if raw := engine.Invoke("lineCheck", "{\"full\":true,\"domain\":\"localhost.localdomain\"}"); json.Unmarshal([]byte(raw), &layers) != nil || len(layers.Items) < 9 {
			t.Fatal(raw)
		}
		for _, stage := range []string{"selection", "transport", "deviceProof", "quic"} {
			found := false
			for _, item := range layers.Items {
				if item.Stage == stage && item.Status == "ok" {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing stage %s: %+v", stage, layers.Items)
			}
		}
		for _, connected := range []bool{false, true} {
			if connected {
				engine.Invoke("connect", `{"mode":"probe"}`)
			}
			for _, op := range []string{"mediaCheck", "lineCheck"} {
				var report struct {
					Configured bool
					Items      []client.Result
				}
				wire := engine.Invoke(op, "")
				if json.Unmarshal([]byte(wire), &report) != nil || !report.Configured || len(report.Items) != 1 || report.Items[0].Status != "ok" || report.Items[0].Service == "" {
					t.Fatalf("%s failed: %s", op, wire)
				}
				if op == "mediaCheck" && report.Items[0].Region != "ZZ" {
					t.Fatal("region")
				}
			}
			var menu struct {
				Services []string
				Recent   []client.Result
			}
			if json.Unmarshal([]byte(engine.Invoke("mediaList", "")), &menu) != nil || len(menu.Services) != 1 || len(menu.Recent) != 1 || menu.Recent[0].Service != menu.Services[0] {
				t.Fatal("media history missing")
			}
			if engine.Invoke("mediaCheck", `{"services":["not configured"]}`) != `{"error":"invalid_input"}` {
				t.Fatal("invalid service selection accepted")
			}
			engine.lastMedia.at = time.Now().Add(-11 * time.Minute)
			menu.Recent = nil
			if json.Unmarshal([]byte(engine.Invoke("mediaList", "")), &menu) != nil || len(menu.Recent) > 0 {
				t.Fatal("expired report")
			}
			var results []client.Result
			if json.Unmarshal([]byte(engine.Invoke("diagnose", "")), &results) != nil || len(results) != 2 || results[1].Region != "ZZ" || results[1].HTTP != 204 || results[1].Service != "FastCat Lab" || results[1].Status != "ok" || results[1].Millis < 1 {
				t.Fatal(results)
			}
			if !connected && engine.active != nil {
				t.Fatal("probe changed connection")
			}
		}
		checks := engine.serviceChecks(t.Context(), api.Network{Checks: []api.DiagnosticTarget{
			{Name: "redirect", Host: "check.fastcat.invalid", Path: "/redirect"},
			{Name: "rejection", Host: "check.fastcat.invalid", Path: "/account"},
			{Name: "unavailable", Host: "other.fastcat.invalid", Path: "/"},
		}})
		if checks[0].HTTP != 302 || checks[0].Region != "" || checks[1].HTTP != 403 || checks[1].Status == "ok" || checks[2].HTTP != 0 || checks[2].Status != "unreachable" {
			t.Fatal(checks)
		}
		if s := engine.active.Stats(); s.Active != 0 || s.Acquired != s.Released {
			t.Fatal("probe not released", s)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			var used int64
			e := scene.API.DB.QueryRow(t.Context(), "SELECT used FROM accounts WHERE email=$1", cfg.Email).Scan(&used)
			if e != nil {
				return e
			}
			if used > 1024 {
				return nil
			}
			if time.Now().After(deadline) {
				t.Fatal("no usage for TLS probes", used)
			}
			time.Sleep(30 * time.Millisecond)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
