package control_test

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/client"
	"golang.org/x/crypto/bcrypt"
)

func migrationFixture(t *testing.T) *fixture {
	t.Helper()
	return migrationFixtureMode(t, false)
}
func migrationFixtureMode(t *testing.T, only bool) *fixture {
	t.Helper()
	f := newFixture(t, time.Minute)
	if only {
		f.svc.EnableDataImport()
	} else {
		f.svc.FCBoard = &control.FCBoardBridge{Key: secureRandom(32), Until: time.Now().Add(7 * 24 * time.Hour).Unix()}
	}
	must(t, f.svc.Migrate(t.Context()))
	must(t, f.svc.Migrate(t.Context()))
	mux := http.NewServeMux()
	f.svc.Register(mux)
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	f.server = srv
	f.admin.Base = srv.URL
	f.admin.HTTP = srv.Client()
	return f
}
func migratedUser(n int64) control.FCBoardUser {
	return control.FCBoardUser{ID: n, Email: fmt.Sprintf("Member%d@example.invalid", n), UUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", n), Created: 1699000000}
}
func snapshot(t *testing.T) control.FCBoardSnapshot {
	t.Helper()
	u := migratedUser(123)
	hash, e := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	must(t, e)
	u.Hash = strings.Replace(string(hash), "$2a$", "$2y$", 1)
	return control.FCBoardSnapshot{Version: 1, Source: "old", Captured: time.Now().Unix(), Users: []control.FCBoardUser{u}}
}
func countFC(t *testing.T, f *fixture, sql string, expected int64, params ...any) {
	t.Helper()
	var n int64
	must(t, f.db.QueryRow(t.Context(), sql, params...).Scan(&n))
	if expected != n {
		t.Fatalf("%s expected %d got %d", sql, expected, n)
	}
}

func TestFCBoardSnapshotIdentity(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	x := snapshot(t)
	x.Users[0].Admin = true
	u := migratedUser(124)
	u.Banned = true
	u.Hash = x.Users[0].Hash
	x.Users = append(x.Users, u)
	deleted := migratedUser(125)
	deleted.Deleted = x.Captured - 1
	deleted.Email = ""
	x.Users = append(x.Users, deleted, migratedUser(126))
	r, e := f.svc.ImportFCBoard(ctx, &x, false)
	must(t, e)
	if r.Users != 4 || r.Deleted != 1 || r.Suspended != 2 || r.Recover != 1 || r.Operators != 1 {
		t.Fatal(r)
	}
	countFC(t, f, "select count(*) from fcboard_users", 0)
	countFC(t, f, "select count(*) from accounts", 1)
	_, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	r, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if !r.Replay || r.Users != 4 {
		t.Fatal(r)
	}
	countFC(t, f, "SELECT count(*) FROM accounts", 5)
	countFC(t, f, "SELECT count(*) FROM staff JOIN fcboard_users USING(account_id)", 0)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE deleted_at>0 AND suspended AND email LIKE '%@migration.invalid'", 1)
	c := f.device(t)
	_, e = c.Login(ctx, u.Email, pass, "test")
	if e == nil {
		t.Fatal("banned")
	}
	_, e = c.Login(ctx, x.Users[0].Email, pass, "test")
	must(t, e)
	countFC(t, f, "SELECT count(*) FROM accounts WHERE email='member123@example.invalid' AND NOT rekey AND registered_at=1699000000", 1)
	x.Users[0].Email = "other@example.invalid"
	if _, e = f.svc.ImportFCBoard(ctx, &x, true); !errors.Is(e, control.ErrFCBoardConflict) {
		t.Fatal(e)
	}
	x.Source = "second"
	x.Users[0].Email = mail
	r, e = f.svc.ImportFCBoard(ctx, &x, true)
	if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) == 0 {
		t.Fatal(r, e)
	}
	countFC(t, f, "SELECT count(*) FROM fcboard_import", 1)
}

func TestFCBoardCollisionAndFormat(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	for _, kind := range []string{"email", "uuid", "id", "session"} {
		x := snapshot(t)
		u := migratedUser(124)
		switch kind {
		case "email":
			u.Email = strings.ToUpper(x.Users[0].Email)
		case "uuid":
			u.UUID = x.Users[0].UUID
		case "id":
			u.ID = x.Users[0].ID
		case "session":
			for _, n := range []int64{123, 124} {
				x.Sessions = append(x.Sessions, control.FCBoardSession{User: n, Digest: api.Hash([]byte("internal")), Expires: x.Captured + 60})
			}
		}
		x.Users = append(x.Users, u)
		r, e := f.svc.ImportFCBoard(ctx, &x, true)
		if !errors.Is(e, control.ErrFCBoardConflict) || len(r.Issues) != 1 {
			t.Fatalf("%s %v %v", kind, e, r)
		}
		out, _ := json.Marshal(r)
		if strings.Contains(string(out), "@") || strings.Contains(string(out), "password") {
			t.Fatal("sensitive error")
		}
		countFC(t, f, "SELECT count(*) FROM accounts", 1)
	}
	for _, doc := range []string{"{}{}", `{"users":[{"plaintext":"x"}]}`, "invalid"} {
		if _, e := control.DecodeFCBoard(strings.NewReader(doc)); e == nil {
			t.Fatal("invalid document")
		}
	}
}

func TestFCBoardRekey(t *testing.T) {
	f := migrationFixture(t)
	x := snapshot(t)
	ctx := t.Context()
	for i, a := range []string{"md5", "md5salt", "sha256"} {
		u := migratedUser(130 + int64(i))
		u.Algo = a
		p := pass
		if a == "md5salt" {
			u.Salt = "salt"
			p += u.Salt
		}
		sum := md5.Sum([]byte(p))
		u.Hash = hex.EncodeToString(sum[:])
		if a == "sha256" {
			u.Hash = api.Hash([]byte(p))
		}
		x.Users = append(x.Users, u)
	}
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	for _, u := range x.Users[1:] {
		c := f.device(t)
		var raw []byte
		must(t, f.db.QueryRow(ctx, "SELECT secret FROM accounts WHERE email=$1", strings.ToLower(u.Email)).Scan(&raw))
		if strings.Contains(string(raw), u.Hash) {
			t.Fatal("retained old verifier")
		}
		if _, e := c.Login(ctx, u.Email, "wrong", "test"); e == nil {
			t.Fatal("wrong secret")
		}
		_, e := c.Login(ctx, u.Email, pass, "test")
		must(t, e)
		must(t, f.db.QueryRow(ctx, "SELECT secret FROM accounts WHERE email=$1 AND NOT rekey", strings.ToLower(u.Email)).Scan(&raw))
		must(t, bcrypt.CompareHashAndPassword(raw, []byte(pass)))
	}
}

func exchangeFC(c client.Client, t *testing.T, auth string) (api.Session, error) {
	t.Helper()
	pub, err := c.Key.PublicKey()
	must(t, err)
	var out api.Session
	err = c.Do(t.Context(), "POST", "/v1/auth/fcboard/exchange", map[string]any{"name": "new", "public_key": pub, "credential": auth}, &out)
	return out, err
}
func TestFCBoardExchange(t *testing.T) {
	f := migrationFixture(t)
	x := snapshot(t)
	ctx := t.Context()
	valid, revoked, expired, sub := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	x.Users[0].SubscriptionHash = api.Hash([]byte(sub))
	for _, cred := range []string{valid, revoked, expired} {
		v := control.FCBoardSession{User: 123, Digest: api.Hash([]byte(cred)), Expires: x.Captured + 600, Revoked: cred == revoked}
		if cred == expired {
			v.Expires = x.Captured
		}
		x.Sessions = append(x.Sessions, v)
	}
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if r.Dropped != 2 || r.Accepted != 1 {
		t.Fatal(r)
	}
	for _, cred := range []string{revoked, expired, sub} {
		if _, e := exchangeFC(f.device(t), t, cred); e == nil {
			t.Fatal("bad session accepted")
		}
	}
	results := make(chan api.Session, 2)
	var wg sync.WaitGroup
	for range 2 {
		c := f.device(t)
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, e := exchangeFC(c, t, valid)
			if e == nil {
				results <- out
			}
		}()
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("got %d successful exchanges", len(results))
	}
	out := <-results
	if out.Token == "" || out.Expires != x.Captured+600 {
		t.Fatal("wrong TTL")
	}
	countFC(t, f, `SELECT count(*) FROM active_devices`, 1)
	if _, e := exchangeFC(f.device(t), t, valid); e == nil {
		t.Fatal("replay")
	}
}
func TestFCBoardRevocation(t *testing.T) {
	f := migrationFixture(t)
	x := snapshot(t)
	auth := strings.Repeat("f", 64)
	x.Sessions = []control.FCBoardSession{{User: 123, Digest: api.Hash([]byte(auth)), Expires: x.Captured + 60}}
	_, e := f.svc.ImportFCBoard(t.Context(), &x, true)
	must(t, e)
	_, e = f.db.Exec(t.Context(), "UPDATE accounts SET suspended=true WHERE email=$1", strings.ToLower(x.Users[0].Email))
	must(t, e)
	_, e = f.db.Exec(t.Context(), "UPDATE accounts SET suspended=false WHERE email=$1", strings.ToLower(x.Users[0].Email))
	must(t, e)
	if _, e := exchangeFC(f.device(t), t, auth); e == nil {
		t.Fatal("reactivated token")
	}
}

func TestFCBoardStrictSnapshot(t *testing.T) {
	x := snapshot(t)
	x.Sessions = []control.FCBoardSession{}
	buf, e := json.Marshal(x)
	must(t, e)
	doc := string(buf)
	_, e = control.DecodeFCBoard(strings.NewReader(doc))
	must(t, e)
	for _, bad := range []string{
		strings.Replace(doc, `"id":`, `"id":1,"id":`, 1),
		strings.Replace(doc, `"banned":false,`, "", 1),
		strings.Replace(doc, `"banned"`, `"Banned"`, 1),
		strings.Replace(doc, `"sessions":[]`, `"sessions":null`, 1),
		doc + "{}",
	} {
		if _, e := control.DecodeFCBoard(strings.NewReader(bad)); e == nil {
			t.Error("accepted noncanonical snapshot")
		}
	}
}
