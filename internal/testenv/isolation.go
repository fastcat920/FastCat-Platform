// Package testenv confines integration fixtures to disposable schemas on loopback.
package testenv

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"time"
)

func Random(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

func Open(ctx context.Context, dsn string) (*pgxpool.Pool, func() error, error) {
	cfg, e := pgxpool.ParseConfig(dsn)
	if e != nil || dsn == "" || cfg.ConnConfig.Database != "fcp_lab" || !net.ParseIP(cfg.ConnConfig.Host).IsLoopback() || len(cfg.ConnConfig.Fallbacks) > 1 {
		return nil, nil, errors.New("requires local fcp_lab")
	}
	for _, a := range cfg.ConnConfig.Fallbacks {
		if !net.ParseIP(a.Host).IsLoopback() {
			return nil, nil, errors.New("nonlocal fallback")
		}
	}
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		return nil, nil, e
	}
	schema := "accept_" + Random(10)
	if _, e = pool.Exec(ctx, "CREATE SCHEMA "+schema); e != nil {
		pool.Close()
		return nil, nil, e
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, e := pgxpool.NewWithConfig(ctx, cfg)
	cleanup := func() error {
		if db != nil {
			db.Close()
		}
		defer pool.Close()
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, e := pool.Exec(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE")
		return e
	}
	if e != nil {
		return nil, nil, errors.Join(e, cleanup())
	}
	return db, cleanup, nil
}
