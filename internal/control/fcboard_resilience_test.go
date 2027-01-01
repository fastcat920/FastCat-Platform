package control_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"fastcat.local/platform/internal/control"
	"github.com/jackc/pgx/v5/pgconn"
)

// Simulate losing the ability to write after the last table, before commit.
// The temporary schema is private to this fixture.
func TestFCBoardHandoffLateFailure(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	prepareHandoffLines(t, f)
	x, _ := handoffSnapshot(t, f)
	_, e := f.db.Exec(ctx, `CREATE FUNCTION abort_rehearsal() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'lab abort before migration receipt'; END $$;
        CREATE TRIGGER test_abort BEFORE UPDATE OF result ON fcboard_import
        FOR EACH ROW EXECUTE FUNCTION abort_rehearsal()`)
	must(t, e)
	_, e = f.svc.ImportFCBoard(ctx, &x, true)
	var abort *pgconn.PgError
	if !errors.As(e, &abort) || abort.Code != "P0001" || abort.Message != "lab abort before migration receipt" {
		t.Fatal("unexpected abort", e)
	}
	countFC(t, f, "SELECT count(*) FROM accounts", 1)
	countFC(t, f, "SELECT count(*) FROM fcboard_import", 0)
	countFC(t, f, "SELECT count(*) FROM fcboard_line_decisions", 0)
	countFC(t, f, "SELECT count(*) FROM fcboard_sessions", 0)
	countFC(t, f, "SELECT count(*) FROM orders", 0)
	countFC(t, f, "SELECT count(*) FROM fcboard_batches", 0)
	countFC(t, f, "SELECT count(*) FROM imported_reward_history", 0)
	countFC(t, f, "SELECT count(*) FROM imported_gift_history", 0)
	countFC(t, f, "SELECT count(*) FROM support_messages", 0)
	_, e = f.db.Exec(ctx, "DROP TRIGGER test_abort ON fcboard_import")
	must(t, e)
	_, e = f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	verifyOpening(t, f, &x)
	other := x
	other.Captured--
	if _, e = f.svc.ImportFCBoard(ctx, &other, true); !errors.Is(e, control.ErrFCBoardConflict) {
		t.Fatal("source silently replaced")
	}
	if _, e = f.svc.ReconcileFCBoard(ctx, &other); e == nil {
		t.Fatal("accepted mismatched snapshot")
	}
	verifyOpening(t, f, &x)
}

func TestFCBoardHandoffConcurrent(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	prepareHandoffLines(t, f)
	x, _ := handoffSnapshot(t, f)
	type response struct {
		report control.FCBoardReport
		err    error
	}
	var results = make(chan response, 4)
	barrier := make(chan struct{})
	for range cap(results) {
		go func() {
			<-barrier
			r, e := f.svc.ImportFCBoard(ctx, &x, true)
			results <- response{r, e}
		}()
	}
	close(barrier)
	writers := 0
	for range cap(results) {
		result := <-results
		if result.err != nil {
			var p *pgconn.PgError
			if !errors.As(result.err, &p) || p.Code != "40001" {
				t.Error("unexpected conflict", result.err)
				continue
			}
			// PostgreSQL may reject a transaction with an older serializable
			// snapshot. Re-submit the same sealed input, never edit it.
			r, e := f.svc.ImportFCBoard(ctx, &x, true)
			if e != nil || !r.Replay {
				t.Error("lost acknowledged result", e)
			}
			continue
		}
		if !result.report.Replay {
			writers++
		}
	}
	if writers != 1 {
		t.Fatal("expected a single successful writer", writers)
	}
	verifyOpening(t, f, &x)
}

func TestFCBoardHandoffCohort(t *testing.T) {
	f := migrationFixture(t)
	ctx := t.Context()
	prepareHandoffLines(t, f)
	x, _ := handoffSnapshot(t, f)
	n := 16
	if os.Getenv("FCP_MIGRATION_SCALE") == "1" {
		n = 1000
	}
	totals := x.Handoff.Control
	for i := 0; i < n; i++ {
		oldID := int64(1000 + i)
		u := migratedUser(oldID)
		u.Hash = x.Users[0].Hash
		expiry := x.Captured + 180*86400
		m := control.FCBoardEntitlement{User: oldID, Plan: 100, Group: 7, Quota: 1 << 30, Upload: int64(i), Download: int64(i + 1), Devices: 2, Speed: 100, Expires: &expiry}
		switch i % 8 {
		case 0:
			m.Devices = 0
			m.Expires = nil
		case 1:
			m.Group = 8
			m.Independent = true
			m.Speed = 230
		case 2:
			u.Banned = true
			totals["suspended"]++
		case 3:
			expiry = x.Captured - 3600
		case 4:
			m.Download = m.Quota - m.Upload
		case 5:
			u.Deleted = x.Captured - 1800
			totals["deleted"]++
			totals["suspended"]++
		case 6:
			m = control.FCBoardEntitlement{User: oldID}
		case 7:
			m.Group = 8
			m.Devices = 0
		}
		x.Users = append(x.Users, u)
		x.Rights.Members = append(x.Rights.Members, m)
		x.Finance.Wallets = append(x.Finance.Wallets, control.FCBoardWallet{User: oldID})
		x.Community.Terms = append(x.Community.Terms, control.FCBoardTerms{User: oldID})
		totals["users"]++
		totals["terms"]++
		totals["quota_bytes"] += m.Quota
		totals["up_bytes"] += m.Upload
		totals["down_bytes"] += m.Download
	}
	started := time.Now()
	r, e := f.svc.ImportFCBoard(ctx, &x, true)
	if e != nil || r.Users != n+3 || r.Deleted != n/8 || r.Suspended != n/4 || r.Permanent != n/8 {
		t.Fatal("mixed cohort", e, r.Issues, r.Users, r.Deleted, r.Suspended, r.Permanent)
	}
	elapsed := time.Since(started)
	verifyOpening(t, f, &x)
	countFC(t, f, "SELECT count(*) FROM notification_events n JOIN fcboard_users u ON u.account_id=n.target", 0)
	countFC(t, f, "SELECT count(*) FROM accounts a JOIN fcboard_users u ON u.account_id=a.id WHERE a.closed_at>0 AND (u.legacy_uuid IS NOT NULL OR u.subscription_digest IS NOT NULL)", 0)
	countFC(t, f, "SELECT count(*) FROM authorized_account_lines a JOIN fcboard_users u USING(account_id) WHERE a.line_id='direct'", 1+int64(n/4))
	t.Logf("mixed cohort %d, committed and checked in %s, cold readback %s", n+3, elapsed, time.Since(started)-elapsed)
}
