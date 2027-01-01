// Command fcboard-lab verifies a snapshot in an isolated, temporary
// PostgreSQL schema. There is deliberately no production mode.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/testenv"
)

func run() (err error) {
	full := len(os.Args) == 3 && os.Args[1] == "--rehearse"
	if len(os.Args) != 1 && !full {
		return errors.New("usage: fcboard-lab [--rehearse synthetic-inventory.json] < snapshot.json")
	}
	x, err := control.DecodeFCBoard(os.Stdin)
	if err != nil {
		return err
	}
	direct := x.Handoff != nil && x.Handoff.Direct
	if full && direct || !direct && full != (x.Handoff != nil) {
		return errors.New("a complete rehearsal needs both a reviewed handoff and an independent synthetic inventory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	pool, release, err := testenv.Open(ctx, os.Getenv("FCP_TEST_DB"))
	if err != nil {
		return errors.New("a loopback fcp_lab PostgreSQL instance is required")
	}
	defer func() {
		if release() != nil {
			err = errors.New("could not remove temporary lab schema")
		}
	}()
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return errors.New("no ephemeral signer")
	}
	key := make([]byte, 32)
	rand.Read(key)
	s := control.Server{DB: pool, Key: signer, Admin: testenv.Random(32), FCBoard: &control.FCBoardBridge{Key: key, GatewayKey: []byte(testenv.Random(32)), Until: time.Now().Add(90 * 24 * time.Hour).Unix()}}
	if s.Migrate(ctx) != nil {
		return errors.New("lab schema migration failed")
	}
	if full {
		if seedInventory(ctx, pool, os.Args[2]) != nil {
			return errors.New("invalid isolated line inventory")
		}
	}
	preview, e := s.ImportFCBoard(ctx, &x, false)
	if e != nil {
		if errors.Is(e, control.ErrFCBoardConflict) {
			_ = json.NewEncoder(os.Stdout).Encode(preview)
		}
		return errors.New("snapshot preflight failed")
	}
	var rows int
	if e := pool.QueryRow(ctx, "SELECT count(*) FROM fcboard_import").Scan(&rows); e != nil || rows != 0 {
		return errors.New("preview changed destination")
	}
	result, e := s.ImportFCBoard(ctx, &x, true)
	if e != nil || result.Replay || result.Users != preview.Users {
		return errors.New("lab import failed")
	}
	repeat, e := s.ImportFCBoard(ctx, &x, true)
	if e != nil || !repeat.Replay {
		return errors.New("idempotence check failed")
	}
	if s.Migrate(ctx) != nil {
		return errors.New("schema restart check failed")
	}
	output := map[string]any{"disposable_lab": true, "report": result, "replay_verified": true, "production_authorized": false, "complete_rehearsal": full}
	if direct {
		output["direct_groups"] = true
	}
	if full || direct {
		check, e := s.ReconcileFCBoard(ctx, &x)
		if e != nil || !check.Passed {
			return errors.New("failed readback after restart")
		}
		output["reconciliation"] = check
		output["synthetic_lines"] = full
	}
	return json.NewEncoder(os.Stdout).Encode(output)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
