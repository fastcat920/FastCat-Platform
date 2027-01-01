//go:build web

package control_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"fastcat.local/platform/api"
	webui "fastcat.local/platform/apps/web"
)

func TestFCBoardWebMemberUpgrade(t *testing.T) {
	if os.Getenv("FCP_MIGRATION_BROWSER") != "1" {
		t.Skip("run with disposable browser and web build")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	f := migrationFixture(t)
	x, _ := communitySnapshot(t)
	x.Rights.Members[0].Expires = nil
	x.Rights.Members[0].Devices = 0
	x.Users[0].Algo = "sha256"
	x.Users[0].Hash = api.Hash([]byte("old-demo"))
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	mux := http.NewServeMux()
	f.svc.Register(mux)
	webui.Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	data, e := json.Marshal([]string{x.Users[0].Email, "old-demo", legacyGift})
	must(t, e)
	cmd := exec.CommandContext(ctx, "node", "test/fcboard-migration.mjs", srv.URL)
	cmd.Dir = "../../apps/web"
	cmd.Stdin = bytes.NewReader(data)
	b, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("web flow %v: %s", e, b)
	}
	countFC(t, f, "SELECT count(*) FROM accounts WHERE balance=1500 AND NOT rekey", 1)
	countFC(t, f, "SELECT count(*) FROM money_ledger WHERE event='gift'", 1)
	countFC(t, f, "SELECT count(*) FROM active_devices", 0)
}
