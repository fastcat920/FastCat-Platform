package control

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type mockDriveTransport struct{ failure int }

func (m mockDriveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if m.failure != 0 {
		return &http.Response{StatusCode: m.failure, Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}, nil
	}
	if r.URL.Path == "/drive/v3/about" && r.Header.Get("Authorization") == "Bearer lab-access" {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"user":{"emailAddress":"backup@example.invalid"}}`))}, nil
	}
	if r.URL.String() != "https://oauth2.googleapis.com/token" || r.Method != "POST" {
		return nil, bad
	}
	if r.FormValue("code") != "testcode" && r.FormValue("refresh_token") != "lab-token" {
		return nil, bad
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"refresh_token":"lab-token","access_token":"lab-access"}`))}, nil
}
func TestVaultCloudCycle(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated PostgreSQL required")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if pool.Config().ConnConfig.Database != "fcp_lab" || pool.Config().ConnConfig.Host != "127.0.0.1" {
		t.Fatal("local lab only")
	}
	schema := "vault_" + id()
	if _, e = pool.Exec(ctx, "CREATE SCHEMA "+schema+";SET search_path TO "+schema+";"+vaultSchema+driveSchema+jobSchema); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := Server{DB: db, Key: ed25519.NewKeyFromSeed(make([]byte, 32))}
	prev := http.DefaultTransport
	http.DefaultTransport = mockDriveTransport{}
	defer func() { http.DefaultTransport = prev }()
	base := "https://panel.invalid"
	t.Setenv("FCP_DRIVE_ID", "test")
	t.Setenv("FCP_DRIVE_SECRET", "lab")
	t.Setenv("FCP_DRIVE_REDIRECT", base+"/v1/backup/google/callback")
	rec := httptest.NewRecorder()
	q := &request{Context: ctx, r: httptest.NewRequest("POST", base+"/v1/admin/backups/google", nil), w: rec}
	if d, err := s.driveSettings(ctx); err != nil || d.ID != "test" {
		t.Fatal("environment fallback failed", err)
	}
	q.raw = []byte(`{"id":"panel","secret":"private-value"}`)
	if _, err := s.saveDrive(q); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := db.QueryRow(ctx, "SELECT secret FROM drive_credentials").Scan(&sealed); err != nil || strings.Contains(string(sealed), "private-value") {
		t.Fatal("credential storage", err)
	}
	link, e := s.startDrive(q)
	if e != nil {
		t.Fatal(e)
	}
	auth, _ := url.Parse(link.(map[string]string)["url"])
	if auth.Query().Get("client_id") != "panel" || strings.Contains(auth.String(), "private-value") {
		t.Fatal("unexpected authorization URL")
	}
	req := httptest.NewRequest("GET", os.Getenv("FCP_DRIVE_REDIRECT")+"?code=testcode&state="+auth.Query().Get("state"), nil)
	attempt := func(code int) {
		w := httptest.NewRecorder()
		s.driveCallback(w, req)
		if w.Code != code {
			t.Fatalf("callback %d, want %d", w.Code, code)
		}
	}
	attempt(400)
	req.AddCookie(rec.Result().Cookies()[0])
	attempt(303)
	if result, err := s.testDrive(q); err != nil || result.(map[string]string)["email"] != "backup@example.invalid" {
		t.Fatal("connection check", err, result)
	}
	for _, tc := range []struct {
		httpCode int
		state    string
		expired  bool
	}{{503, "failed", false}, {400, "expired", true}, {0, "ok", false}} {
		http.DefaultTransport = mockDriveTransport{failure: tc.httpCode}
		result, err := s.testDrive(q)
		var expired bool
		if err != nil || result.(map[string]string)["status"] != tc.state || db.QueryRow(ctx, "SELECT expired FROM drive_link").Scan(&expired) != nil || expired != tc.expired {
			t.Fatal(tc, result, err)
		}
	}
	if _, err := s.saveDrive(q); err == nil {
		t.Fatal("replaced linked credentials")
	}
	attempt(400)
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FCP_BACKUP_DIR", dir)
	t.Setenv("FCP_BACKUP_REMOTES", "archive")
	t.Setenv("FCP_RCLONE_CONFIG", dir+"/config")
	priv, _ := age.GenerateX25519Identity()
	t.Setenv("FCP_BACKUP_RECIPIENT", priv.Recipient().String())
	if e = os.WriteFile(dir+"/rclone", []byte(`#!/bin/sh
set -eu
root=$(dirname "$0")
if [ "$1" = about ];then
 grep -q lab-token "$RCLONE_CONFIG"
 echo 'token = {"access_token":"lab-access"}' > "$RCLONE_CONFIG"
 exit 0
fi
if [ "$RCLONE_CONFIG" = /dev/null ];then
 test "$RCLONE_CONFIG_VAULT_SCOPE" = drive.file
 echo "$RCLONE_CONFIG_VAULT_TOKEN" | grep -q lab-access
 file="$root/drive"
else
 file="$root/other"
fi
case "$7" in
copyto) cp "$8" "$file"; echo copied >> "$file.log";;
cat) cat "$file";;
deletefile) rm "$file";;
*) exit 1;;
esac
`), 0700); e != nil {
		t.Fatal(e)
	}
	if _, err := db.Exec(ctx, "DELETE FROM drive_link; DELETE FROM drive_credentials"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FCP_DRIVE_ID", "")
	t.Setenv("FCP_DRIVE_REDIRECT", "")
	blob, _ := json.Marshal(map[string]string{"token": `{"refresh_token":"lab-token"}`})
	q.raw, _ = json.Marshal(map[string]string{"authorization": base64.RawStdEncoding.EncodeToString(blob)})
	if res, err := s.bindLocalDrive(q); err != nil || res.(map[string]string)["status"] != "ok" {
		t.Fatal(res, err)
	}
	if _, err := s.bindLocalDrive(q); err == nil {
		t.Fatal("silent replacement")
	}
	if res, err := s.testDrive(q); err != nil || res.(map[string]string)["status"] != "ok" {
		t.Fatal(res, err)
	}
	if _, err := localRefresh("https://example.org/oauth"); err == nil {
		t.Fatal("URL accepted")
	}
	command := func(body string) error { q.raw = []byte(body); _, err := s.vaultCommand(q); return err }
	if e = command(`{"action":"save","version":1,"config":{"enabled":true,"at":"03:00","keep":1,"days":1,"targets":["drive","remote:archive"]}}`); e != nil {
		t.Fatal(e)
	}
	if e = command(`{"action":"run","version":2}`); e != nil {
		t.Fatal(e)
	}
	if command(`{"action":"run","version":2}`) == nil {
		t.Fatal("duplicate accepted")
	}
	if e = s.vaultTick(ctx); e != nil {
		t.Fatal(e)
	}
	var key string
	if e = db.QueryRow(ctx, "SELECT id FROM backups WHERE status='done' AND jsonb_array_length(completed)=2").Scan(&key); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, `UPDATE backups SET completed='["drive"]',status='failed'`); e != nil {
		t.Fatal(e)
	}
	if e = command(`{"action":"retry","id":"` + key + `"}`); e != nil {
		t.Fatal(e)
	}
	if e = s.vaultTick(ctx); e != nil {
		t.Fatal(e)
	}
	calls, _ := os.ReadFile(dir + "/drive.log")
	if string(calls) != "copied\n" {
		t.Fatal("successful target uploaded twice")
	}
	if _, e = db.Exec(ctx, "UPDATE backups SET created=$1", time.Now().Unix()-172800); e != nil {
		t.Fatal(e)
	}
	if e = command(`{"action":"run","version":2}`); e != nil {
		t.Fatal(e)
	}
	if e = s.vaultTick(ctx); e != nil {
		t.Fatal(e)
	}
	var pruned bool
	if e = db.QueryRow(ctx, "SELECT NOT local AND completed='[]' FROM backups WHERE id=$1", key).Scan(&pruned); e != nil || !pruned {
		t.Fatal("retention", e)
	}

	// A lost remote must not evict the last fully verified backup.
	t.Setenv("FCP_BACKUP_REMOTES", "")
	for i := 0; i < 2; i++ {
		if _, e = db.Exec(ctx, "UPDATE backups SET created=created-60"); e != nil {
			t.Fatal(e)
		}
		if e = command(`{"action":"run","version":2}`); e != nil {
			t.Fatal(e)
		}
		if e = s.vaultTick(ctx); e == nil {
			t.Fatal("lost remote was not reported")
		}
	}
	var healthy, retry int
	if e = db.QueryRow(ctx, "SELECT count(*) filter(where status='done'),count(*) filter(where status='failed') FROM backups WHERE local").Scan(&healthy, &retry); e != nil || healthy != 1 || retry != 1 {
		t.Fatalf("backup retention %d/%d: %v", healthy, retry, e)
	}
}
