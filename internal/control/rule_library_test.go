package control

import (
	"context"
	"crypto/ed25519"
	"fastcat.local/platform/internal/testenv"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRuleCycle(t *testing.T) {
	ctx := t.Context()
	dir := os.Getenv("FCP_SPLIT_FIXTURES")
	dsn := os.Getenv("FCP_TEST_DB")
	if dir == "" || dsn == "" {
		t.Skip("requires isolated db and fixtures")
	}
	mustOK := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	db, done, e := testenv.Open(ctx, dsn)
	mustOK(e)
	defer done()
	_, k, _ := ed25519.GenerateKey(nil)
	s := &Server{Key: k, DB: db, Admin: testenv.Random(32)}
	mustOK(s.Migrate(ctx))
	mustOK(s.Migrate(ctx))
	now := time.Date(2026, 12, 28, 4, 0, 0, 0, ruleLocation)
	calls := 0
	fetch := func(ctx context.Context, i int, tag string) ([]byte, string, error) {
		calls++
		if tag != "" {
			return nil, tag, nil
		}
		b, e := os.ReadFile(filepath.Join(dir, []string{"domains", "china.txt", "china6.txt"}[i]))
		return b, "v", e
	}
	mustOK(s.ruleCycle(ctx, now, fetch))
	r, e := getRules(ctx, db, false)
	mustOK(e)
	if r.Candidate == nil || r.Fault != "" {
		t.Fatal(r.Fault)
	}
	for _, d := range []time.Duration{31 * time.Minute, 32 * time.Minute, 7 * 24 * time.Hour, 7*24*time.Hour + 31*time.Minute} {
		mustOK(s.ruleCycle(ctx, now.Add(d), fetch))
	}
	m, e := lastRule(ctx, db)
	mustOK(e)
	if !m.Valid() || m.Revision != 1 || calls != 6 {
		t.Fatal(m, calls)
	}
	f := m.Files
	f[1].Count /= 2
	if ruleWarning(f, m.Files) == "" {
		t.Fatal("anomaly")
	}
	mustOK(s.ruleCycle(ctx, now.Add(8*24*time.Hour), func(context.Context, int, string) ([]byte, string, error) { return []byte("bad"), "", nil }))
	r, e = getRules(ctx, db, false)
	mustOK(e)
	if r.Fault == "" || *r.Candidate != m.Files {
		t.Fatal("lost good version")
	}
	badFetch := func(context.Context, int, string) ([]byte, string, error) { return nil, "", context.Canceled }
	for i := 1; i <= 3; i++ {
		when := now.Add(8*24*time.Hour + time.Duration(i)*time.Hour)
		mustOK(s.ruleCycle(ctx, when, badFetch))
		mustOK(s.checkRuleHealth(ctx, when.Unix()))
	}
	var events int
	mustOK(db.QueryRow(ctx, "SELECT count(*) FROM notification_events WHERE kind='rules.alert'").Scan(&events))
	if events != 1 {
		t.Fatalf("expected one daily alert, got %d", events)
	}
	_, e = db.Exec(ctx, "UPDATE rule_catalog SET settings=jsonb_set(settings,'{notify}','false')")
	mustOK(e)
	mustOK(s.checkRuleHealth(ctx, now.Add(9*24*time.Hour).Unix()))
	mustOK(db.QueryRow(ctx, "SELECT count(*) FROM notification_events WHERE kind='rules.alert'").Scan(&events))
	if events != 1 {
		t.Fatal("notifications disabled")
	}

	// A platform-specific canary must never evict the last all-platform baseline.
	for n := 2; n <= 15; n++ {
		m.Revision = int64(n)
		m.Sign(k)
		_, e = db.Exec(ctx, `INSERT INTO rule_releases(revision,manifest,platform,percent,kind,created,actor) VALUES ($1,$2,'ios',5,'manual',1,'')`, n, m)
		mustOK(e)
	}
	mustOK(pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return removeOldRules(ctx, tx) }))
	var kept int
	mustOK(db.QueryRow(ctx, "SELECT count(*) FROM rule_releases").Scan(&kept))
	if kept != 13 {
		t.Fatalf("expected 12 releases plus active baseline, got %d", kept)
	}
	q := &request{Context: ctx, r: httptest.NewRequest("GET", "/v1/client/network", nil)}
	q.r.Header.Set("X-FCP-Rules", "1")
	q.r.Header.Set("X-FCP-Platform", "ios")
	seen := map[int64]bool{}
	for i := 0; i < 500 && len(seen) != 2; i++ {
		device := fmt.Sprintf("sample-%d", i)
		got, e := ruleForDevice(q, db, device)
		mustOK(e)
		if got == nil || !got.Valid() || (got.Revision == 15) != (ruleBucket(device) < 5) {
			t.Fatal("incorrect bucket", device, got)
		}
		seen[got.Revision] = true
	}
	if !seen[1] || !seen[15] {
		t.Fatal("missing baseline or canary")
	}
	mustOK(pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return s.publishRules(ctx, tx, m.Files, "", 100, "manual", "test", now.Unix()) }))
	mustOK(db.QueryRow(ctx, "SELECT count(*) FROM rule_releases").Scan(&kept))
	if kept != 12 {
		t.Fatal("obsolete release retained", kept)
	}
}
