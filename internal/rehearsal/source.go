package rehearsal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"fastcat.local/platform/internal/cutover"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A separate disposable schema models the previous book of record. This is
// deliberately not an adapter to any old service and has no remote endpoint.
type source struct{ db *pgxpool.Pool }

func (src source) prepare(ctx context.Context, x cutover.Export) error {
	return pgx.BeginFunc(ctx, src.db, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `CREATE TABLE previous(
    customer text PRIMARY KEY,wave int NOT NULL,disabled boolean NOT NULL,original_balance bigint NOT NULL,original_commission bigint NOT NULL,original_bytes bigint NOT NULL,
    state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','sealed','backfilled','archived')),
    balance bigint NOT NULL,commission bigint NOT NULL,used bigint NOT NULL,
    record jsonb,receipt text NOT NULL DEFAULT '',entry_enabled boolean NOT NULL DEFAULT true, credential_active boolean NOT NULL DEFAULT true
  );
  CREATE TABLE adjustments(
   account_id text PRIMARY KEY REFERENCES previous, reference text NOT NULL, wallet_delta bigint NOT NULL,commission_delta bigint NOT NULL,traffic_delta bigint NOT NULL
  );
  CREATE FUNCTION previous_guard() RETURNS trigger LANGUAGE plpgsql AS $$
  BEGIN
   IF OLD.state='archived' OR (OLD.state='sealed' AND NEW.state<>'backfilled' AND NEW.state<>'archived') OR
    (OLD.state='backfilled' AND NEW.state<>'open') THEN RAISE EXCEPTION 'source closed' USING ERRCODE='FC001'; END IF;
   RETURN NEW;
  END $$;
  CREATE TRIGGER freeze_source BEFORE UPDATE ON previous FOR EACH ROW EXECUTE FUNCTION previous_guard()`); e != nil {
			return e
		}
		n, e := tx.CopyFrom(ctx, pgx.Identifier{"previous"}, []string{"customer", "wave", "disabled", "original_balance", "original_commission", "original_bytes", "balance", "commission", "used"}, pgx.CopyFromSlice(len(x.Accounts), func(i int) ([]any, error) {
			a := x.Accounts[i]
			return []any{a.ID, a.Wave, a.Suspended, a.Balance, a.Commission, a.Used, a.Balance, a.Commission, a.Used}, nil
		}))
		if e != nil {
			return e
		}
		if n != int64(len(x.Accounts)) {
			return cutover.ErrMismatch
		}
		_, e = tx.Exec(ctx, "UPDATE previous SET state='sealed',entry_enabled=false,credential_active=false")
		return e
	})
}
func (src source) locked(ctx context.Context, wave int) error {
	// Run a real, rolled-back update to prove a stale writer is rejected.
	tx, e := src.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "UPDATE previous SET used=used+1 WHERE wave=$1", wave)
	var state interface{ SQLState() string }
	if !errors.As(e, &state) || state.SQLState() != "FC001" {
		return errors.New("original writer not sealed")
	}
	return nil
}
func (src source) apply(ctx context.Context, b cutover.Bundle) (cutover.Evidence, error) {
	if e := b.Recheck(); e != nil {
		return cutover.Evidence{}, e
	}
	e := pgx.BeginFunc(ctx, src.db, func(tx pgx.Tx) error {
		for _, r := range b.Rows {
			var v struct {
				Old, Account              string
				Balance, Commission, Used int64
			}
			if e := json.Unmarshal(r.Data, &v); e != nil || v.Old != r.ID || v.Account != r.Target {
				return cutover.ErrMismatch
			}
			// Compare the sealed opening balance first. Use the journal exactly once.
			tag, e := tx.Exec(ctx, `INSERT INTO adjustments SELECT customer,$1,$2::bigint-balance,$3::bigint-commission,$4::bigint-used FROM previous
     WHERE customer=$5 AND wave=$6 AND state='sealed' AND NOT entry_enabled AND NOT credential_active
     AND (balance,commission,used)=(original_balance,original_commission,original_bytes) ON CONFLICT DO NOTHING`,
				b.Digest, v.Balance, v.Commission, v.Used, r.ID, b.Wave)
			if e != nil {
				return e
			}
			if tag.RowsAffected() == 0 {
				var same bool
				if e = tx.QueryRow(ctx, "SELECT state='backfilled' AND receipt=$2 AND record=$3::jsonb FROM previous WHERE customer=$1", r.ID, b.Digest, r.Data).Scan(&same); e != nil {
					return e
				}
				if !same {
					return cutover.ErrMismatch
				}
				continue
			}
			tag, e = tx.Exec(ctx, `UPDATE previous p SET state='backfilled',record=$1,balance=p.balance+a.wallet_delta,
    commission=p.commission+a.commission_delta,used=p.used+a.traffic_delta,receipt=a.reference FROM adjustments a
    WHERE p.customer=a.account_id AND p.customer=$2 AND a.reference=$3 AND p.state='sealed'`, r.Data, r.ID, b.Digest)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return cutover.ErrState
			}
		}
		return nil
	})
	if e != nil {
		return cutover.Evidence{}, e
	}
	// Use a fresh transaction for the read-back. Do not trust just the row count.
	check := b
	check.Rows = nil
	rows, e := src.db.Query(ctx, `SELECT customer,record,receipt,balance,commission,used FROM previous WHERE wave=$1 AND state='backfilled' ORDER BY customer COLLATE "C"`, b.Wave)
	if e != nil {
		return cutover.Evidence{}, e
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		if i >= b.Count {
			return cutover.Evidence{}, cutover.ErrMismatch
		}
		r := b.Rows[i]
		var uid, receipt string
		var wallet, commission, used int64
		if e = rows.Scan(&uid, &r.Data, &receipt, &wallet, &commission, &used); e != nil {
			return cutover.Evidence{}, e
		}
		var v struct{ Balance, Commission, Used int64 }
		if e = json.Unmarshal(r.Data, &v); e != nil || v.Balance != wallet || v.Commission != commission || v.Used != used || receipt != b.Digest || uid != r.ID {
			return cutover.Evidence{}, cutover.ErrMismatch
		}
		check.Rows = append(check.Rows, r)
		i++
	}
	if e = rows.Err(); e != nil {
		return cutover.Evidence{}, e
	}
	if e = check.Recheck(); e != nil {
		return cutover.Evidence{}, e
	}
	return check.Evidence, nil
}
func (src source) finish(ctx context.Context, b cutover.Evidence, rollback bool) error {
	q := "UPDATE previous SET state='archived' WHERE state='sealed' AND NOT entry_enabled AND NOT credential_active"
	args := []any{}
	if rollback {
		q = "UPDATE previous SET state='open', entry_enabled=NOT disabled WHERE state='backfilled' AND disabled=(record->>'disabled')::boolean AND wave=$1 AND receipt=$2 AND NOT credential_active"
		args = []any{b.Wave, b.Digest}
	}
	tag, e := src.db.Exec(ctx, q, args...)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != int64(b.Count) {
		return fmt.Errorf("%w: source count", cutover.ErrMismatch)
	}
	return nil
}
