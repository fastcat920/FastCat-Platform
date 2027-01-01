package control_test

import (
	"bytes"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"mime/multipart"
	"net/http"
	"os/exec"
	"testing"
)

func TestFCBoardHandoffUploadedDatabases(t *testing.T) {
	for _, mode := range []string{"legacy", "data", "panel"} {
		t.Run(mode, func(t *testing.T) { testUploaded(t, mode) })
	}
}
func testUploaded(t *testing.T, mode string) {
	f := migrationFixtureMode(t, mode != "legacy")
	if mode == "legacy" {
		f.svc.FCBoard.GatewayKey = secureRandom(40)
	}
	if mode != "legacy" {
		var status struct {
			Enabled bool
			Only    bool `json:"data_only"`
		}
		must(t, f.admin.Do(t.Context(), "GET", "/v1/admin/migration/status", nil, &status))
		if !status.Enabled || !status.Only {
			t.Fatal("data import not enabled")
		}
	}
	ctx := t.Context()
	data, e := exec.Command("python3", "-B", "-c", `import sys,json
sys.path.insert(0,'../../tests/migration')
from test_handoff import rehearsal
x=rehearsal()
x['controls']=x.pop('handoff')['control']
if sys.argv[1]!='legacy':
    x['v2_balance_ledger'][0].update(balance_before=None,balance_after=None)
    x['v2_commission_ledger'].append(dict(x['v2_balance_ledger'][0],id=203,user_id=99999,source_key='archived:203',amount=500))
from test_upload import dumps
print(json.dumps(dumps(x)))`, mode).Output()
	must(t, e)
	var files []string
	must(t, json.Unmarshal(data, &files))
	var review map[string]string
	upload := func(initial bool) string {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		hashes := ""
		for i, key := range []string{"panel", "devices", "extra"} {
			if initial && i == 2 || mode == "panel" && i == 1 {
				hashes += api.Hash(nil)
				continue
			}
			part, e := w.CreateFormFile(key, key+".json")
			must(t, e)
			_, e = part.Write([]byte(files[i]))
			must(t, e)
			hashes += api.Hash([]byte(files[i]))
		}
		must(t, w.Close())
		req, e := http.NewRequestWithContext(ctx, "POST", f.server.URL+"/v1/admin/migration/preview", &b)
		must(t, e)
		req.Header.Set("Authorization", "Bearer "+f.svc.Admin)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("X-FCP-Files", hashes)
		res, e := f.server.Client().Do(req)
		must(t, e)
		defer res.Body.Close()
		var v struct {
			ID      string
			Blocked string
			Report  control.FCBoardReport
			Missing []string
			Review  map[string]string
		}
		must(t, json.NewDecoder(res.Body).Decode(&v))
		if initial {
			review = v.Review
			if review["balance"] != "1500" || review["dg_devices"] != map[bool]string{true: "0", false: "1"}[mode == "panel"] || v.ID != "" {
				t.Fatal("initial inventory", review, v.Blocked)
			}
			return ""
		}
		if v.ID == "" || v.Report.Users != 1 {
			t.Fatalf("preview failed %d %s %v %v", res.StatusCode, v.Blocked, v.Report.Issues, v.Missing)
		}
		return v.ID
	}
	original := files[2]
	for i, action := range []string{"rollback", "commit"} {
		if i == 1 || mode != "legacy" {
			upload(true)
			var extra struct{ Captured int64 }
			must(t, json.Unmarshal([]byte(original), &extra))
			confirmation, err := json.Marshal(map[string]any{"review": map[string]any{
				"captured": extra.Captured, "reset": 1, "rate": 10, "all_orders": true, "counts": review,
				"frozen": true, "settled": true, "no_replay": true, "checked": true,
			}})
			must(t, err)
			files[2] = string(confirmation)
		}
		id := upload(false)
		payload := map[string]string{"id": id}
		countFC(t, f, "SELECT count(*) FROM fcboard_import", 0)
		if f.admin.Do(ctx, "POST", "/v1/admin/migration/commit", payload, nil) == nil {
			t.Fatal("commit before stage")
		}
		var staged map[string]any
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/migration/stage", payload, &staged))
		if staged["checks"] == nil {
			t.Fatal("no readback", staged["blocked"])
		}
		countFC(t, f, "SELECT count(*) FROM fcboard_import", 0)
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/migration/"+action, payload, nil))
		countFC(t, f, "SELECT count(*) FROM fcboard_import", int64(i))
		if mode != "legacy" {
			countFC(t, f, "SELECT count(*) FROM fcboard_ledger_archive", int64(i*2))
			countFC(t, f, "SELECT count(*) FROM fcboard_postings", 0)
			countFC(t, f, "SELECT count(*) FROM accounts WHERE balance=1500 AND commission=200", int64(i))
			countFC(t, f, "SELECT count(*) FROM fcboard_nodes", 0)
			countFC(t, f, "SELECT count(*) FROM fcboard_sessions", 0)
			countFC(t, f, "SELECT count(*) FROM fcboard_users WHERE subscription_digest IS NOT NULL", 0)
		}
		var status struct {
			History []any `json:"history"`
			Events  []any `json:"events"`
		}
		must(t, f.admin.Do(ctx, "GET", "/v1/admin/migration/status", nil, &status))
		if len(status.History) != i || len(status.Events) < 2 {
			t.Fatal("missing migration history")
		}
	}
}
