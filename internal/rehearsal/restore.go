//go:build fcplab

package rehearsal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/testenv"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Restore runs only in a disposable PG 17 container with a private tmpfs.
// The input schema is allocated by testenv.Open. Only a new, randomly named
// recovery database is created. The entire container is discarded on exit.
func Restore(ctx context.Context, db *pgxpool.Pool, want cutover.Evidence) (int, error) {
	cfg := db.Config()
	schema := cfg.ConnConfig.RuntimeParams["search_path"]
	if !regexp.MustCompile(`^accept_[0-9a-f]{20}$`).MatchString(schema) || cfg.ConnConfig.Host != "127.0.0.1" || cfg.ConnConfig.Port != 5432 || cfg.ConnConfig.User != "postgres" || cfg.ConnConfig.Password != "" || cfg.ConnConfig.Database != "fcp_lab" || os.Getenv("FCP_DRILL_TMPFS") != "yes" {
		return 0, errors.New("requires isolated backup container")
	}
	dir, e := os.MkdirTemp("", "restore-test-")
	if e != nil {
		return 0, e
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "snapshot.dump")
	dest := "recovery_" + testenv.Random(8)
	run := func(name string, args ...string) error {
		c := exec.CommandContext(ctx, name, args...)
		c.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "PGHOST=127.0.0.1", "PGPORT=5432", "PGUSER=postgres", "PGCONNECT_TIMEOUT=5", "PGSSLMODE=disable", "LC_ALL=C"}
		if e := c.Run(); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		return nil
	}
	var expected []string
	e = pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var snapshot string
		if err := tx.QueryRow(ctx, "SELECT pg_export_snapshot()").Scan(&snapshot); err != nil {
			return err
		}
		// Use the same transaction snapshot for the dump and the original checksum,
		// including servers that are still receiving heartbeat requests.
		if err := run("pg_dump", "--format=custom", "--no-owner", "--no-privileges", "--schema="+schema, "--snapshot="+snapshot, "--file="+path, "fcp_lab"); err != nil {
			return err
		}
		var err error
		expected, err = inventory(ctx, tx, schema)
		return err
	})
	if e != nil {
		return 0, e
	}
	if e = run("createdb", "--template=template0", dest); e != nil {
		return 0, e
	}
	if e = run("pg_restore", "--exit-on-error", "--no-owner", "--no-privileges", "--single-transaction", "--dbname="+dest, path); e != nil {
		return 0, e
	}
	cfg.ConnConfig.Database = dest
	recovery, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		return 0, e
	}
	defer recovery.Close()
	var actual []string
	e = pgx.BeginTxFunc(ctx, recovery, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		actual, err = inventory(ctx, tx, schema)
		return err
	})
	if e != nil {
		return 0, e
	}
	if !slices.Equal(actual, expected) || len(expected) < 30 {
		return 0, errors.New("table or sequence contents changed during restore")
	}
	m := cutover.Manager{DB: recovery}
	got, e := m.Audit(ctx, want.Batch, 0)
	if e != nil {
		return 0, e
	}
	if got != want {
		return 0, errors.New("restored member balances differ")
	}
	// Verify the restored triggers and procedures as well as the data.
	w, e := m.Audit(ctx, want.Batch, 1)
	if e != nil {
		return 0, e
	}
	if w, e = m.Move(ctx, cutover.Pause, w); e != nil {
		return 0, e
	}
	if _, e = recovery.Exec(ctx, "UPDATE accounts SET balance=0 WHERE id IN(SELECT account_id FROM handover_members WHERE wave=1)"); e == nil {
		return 0, errors.New("write fence not restored")
	}
	if _, e = m.Move(ctx, cutover.Resume, w); e != nil {
		return 0, e
	}
	return len(actual), nil
}

// Compare count and row hashes in stable order. Rows never leave Postgres.
func inventory(ctx context.Context, tx pgx.Tx, schema string) ([]string, error) {
	rows, e := tx.Query(ctx, `SELECT c.relname, c.relkind='S' FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
  WHERE n.nspname=$1 AND c.relkind IN ('r','S') ORDER BY c.relname`, schema)
	if e != nil {
		return nil, e
	}
	type object struct {
		Name     string
		Sequence bool
	}
	names, e := pgx.CollectRows(rows, pgx.RowToStructByPos[object])
	if e != nil {
		return nil, e
	}
	var out []string
	for _, object := range names {
		name := object.Name
		var proof string
		table := pgx.Identifier{schema, name}.Sanitize()
		if object.Sequence {
			// PostgreSQL may rebuild sequence preallocation. Only the persisted
			// next-value semantics must match, not the WAL bookkeeping.
			e = tx.QueryRow(ctx, `SELECT last_value::text||':'||is_called::text FROM `+table).Scan(&proof)
		} else {
			e = tx.QueryRow(ctx, `SELECT count(*)::text||':'||coalesce(encode(sha256(convert_to(string_agg(row_hash,'' ORDER BY row_hash),'UTF8')),'hex'),'empty')
    FROM (SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') AS row_hash FROM `+table+` t) as q`).Scan(&proof)
		}
		if e != nil {
			return nil, e
		}
		out = append(out, name+"="+proof)
	}
	return out, nil
}
