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
	f := migrationFixture(t)
	f.svc.FCBoard.GatewayKey = secureRandom(40)
	ctx := t.Context()
	data, e := exec.Command("python3", "-B", "-c", `import sys,json
sys.path.insert(0,'../../tests/migration')
from test_handoff import rehearsal
x=rehearsal()
x['controls']=x.pop('handoff')['control']
from test_upload import dumps
print(json.dumps(dumps(x)))`).Output()
	must(t, e)
	var files []string
	must(t, json.Unmarshal(data, &files))
	upload := func() string {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		hashes := ""
		for i, key := range []string{"panel", "devices", "extra"} {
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
		}
		must(t, json.NewDecoder(res.Body).Decode(&v))
		if v.ID == "" || v.Report.Users != 1 {
			t.Fatalf("preview failed %d %s %v %v", res.StatusCode, v.Blocked, v.Report.Issues, v.Missing)
		}
		return v.ID
	}
	for i, action := range []string{"rollback", "commit"} {
		id := upload()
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
