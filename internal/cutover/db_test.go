package cutover_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/rehearsal"
)

func TestSwitchGate(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated database required")
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	expect := func(e, errorType error) {
		t.Helper()
		if !errors.Is(e, errorType) {
			t.Fatalf("expected %v got %v", errorType, e)
		}
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(sc experience.Scene) error {
		db := sc.API.DB
		m := cutover.Manager{DB: db}
		x, _, e := rehearsal.Example(20)
		must(e)
		s, e := x.Check()
		must(e)
		stage := func(ctx context.Context, d string) (cutover.Evidence, error) { return m.Stage(ctx, x, d) }
		_, e = stage(ctx, "unreviewed")
		expect(e, cutover.ErrState)
		b, e := stage(ctx, s.Digest)
		must(e)
		t.Logf("baseline %+v", b)
		c, e := stage(ctx, s.Digest)
		must(e)
		if b != c {
			t.Fatal("non-idempotent")
		}
		x.Accounts[1].Used++
		v, e := x.Check()
		must(e)
		_, e = stage(ctx, v.Digest)
		expect(e, cutover.ErrState)
		w2, e := m.Audit(ctx, x.Batch, 2)
		must(e)
		_, e = m.Move(ctx, cutover.Activate, w2)
		expect(e, cutover.ErrHold)
		w, e := m.Audit(ctx, x.Batch, 1)
		must(e)
		// The approved digest cannot authorize a grant added after review.
		_, e = db.Exec(ctx, `INSERT INTO lines(id,name,address,server_name,agent_id)
         SELECT 'unchecked','unchecked','127.0.0.1:9999',server_name,agent_id FROM lines WHERE id='pair';
         INSERT INTO plan_lines(plan_id,line_id) VALUES('silver','unchecked')`)
		must(e)
		_, e = m.Audit(ctx, x.Batch, 1)
		expect(e, cutover.ErrHold)
		_, e = m.Move(ctx, cutover.Activate, w)
		expect(e, cutover.ErrHold)
		_, e = db.Exec(ctx, "DELETE FROM plan_lines WHERE plan_id='silver' AND line_id='unchecked'")
		must(e)
		w, e = m.Move(ctx, cutover.Activate, w)
		must(e)
		// Hold an uncommitted change while a reviewer tries to pause. The
		// original receipt must become stale, even when the wallet is unchanged.
		tx, e := db.Begin(ctx)
		must(e)
		defer tx.Rollback(ctx)
		_, e = tx.Exec(ctx, "UPDATE accounts SET expires=expires+1 WHERE email=$1", x.Accounts[0].Email)
		must(e)
		type result struct {
			v   cutover.Evidence
			err error
		}
		done := make(chan result, 2)
		pause := func(review cutover.Evidence) { a, e := m.Move(ctx, cutover.Pause, review); done <- result{a, e} }
		go pause(w)
		must(tx.Commit(ctx))
		expect((<-done).err, cutover.ErrMismatch)
		_, e = db.Exec(ctx, "UPDATE accounts SET expires=expires-1 WHERE email=$1", x.Accounts[0].Email)
		must(e)
		go pause(w)
		go pause(w)
		win, lose := <-done, <-done
		if win.err != nil {
			win, lose = lose, win
		}
		must(win.err)
		expect(lose.err, cutover.ErrMismatch)
		w = win.v
		_, e = db.Exec(ctx, "UPDATE accounts SET balance=0 WHERE email=$1", x.Accounts[0].Email)
		if e == nil {
			t.Fatal("late write accepted")
		}
		_, e = m.Move(ctx, cutover.Resume, w)
		must(e)
		for _, probe := range []string{
			"UPDATE withdrawals SET amount=amount+1 WHERE account_id IN(SELECT account_id FROM handover_members WHERE wave=1)",
			"UPDATE accounts SET email='test-'||email WHERE id IN(SELECT account_id FROM handover_members WHERE wave=1)",
			"UPDATE money_ledger SET reference='other' WHERE event='withdraw' AND account_id IN(SELECT account_id FROM handover_members WHERE wave=1)",
		} {
			_, e = db.Exec(ctx, probe)
			must(e)
			_, e = m.Audit(ctx, x.Batch, 1)
			expect(e, cutover.ErrMismatch)
			switch {
			case strings.Contains(probe, "withdrawals"):
				_, e = db.Exec(ctx, "UPDATE withdrawals SET amount=amount-1 WHERE account_id IN(SELECT account_id FROM handover_members WHERE wave=1)")
			case strings.Contains(probe, "email"):
				_, e = db.Exec(ctx, "UPDATE accounts SET email=substring(email from 6) WHERE id IN(SELECT account_id FROM handover_members WHERE wave=1)")
			default:
				_, e = db.Exec(ctx, "UPDATE money_ledger l SET reference=w.id FROM withdrawals w WHERE w.account_id=l.account_id AND l.event='withdraw' AND l.reference='other'")
			}
			must(e)
			_, e = m.Audit(ctx, x.Batch, 1)
			must(e)
		}
		_, e = db.Exec(ctx, "UPDATE accounts SET balance=balance+1 WHERE email=$1", x.Accounts[0].Email)
		must(e)
		_, e = m.Audit(ctx, x.Batch, 1)
		expect(e, cutover.ErrMismatch)
		_, e = db.Exec(ctx, "UPDATE accounts SET balance=balance-1 WHERE email=$1", x.Accounts[0].Email)
		must(e)
		_, e = m.Move(ctx, cutover.Activate, w2)
		expect(e, cutover.ErrMismatch)
		w2, e = m.Audit(ctx, x.Batch, 2)
		must(e)
		_, e = m.Move(ctx, cutover.Activate, w2)
		must(e)
		b, e = m.Audit(ctx, x.Batch, 0)
		must(e)
		_, e = m.Move(ctx, cutover.Retire, b)
		expect(e, cutover.ErrState)
		_, e = db.Exec(ctx, "UPDATE handover_events SET digest='tamper' WHERE wave=2")
		must(e)
		_, e = m.Audit(ctx, x.Batch, 1)
		expect(e, cutover.ErrMismatch)
		return nil
	}))
}
