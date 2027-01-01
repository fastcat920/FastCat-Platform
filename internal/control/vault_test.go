package control

import (
	"context"
	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestVaultRestore(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated PostgreSQL required")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if pool.Config().ConnConfig.Database != "fcp_lab" || pool.Config().ConnConfig.Host != "127.0.0.1" {
		t.Fatal("lab only")
	}
	_, e = pool.Exec(ctx, "CREATE TABLE backup_probe AS SELECT 37 AS marker")
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DROP TABLE backup_probe")
	priv, _ := age.GenerateX25519Identity()
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	t.Setenv("FCP_BACKUP_DIR", dir)
	t.Setenv("FCP_BACKUP_RECIPIENT", priv.Recipient().String())
	s := Server{DB: pool}
	sum, n, e := s.dumpVault(ctx, "test")
	if e != nil || sum == "" || n == 0 {
		t.Fatal(e)
	}
	f, _ := os.Open(vaultPath("test"))
	defer f.Close()
	plain, e := age.Decrypt(f, priv)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, "CREATE DATABASE vault_restore"); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DROP DATABASE vault_restore")
	target := strings.Replace(dsn, "/fcp_lab", "/vault_restore", 1)
	cmd := exec.CommandContext(ctx, "pg_restore", "--exit-on-error", "-d", target)
	cmd.Stdin = plain
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("restore %v %.200s", e, out)
	}
	dest, e := pgxpool.New(ctx, target)
	if e != nil {
		t.Fatal(e)
	}
	defer dest.Close()
	var marker int
	if dest.QueryRow(ctx, "SELECT marker FROM backup_probe").Scan(&marker) != nil || marker != 37 {
		t.Fatal("restore mismatch")
	}
	v := vaultConfig{At: "03:00"}
	if v.next(time.Unix(0, 0)).Unix() != 19*3600 {
		t.Fatal("schedule")
	}
}

func TestVaultFrequency(t *testing.T) {
	late := vaultConfig{Hours: 6, At: "23:00"}
	midnight := time.Date(2026, 1, 6, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	if late.next(midnight).Sub(midnight) != 5*time.Hour {
		t.Fatal("midnight rollover")
	}
	if (vaultConfig{Hours: 168, At: "03:00"}).next(midnight).Sub(midnight) != 147*time.Hour {
		t.Fatal("next Monday")
	}
	now := time.Date(2026, 1, 5, 2, 30, 0, 0, time.FixedZone("CST", 8*3600))
	for _, tc := range []struct{ hours, minutes int }{{0, 30}, {1, 30}, {3, 30}, {6, 30}, {12, 30}, {24, 30}, {168, 30}} {
		v := vaultConfig{Hours: tc.hours, At: "03:00"}
		next := v.next(now)
		if next.Sub(now) != time.Duration(tc.minutes)*time.Minute || v.next(next).Sub(next) != v.interval() || !v.next(next.Add(v.interval()-time.Second)).Equal(next.Add(v.interval())) {
			t.Fatal(tc.hours, next)
		}
	}
}
func TestVaultQueue(t *testing.T) {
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
		t.Fatal("lab only")
	}
	// A prior run may have already claimed today's schedule. Keep the queue private.
	schema := "vault_queue_" + id()
	if _, e = pool.Exec(ctx, "CREATE SCHEMA "+schema); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e = pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	if _, e = pool.Exec(ctx, vaultSchema+jobSchema); e != nil {
		t.Fatal(e)
	}
	priv, _ := age.GenerateX25519Identity()
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	t.Setenv("FCP_BACKUP_DIR", dir)
	t.Setenv("FCP_BACKUP_RECIPIENT", priv.Recipient().String())
	s := Server{DB: pool}
	if _, e = pool.Exec(ctx, `UPDATE backup_settings SET config='{"at":"03:00","enabled":true,"keep":1,"days":30,"targets":[]}'`); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = s.vaultTick(ctx); e != nil {
			t.Fatal(e)
		}
	}
	var k string
	if e = pool.QueryRow(ctx, "SELECT id FROM backups WHERE status='done' AND local").Scan(&k); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, "UPDATE backups SET status='verify'"); e != nil {
		t.Fatal(e)
	}
	if e = s.vaultTick(ctx); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(vaultPath(k), []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	pool.Exec(ctx, "UPDATE backups SET status='verify'")
	if e = s.vaultTick(ctx); e == nil {
		t.Fatal("corruption missed")
	}
	var n int
	if pool.QueryRow(ctx, "SELECT count(*) FROM backups").Scan(&n) != nil || n != 1 {
		t.Fatal("duplicate run")
	}
}
