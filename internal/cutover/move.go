package cutover

import (
	"context"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"
)

type Action string

const (
	Activate Action = "open"
	Pause    Action = "pause"
	Resume   Action = "resume"
	Return   Action = "hand_back"
	Retire   Action = "retire_source"
)

type change struct{ from, to string }

var transitions = map[Action]change{
	Activate: {"held", "live"}, Pause: {"live", "paused"}, Resume: {"paused", "live"},
	Return: {"paused", "returned"}, Retire: {"live", "retired"},
}

// Move is an offline operation, never an HTTP handler. All writers for a
// wave must be stopped at the source before the first approval. A return
// requires the checksum read back from the independent destination.
func (m Manager) Move(ctx context.Context, op Action, review Evidence) (Evidence, error) {
	t, ok := transitions[op]
	if !ok || !digest.MatchString(review.Digest) || review.Count == 0 || !code.MatchString(review.Batch) || review.Wave < 0 || (review.Wave == 0) != (op == Retire) {
		return Evidence{}, ErrState
	}
	b, w := review.Batch, review.Wave
	var outcome Evidence
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var waves int
		if e := tx.QueryRow(ctx, "SELECT waves FROM handovers WHERE batch=$1 FOR UPDATE", b).Scan(&waves); e != nil {
			return e
		}
		if w > waves {
			return ErrState
		}
		if e := verifyLog(ctx, tx, b); e != nil {
			return e
		}
		// Serialize with control-plane plan and line edits. Pausing and
		// returning ownership must remain possible even during access drift.
		if op == Activate || op == Resume || op == Retire {
			if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7210,4422)"); e != nil {
				return e
			}
			if e := checkAccess(ctx, tx, b); e != nil {
				return e
			}
		}
		// Serialize the account rows before the fence. Transactions which began
		// earlier must either become visible to the review or roll back.
		if _, e := tx.Exec(ctx, `SELECT a.id FROM accounts a JOIN handover_members m ON m.account_id=a.id
   WHERE batch=$1 AND ($2=0 OR wave=$2) ORDER BY a.id FOR UPDATE OF a`, b, w); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `SELECT account_id FROM handover_members WHERE batch=$1 AND ($2=0 OR wave=$2) ORDER BY account_id FOR UPDATE`, b, w); e != nil {
			return e
		}
		before, e := read(ctx, tx, b, w, op != Pause && op != Return)
		if e != nil {
			return e
		}
		if before.Evidence != review {
			return ErrMismatch
		}
		for _, r := range before.Rows {
			if r.Owner != t.from {
				return ErrState
			}
		}
		if op == Activate {
			if before.Changed != 0 {
				return ErrMismatch
			}
			var blocked bool
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM handover_members WHERE batch=$1 AND wave<$2 AND owner<>'live')`, b, w).Scan(&blocked); e != nil {
				return e
			}
			if blocked {
				return fmt.Errorf("%w: prior wave", ErrHold)
			}
			// A later wave must not advance if earlier accounts drifted or lost all routes.
			if w > 1 {
				if _, e = read(ctx, tx, b, 0, true); e != nil {
					return e
				}
			}
			if e = checkRoutes(ctx, tx, b); e != nil {
				return e
			}
		}
		if op == Resume || op == Retire {
			if e = checkRoutes(ctx, tx, b); e != nil {
				return e
			}
		}
		if op == Retire {
			var outstanding bool
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM resource_jobs WHERE state IN ('queued','applying','checking','review'))
     OR EXISTS(SELECT 1 FROM operation_alerts WHERE level='critical' AND resolved=0)
     OR EXISTS(SELECT 1 FROM notices WHERE state='failed')`).Scan(&outstanding); e != nil {
				return e
			}
			if outstanding {
				return ErrHold
			}
		}
		if op == Pause {
			// After an independent drain check, stop new work and invalidate active
			// sessions before closing the write gate. No old key is re-enabled later.
			for _, q := range []string{
				`UPDATE accounts a SET suspended=true FROM handover_members m WHERE a.id=m.account_id AND m.batch=$1 AND m.wave=$2`,
				`UPDATE sessions s SET revoked=true FROM devices d JOIN handover_members m ON m.account_id=d.account_id WHERE d.id=s.device_id AND m.batch=$1 AND m.wave=$2`,
				`DELETE FROM identity_challenges c USING handover_members m WHERE c.account_id=m.account_id AND m.batch=$1 AND m.wave=$2`,
				`DELETE FROM qr_sessions q USING sessions s JOIN devices d ON d.id=s.device_id JOIN handover_members m ON m.account_id=d.account_id WHERE q.approver=s.digest AND m.batch=$1 AND m.wave=$2`,
				`DELETE FROM web_sessions s USING handover_members m WHERE s.account_id=m.account_id AND m.batch=$1 AND m.wave=$2`,
				`DELETE FROM support_permissions p USING support_threads s JOIN handover_members m ON m.account_id=s.account_id WHERE p.thread_id=s.id AND m.batch=$1 AND m.wave=$2`,
			} {
				if _, e = tx.Exec(ctx, q, b, w); e != nil {
					return e
				}
			}
		}
		tag, e := tx.Exec(ctx, `UPDATE handover_members SET owner=$3,receipt=$4 WHERE batch=$1 AND ($2=0 OR wave=$2) AND owner=$5`, b, w, t.to, review.Digest, t.from)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != int64(review.Count) {
			return ErrState
		}
		if op == Activate || op == Resume {
			if _, e = tx.Exec(ctx, `UPDATE accounts a SET suspended=m.disabled FROM handover_members m WHERE m.account_id=a.id AND m.batch=$1 AND m.wave=$2`, b, w); e != nil {
				return e
			}
		}
		after, e := read(ctx, tx, b, w, false)
		if e != nil {
			return e
		}
		if after.Owner != t.to {
			return ErrState
		}
		review.Owner = t.to
		if after.Evidence != review {
			return ErrMismatch
		}
		outcome = after.Evidence
		if e = logStep(ctx, tx, b, w, string(op), review.Digest); e != nil {
			return e
		}
		outcome.Revision = seal(b, w, string(op), review.Digest, review.Revision)
		return nil
	})
	if err != nil {
		return Evidence{}, err
	}
	return outcome, nil
}
func checkRoutes(ctx context.Context, tx pgx.Tx, batch string) error {
	var missing bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM handover_map m LEFT JOIN available_lines l ON l.id=m.current_id WHERE m.batch=$1 AND kind='line' AND l.id IS NULL)`, batch).Scan(&missing); e != nil {
		return e
	}
	if missing {
		return fmt.Errorf("%w: unhealthy route", ErrHold)
	}
	return nil
}

// ReviewForStop works even with an unhealthy line. It never opens traffic.
func (m Manager) ReviewForStop(ctx context.Context, batch string, wave int) (Bundle, error) {
	var result Bundle
	e := pgx.BeginTxFunc(ctx, m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if e := verifyLog(ctx, tx, batch); e != nil {
			return e
		}
		b, e := read(ctx, tx, batch, wave, false)
		if e != nil {
			return e
		}
		result = b
		return nil
	})
	return result, e
}
func (m Manager) Backfill(ctx context.Context, batch string, wave int) (Bundle, error) {
	if wave < 1 {
		return Bundle{}, ErrState
	}
	b, e := m.ReviewForStop(ctx, batch, wave)
	if e != nil {
		return Bundle{}, e
	}
	for _, r := range b.Rows {
		if r.Owner != "paused" {
			return Bundle{}, ErrState
		}
	}
	return b, nil
}

// Only a normalized, validated set of business records is copied. A secret
// hash or token never appears in the return format.
func (b Bundle) Recheck() error {
	if len(b.Rows) != b.Count {
		return ErrState
	}
	i := 0
	return b.verifyRows(func() ([]byte, string, error) {
		if i == len(b.Rows) {
			return nil, "", io.EOF
		}
		r := b.Rows[i]
		i++
		if r.Wave != b.Wave || r.Owner != b.Owner || !code.MatchString(r.ID) || r.Target != mapped("account", r.ID) {
			return nil, "", ErrState
		}
		return r.Data, r.ID, nil
	})
}
