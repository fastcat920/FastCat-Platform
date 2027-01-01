package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"fastcat.local/platform/internal/strictjson"
	"fastcat.local/platform/internal/testenv"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The CLI never accepts a target DSN, network endpoint, credentials or DDL.
// This is a second synthetic input, not derived from the requested bindings.
func seedInventory(ctx context.Context, p *pgxpool.Pool, path string) error {
	var input struct {
		Kind  string `json:"kind"`
		Lines []struct {
			ID      string `json:"line_id"`
			Rate    int64  `json:"rate_bp"`
			Enabled bool   `json:"enabled"`
		} `json:"lines"`
	}
	invalid := errors.New("invalid line fixture")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return invalid
	}
	file, e := os.Open(path)
	if e != nil {
		return e
	}
	defer file.Close()
	raw, e := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if e != nil || strictjson.Decode(raw, &input, 1<<20) != nil || input.Kind != "synthetic-loopback" || len(input.Lines) < 1 || len(input.Lines) > 10000 {
		return invalid
	}
	ident := regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")
	if _, e = p.Exec(ctx, "INSERT INTO agents(id,secret_hash) VALUES('mock-exit',$1)", testenv.Random(32)); e != nil {
		return e
	}
	for i, v := range input.Lines {
		if !ident.MatchString(v.ID) || v.Rate < 100 || v.Rate > 100000 {
			return invalid
		}
		if _, e = p.Exec(ctx, `INSERT INTO lines(id,name,address,server_name,agent_id,enabled,rate_bp)
        VALUES($1,$1,$2,'example.invalid','mock-exit',$3,$4)`, v.ID, fmt.Sprintf("127.0.0.1:%d", 35000+i), v.Enabled, v.Rate); e != nil {
			return e
		}
	}
	return nil
}
