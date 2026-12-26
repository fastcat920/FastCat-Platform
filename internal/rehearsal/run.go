package rehearsal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/testenv"
	"fastcat.local/platform/sdk/client"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Result struct {
	Scenario       string           `json:"scenario"`
	Initial        cutover.Summary  `json:"initial"`
	Final          cutover.Evidence `json:"final"`
	Counts         []int            `json:"open_at_each_wave"`
	Wire           int64            `json:"wire_bytes"`
	Rates          []int64          `json:"rates_bp"`
	Refunded       int              `json:"refunds"`
	Awarded        int              `json:"recipients"`
	Resolved       int              `json:"resolved"`
	Suspended      int              `json:"suspended"`
	Devices        int              `json:"rebound_devices"`
	RestoredTables int              `json:"restored_tables,omitempty"`
	Returned       int              `json:"returned_accounts,omitempty"`
	Archived       int              `json:"archived_accounts,omitempty"`
	GiftSeqReads   int64            `json:"gift_sequential_rows,omitempty"`
	GiftLookups    int64            `json:"gift_index_lookups,omitempty"`
	Elapsed        int64            `json:"elapsed_ms"`
}

type Backup func(context.Context, *pgxpool.Pool, cutover.Evidence) (int, error)

func Run(ctx context.Context, dsn string, n int, rollback bool, backup Backup) (Result, error) {
	result := Result{Scenario: "release"}
	if rollback {
		result.Scenario = "rollback"
	}
	start := time.Now()
	if !rollback && backup == nil {
		return result, errors.New("a verified backup must precede retirement")
	}
	e := experience.Run(ctx, "127.0.0.1", dsn, true, func(sc experience.Scene) (err error) {
		oldDB, cleanup, e := testenv.Open(ctx, dsn)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, cleanup()) }()
		src := source{oldDB}
		x, pass, e := Example(n)
		if e != nil {
			return e
		}
		raw, e := json.Marshal(x)
		if e != nil {
			return e
		}
		x, s, e := cutover.Parse(raw)
		if e != nil {
			return e
		}
		result.Initial = s
		db := sc.API.DB
		m := cutover.Manager{DB: db}
		if e = src.prepare(ctx, x); e != nil {
			return e
		}
		// An obsolete export containing a pending payment must be rejected.
		x.Accounts[0].Orders[0].State = "pending"
		if _, e = m.Stage(ctx, x, s.Digest); !errors.Is(e, cutover.ErrHold) {
			return errors.New("unsettled source accepted")
		}
		x.Accounts[0].Orders[0].State = "paid"
		first, e := m.Stage(ctx, x, s.Digest)
		if e != nil {
			return fmt.Errorf("import: %w", e)
		}
		replay, e := m.Stage(ctx, x, s.Digest)
		if e != nil {
			return e
		}
		if replay != first || first.Count != n || first.Changed != 0 {
			return errors.New("stage replay changed business rows")
		}
		if _, e = login(ctx, sc, x.Accounts[0], pass); !unauthorized(e) {
			return errors.New("held account allowed")
		}
		var devices int
		if e = db.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&devices); e != nil || devices != 0 {
			return errors.New("imported credentials")
		}
		seat, e := newSeat(ctx, sc)
		if e != nil {
			return fmt.Errorf("seat: %w", e)
		}
		result.Rates = []int64{10000, 12501, 8000}
		expected := first
		var customers []client.Client
		for i := 1; i <= s.Waves; i++ {
			if e = src.locked(ctx, i); e != nil {
				return e
			}
			review, e := m.Audit(ctx, x.Batch, i)
			if e != nil {
				return e
			}
			if i == 1 {
				// Simulate a post-review health regression. No account may open.
				if _, e = db.Exec(ctx, "UPDATE lines SET enabled=false WHERE id='pair'"); e != nil {
					return e
				}
				if _, e = m.Move(ctx, cutover.Activate, review); !errors.Is(e, cutover.ErrHold) {
					return errors.New("unhealthy line accepted")
				}
				if _, e = db.Exec(ctx, "UPDATE lines SET enabled=true WHERE id='pair'"); e != nil {
					return e
				}
			}
			if _, e = m.Move(ctx, cutover.Activate, review); e != nil {
				return fmt.Errorf("open wave %d: %w", i, e)
			}
			var count int
			if e = db.QueryRow(ctx, "SELECT count(*) FROM handover_members WHERE batch=$1 AND owner='live'", x.Batch).Scan(&count); e != nil {
				return e
			}
			if count != []int{0, n / 10, n / 2, n}[i] {
				return errors.New("incorrect exposure")
			}
			result.Counts = append(result.Counts, count)
			a := x.Accounts[count-review.Count]
			rate := result.Rates[i-1]
			if e = setWaveRate(ctx, sc, rate); e != nil {
				return fmt.Errorf("rate: %w", e)
			}
			charge := 3072 * rate / 10000
			c, delta, e := work(ctx, sc, m, x, a, pass, charge)
			if e != nil {
				return fmt.Errorf("wave %d customer: %w", i, e)
			}
			expected.Balance += delta
			expected.Commission -= 120
			if e = campaign(ctx, sc, a); e != nil {
				return fmt.Errorf("campaign: %w", e)
			}
			if e = returnedDeposit(ctx, sc, c, a); e != nil {
				return fmt.Errorf("deposit: %w", e)
			}
			if e = caseWorkflow(ctx, c, seat, m, x.Batch, a); e != nil {
				return fmt.Errorf("case: %w", e)
			}
			expected.Traffic += charge
			expected.Changed++
			customers = append(customers, c)
			if _, e = m.Move(ctx, cutover.Pause, review); !errors.Is(e, cutover.ErrMismatch) {
				return errors.New("stale evidence accepted")
			}
			result.Final, e = m.Audit(ctx, x.Batch, 0)
			if e != nil {
				return fmt.Errorf("live reconciliation: %w", e)
			}
			expected.Digest = result.Final.Digest
			expected.Revision = result.Final.Revision
			expected.Owner = "mixed"
			if i == s.Waves {
				expected.Owner = "live"
			}
			if expected != result.Final {
				return fmt.Errorf("%w after wave %d", cutover.ErrMismatch, i)
			}
		}
		if _, e = login(ctx, sc, x.Accounts[n-1], pass); !unauthorized(e) {
			return errors.New("blocked account resumed")
		}
		if e = db.QueryRow(ctx, `SELECT count(*) FROM sessions s JOIN devices d ON d.id=s.device_id
   JOIN handover_members m ON d.account_id=m.account_id WHERE NOT d.revoked AND NOT s.revoked`).Scan(&result.Devices); e != nil {
			return e
		}
		if result.Devices != s.Waves {
			return errors.New("registered device mismatch")
		}
		if e = db.QueryRow(ctx, `SELECT (SELECT count(*) FROM refunds WHERE state='debited'),(SELECT count(*) FROM coupon_recipients),
 (SELECT count(*) FROM support_tickets WHERE resolved IS NOT NULL),(SELECT count(*) FROM handover_members WHERE disabled),
 (SELECT coalesce(sum(up+down),0) FROM usage_batches)`).Scan(&result.Refunded, &result.Awarded, &result.Resolved, &result.Suspended, &result.Wire); e != nil {
			return e
		}
		if result.Wire != 9216 || result.Refunded != 3 || result.Awarded != 3 || result.Resolved != 3 || result.Suspended != 1 {
			return errors.New("business replay counts differ")
		}
		if backup != nil {
			// Self-contained tests use a fresh schema for each scenario.
			// Capture approximate scans before the backup, not production data.
			if e = db.QueryRow(ctx, `SELECT seq_tup_read,coalesce(idx_scan,0)
              FROM pg_stat_user_tables WHERE relid='gifts'::regclass`).Scan(&result.GiftSeqReads, &result.GiftLookups); e != nil {
				return e
			}
			result.RestoredTables, e = backup(ctx, db, result.Final)
			if e != nil {
				return fmt.Errorf("verify database: %w", e)
			}
			if result.RestoredTables < 1 {
				return errors.New("empty recovery")
			}
		}
		if rollback {
			for i := s.Waves; i >= 1; i-- {
				review, e := m.ReviewForStop(ctx, x.Batch, i)
				if e != nil {
					return e
				}
				if _, e = m.Move(ctx, cutover.Pause, review.Evidence); e != nil {
					return e
				}
				if !unauthorized(customers[i-1].Do(ctx, "GET", "/v1/account", nil, nil)) {
					return errors.New("session still valid during stop")
				}
				packet, e := m.Backfill(ctx, x.Batch, i)
				if e != nil {
					return e
				}
				if e = checkAdditions(packet, result.Rates[i-1]); e != nil {
					return e
				}
				proof, e := src.apply(ctx, packet)
				if e != nil {
					return fmt.Errorf("return: %w", e)
				}
				again, e := src.apply(ctx, packet)
				if e != nil {
					return e
				}
				if again != proof {
					return errors.New("duplicate backfill")
				}
				if _, e = m.Move(ctx, cutover.Return, proof); e != nil {
					return e
				}
				if e = src.finish(ctx, proof, true); e != nil {
					return e
				}
				result.Returned += proof.Count
			}
			return assertSource(ctx, oldDB, result.Final, true)
		}
		if _, e = m.Move(ctx, cutover.Retire, result.Final); e != nil {
			return e
		}
		if e = src.finish(ctx, result.Final, false); e != nil {
			return e
		}
		if e = src.locked(ctx, 1); e != nil {
			return e
		}
		if e = assertSource(ctx, oldDB, first, false); e != nil {
			return e
		}
		if e = customers[0].Do(ctx, "GET", "/v1/account", nil, nil); e != nil {
			return e
		}
		closed, e := m.Audit(ctx, x.Batch, 1)
		if e != nil {
			return e
		}
		if _, e = m.Move(ctx, cutover.Pause, closed); !errors.Is(e, cutover.ErrState) {
			return errors.New("retirement was reversible without reconciliation")
		}
		result.Archived = n
		return nil
	})
	result.Elapsed = time.Since(start).Milliseconds()
	return result, e
}

func assertSource(ctx context.Context, db *pgxpool.Pool, want cutover.Evidence, open bool) error {
	var count int
	var money, commission, traffic int64
	if e := db.QueryRow(ctx, `SELECT count(*),sum(balance),sum(commission),sum(used) FROM previous
  WHERE NOT credential_active AND entry_enabled=($1 AND NOT disabled) AND state=CASE WHEN $1 THEN 'open' ELSE 'archived' END`, open).Scan(&count, &money, &commission, &traffic); e != nil {
		return e
	}
	if count != want.Count || money != want.Balance || commission != want.Commission || traffic != want.Traffic {
		return cutover.ErrMismatch
	}
	return nil
}
