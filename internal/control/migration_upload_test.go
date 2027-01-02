package control_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"golang.org/x/crypto/bcrypt"
	"mime/multipart"
	"net/http"
	"os/exec"
	"testing"
)

func TestFCBoardHandoffUploadedDatabases(t *testing.T) {
	for _, mode := range []string{"legacy", "data", "panel", "downgrade"} {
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
	hash, err := bcrypt.GenerateFromPassword([]byte("source-password"), bcrypt.MinCost)
	must(t, err)
	if mode == "panel" || mode == "downgrade" {
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/accounts", api.NewAccount{Email: "user@example.invalid", Password: pass, Plan: "test", Expires: 2000000000}, nil))
		_, err = f.db.Exec(ctx, `INSERT INTO staff(id,email,name,role,secret,account_id) SELECT 'before',email,'before','manager',secret,id FROM accounts WHERE email='user@example.invalid';
 INSERT INTO staff_sessions(digest,staff_id,public_key,expires) VALUES('before','before','x',2000000000)`)
		must(t, err)
	}
	serialState := func() string {
		var state string
		must(t, f.db.QueryRow(ctx, `SELECT concat_ws('/',a.last_value,a.is_called,n.last_value,n.is_called,
			g.last_value,g.is_called,o.last_value,o.is_called)
			FROM accounts_member_no_seq a,announcement_numbers n,guide_numbers g,order_numbers_number_seq o`).Scan(&state))
		return state
	}
	before := serialState()
	checkPreview := func() {
		t.Helper()
		if after := serialState(); after != before {
			t.Fatalf("preview changed public sequences %s -> %s", before, after)
		}
	}
	data, e := exec.Command("python3", "-B", "-c", `import sys,json
sys.path.insert(0,'../../tests/migration')
from test_handoff import rehearsal
x=rehearsal()
if sys.argv[1]=='data': x['v2_user'][0].update(is_staff=1,password=sys.argv[2])
if sys.argv[1]=='panel': x['v2_user'][0].update(is_admin=1,password=sys.argv[2],avatar_path='a'*32+'.webp')
x['controls']=x.pop('handoff')['control']
if sys.argv[1]!='legacy':
    x['v2_balance_ledger'][0].update(balance_before=None,balance_after=None)
    x['v2_commission_ledger'].append(dict(x['v2_balance_ledger'][0],id=203,user_id=99999,source_key='archived:203',amount=500))
from test_upload import dumps
print(json.dumps(dumps(x)))`, mode, string(hash)).Output()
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
		if mode == "panel" {
			image, e := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4TBgAAAAv/8A/AAdQwELUv/8BAEX6/58i+p/6338=")
			must(t, e)
			var avatars bytes.Buffer
			writer := zip.NewWriter(&avatars)
			dst, e := writer.Create("avatars/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.webp")
			must(t, e)
			_, e = dst.Write(image)
			must(t, e)
			must(t, writer.Close())
			part, e := w.CreateFormFile("avatars", "avatars.zip")
			must(t, e)
			_, e = part.Write(avatars.Bytes())
			must(t, e)
			hashes += api.Hash(avatars.Bytes())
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
			if mode == "panel" && (review["avatars"] != "1" || review["max_member_id"] != "1") {
				t.Fatal("missing avatar count or user number", review)
			}
			if review["balance"] != "1500" || review["dg_devices"] != map[bool]string{true: "0", false: "1"}[mode == "panel"] || v.ID != "" {
				t.Fatal("initial inventory", review, v.Blocked)
			}
			return ""
		}
		if mode == "downgrade" {
			if v.ID != "" || len(v.Report.Issues) != 1 || v.Report.Issues[0].Code != "no_login_manager" {
				t.Fatal(v.Blocked, v.Report.Issues)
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
		checkPreview()
		if mode == "downgrade" {
			countFC(t, f, "SELECT count(*) FROM staff_sessions WHERE digest='before'", 1)
			return
		}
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
		checkPreview()
		must(t, f.admin.Do(ctx, "POST", "/v1/admin/migration/"+action, payload, nil))
		countFC(t, f, "SELECT count(*) FROM fcboard_import", int64(i))
		if i == 0 {
			checkPreview()
		} else {
			countFC(t, f, "SELECT count(*) FROM accounts a JOIN fcboard_users u ON a.id=u.account_id WHERE a.member_no=u.legacy_id", 1)
			countFC(t, f, "SELECT count(*) FROM order_numbers n JOIN fcboard_orders o USING(order_id) WHERE n.number<>o.legacy_id", 0)
			countFC(t, f, "SELECT count(*) FROM accounts_member_no_seq WHERE NOT is_called AND last_value=(SELECT max(member_no)+1 FROM accounts)", 1)
		}
		if mode == "data" {
			countFC(t, f, "SELECT count(*) FROM staff JOIN fcboard_users USING(account_id) WHERE enabled AND employee AND role='support'", int64(i))
		}
		if mode == "panel" {
			countFC(t, f, "SELECT count(*) FROM staff_sessions WHERE digest='before'", int64(1-i))
			countFC(t, f, "SELECT count(*) FROM staff WHERE enabled AND id='before'", int64(1-i))
			countFC(t, f, "SELECT count(*) FROM staff JOIN fcboard_users USING(account_id) WHERE enabled AND role='manager' AND email='user@example.invalid'", int64(i))
			if i == 1 {
				countFC(t, f, "SELECT count(*) FROM accounts WHERE member_no=1 AND email='user@example.invalid' AND substr(avatar,1,2)=decode('ffd8','hex')", 1)
				var actual []byte
				must(t, f.db.QueryRow(ctx, "SELECT secret FROM staff WHERE enabled AND role='manager'").Scan(&actual))
				must(t, bcrypt.CompareHashAndPassword(actual, []byte("source-password")))
			}
		}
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
