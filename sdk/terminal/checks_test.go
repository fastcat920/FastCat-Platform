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
		for _, connected := range []bool{false, true} {
			if connected {
				engine.Invoke("connect", `{"mode":"probe"}`)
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
