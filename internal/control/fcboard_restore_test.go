package control_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/testenv"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// No host backup files. Only exercise PG17 on a specifically labelled
// disposable tmpfs instance, and restore into *new* databases on that instance.
type fcRestoreLab struct {
	id, schema string
	fixture    *fixture
}

func (l fcRestoreLab) exec(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", l.id}, args...)...)
	cmd.Stdin = bytes.NewReader(input)
	return cmd.Output()
}

func fcCheckLab(t *testing.T, f *fixture) fcRestoreLab {
	t.Helper()
	id := os.Getenv("FCP_MIGRATION_CONTAINER")
	if id == "" {
		t.Skip("requires an isolated, labelled PG17 tmpfs container")
	}
	expected := os.Getenv("FCP_MIGRATION_LABEL")
	cfg := f.db.Config().ConnConfig
	schema := cfg.RuntimeParams["search_path"]
	if !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(id) ||
		!regexp.MustCompile("^[a-zA-Z0-9_-]{8,64}$").MatchString(expected) ||
		!regexp.MustCompile("^accept_[0-9a-f]{20}$").MatchString(schema) ||
		cfg.Host != "127.0.0.1" || cfg.Database != "fcp_lab" ||
		!strings.HasPrefix(os.Getenv("DOCKER_HOST"), "unix:///") || os.Getenv("DOCKER_CONTEXT") != "" {
		t.Fatal("restore requires isolated loopback settings")
	}
	ctx := t.Context()
	data, e := exec.CommandContext(ctx, "docker", "inspect", "--format",
		`{{.Id}} {{.Config.Image}} {{index .Config.Labels "fc.migration"}} {{index .HostConfig.Tmpfs "/var/lib/postgresql/data"}}`, id).Output()
	must(t, e)
	if !strings.HasPrefix(string(data), id+" postgres:17-alpine "+expected+" rw,") {
		t.Fatal("backup lab container identity or tmpfs mismatch")
	}
	lab := fcRestoreLab{id, schema, f}
	var sid string
	must(t, f.db.QueryRow(ctx, "SELECT system_identifier::text FROM pg_control_system()").Scan(&sid))
	inside, e := lab.exec(ctx, nil, "psql", "-X", "-U", "postgres", "-d", "fcp_lab", "-Atc", "SELECT system_identifier::text FROM pg_control_system()")
	must(t, e)
	if sid == "" || sid != strings.TrimSpace(string(inside)) {
		t.Fatal("database identity mismatch")
	}
	return lab
}

// Same proof format as internal/rehearsal/restore.go. Tables include duplicate
// rows, sequences include whether their last value has been issued.
func fcLabProof(ctx context.Context, tx pgx.Tx, schema string) ([]string, error) {
	rows, e := tx.Query(ctx, `SELECT c.relname, c.relkind='S' FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
      WHERE n.nspname=$1 AND c.relkind IN ('r','S') ORDER BY c.relname`, schema)
	if e != nil {
		return nil, e
	}
	type object struct {
		Name     string
		Sequence bool
	}
	objects, e := pgx.CollectRows(rows, pgx.RowToStructByPos[object])
	if e != nil {
		return nil, e
	}
	var out []string
	for _, o := range objects {
		table := pgx.Identifier{schema, o.Name}.Sanitize()
		sql := `SELECT count(*)::text||':'||coalesce(encode(sha256(convert_to(string_agg(h,'' ORDER BY h),'UTF8')),'hex'),'empty')
                FROM (SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') AS h FROM ` + table + ` t) q`
		if o.Sequence {
			sql = `SELECT last_value::text||':'||is_called::text FROM ` + table
		}
		var value string
		if e = tx.QueryRow(ctx, sql).Scan(&value); e != nil {
			return nil, e
		}
		out = append(out, o.Name+"="+value)
	}
	return out, nil
}

type fcLabArchive struct {
	data  []byte
	proof []string
}

func (l fcRestoreLab) backup(t *testing.T) fcLabArchive {
	ctx := t.Context()
	var a fcLabArchive
	must(t, pgx.BeginTxFunc(ctx, l.fixture.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var snapshot string
		if e := tx.QueryRow(ctx, "SELECT pg_export_snapshot()").Scan(&snapshot); e != nil {
			return e
		}
		var e error
		a.data, e = l.exec(ctx, nil, "pg_dump", "-U", "postgres", "--no-owner", "--no-privileges", "--format=custom", "--schema="+l.schema, "--snapshot="+snapshot, "fcp_lab")
		if e != nil {
			return e
		}
		a.proof, e = fcLabProof(ctx, tx, l.schema)
		return e
	}))
	if !bytes.HasPrefix(a.data, []byte("PGDMP")) || len(a.proof) < 100 {
		t.Fatal("incomplete archive")
	}
	return a
}

func (l fcRestoreLab) restore(t *testing.T, a fcLabArchive) *control.Server {
	ctx := t.Context()
	name := "recovery_" + testenv.Random(10)
	_, e := l.exec(ctx, nil, "createdb", "-U", "postgres", name)
	must(t, e)
	t.Cleanup(func() {
		release, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := l.exec(release, nil, "dropdb", "-U", "postgres", name); err != nil {
			t.Error("cannot release lab recovery database", err)
		}
	})
	_, e = l.exec(ctx, a.data, "pg_restore", "-U", "postgres", "-d", name, "--exit-on-error", "--single-transaction", "--no-owner", "--no-privileges")
	must(t, e)
	cfg := l.fixture.db.Config()
	cfg.ConnConfig.Database = name
	db, e := pgxpool.NewWithConfig(ctx, cfg)
	must(t, e)
	t.Cleanup(db.Close)
	var actual []string
	must(t, pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		actual, e = fcLabProof(ctx, tx, l.schema)
		return e
	}))
	if !slices.Equal(a.proof, actual) {
		t.Fatal("archive differs from original")
	}
	source := l.fixture.svc
	return &control.Server{DB: db, FCBoard: source.FCBoard, Admin: source.Admin, Key: source.Key}
}

func TestFCBoardHandoffRestore(t *testing.T) {
	ctx := t.Context()
	f := migrationFixture(t)
	lab := fcCheckLab(t, f)
	prepareHandoffLines(t, f)
	x, _ := handoffSnapshot(t, f)
	before := lab.backup(t)
	_, e := f.svc.ImportFCBoard(ctx, &x, true)
	must(t, e)
	after := lab.backup(t)
	if slices.Equal(before.proof, after.proof) {
		t.Fatal("backup did not change")
	}
	// Simulate a detected post-copy loss on the disposable working instance.
	_, e = f.db.Exec(ctx, "DELETE FROM fcboard_batches WHERE opening")
	must(t, e)
	if r, e := f.svc.ReconcileFCBoard(ctx, &x); e == nil || r.Passed || !slices.Contains(r.Failures, "batch_receipts") {
		t.Fatal("missing receipt not detected")
	}
	recovered := lab.restore(t, after)
	verify := func(s *control.Server) {
		r, e := s.ReconcileFCBoard(ctx, &x)
		if e != nil || !r.Passed {
			t.Fatal("cold readback", r, e)
		}
	}
	verify(recovered)
	replay, e := recovered.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if !replay.Replay {
		t.Fatal("restored receipts not idempotent")
	}
	rollback := lab.restore(t, before)
	var accounts, jobs, entries int
	must(t, rollback.DB.QueryRow(ctx, "SELECT (SELECT count(*) FROM accounts),(SELECT count(*) FROM fcboard_import),(SELECT count(*) FROM orders)").Scan(&accounts, &jobs, &entries))
	if accounts != 1 || jobs != 0 || entries != 0 {
		t.Fatal("opening restore did not reproduce original target")
	}
	rebuilt, e := rollback.ImportFCBoard(ctx, &x, true)
	must(t, e)
	if rebuilt.Replay {
		t.Fatal("pre-import backup already had a migration stamp")
	}
	verify(rollback)
	t.Logf("restored pre/post snapshots with %d/%d matching tables and sequences, rebuilt and verified", len(before.proof), len(after.proof))
}
