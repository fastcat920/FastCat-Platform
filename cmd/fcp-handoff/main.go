// Command fcp-handoff is an offline import and ownership tool. It never
// contacts a source deployment, cloud account, payment provider or agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var usage = errors.New("use review-access, check, stage, audit, review-stop, open, pause, resume, export-return, hand_back or retire_source")

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if e := run(ctx, os.Args[1:], os.Getenv("FCP_HANDOFF_DB"), os.Stdin, os.Stdout); e != nil {
		var pg *pgconn.PgError
		switch {
		case errors.Is(e, usage), errors.Is(e, cutover.ErrManifest), errors.Is(e, cutover.ErrMismatch), errors.Is(e, cutover.ErrState), errors.Is(e, cutover.ErrHold):
			fmt.Fprintln(os.Stderr, e)
		case errors.As(e, &pg):
			fmt.Fprintln(os.Stderr, "database operation failed, SQLSTATE", pg.Code)
		default:
			fmt.Fprintln(os.Stderr, "check input, isolated database, credentials and schema")
		}
		os.Exit(1)
	}
}
func open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	// Deliberately require a local connection, e.g. a private loopback tunnel.
	if dsn == "" {
		return nil, usage
	}
	cfg, e := pgxpool.ParseConfig(dsn)
	if e != nil || !net.ParseIP(cfg.ConnConfig.Host).IsLoopback() {
		return nil, usage
	}
	for _, f := range cfg.ConnConfig.Fallbacks {
		if !net.ParseIP(f.Host).IsLoopback() {
			return nil, usage
		}
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}
func run(ctx context.Context, args []string, dsn string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return usage
	}
	action := args[0]
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	batch := fs.String("batch", "", "batch identifier")
	wave := fs.Int("wave", 0, "wave, defaults to whole batch for audit")
	approve := fs.String("approve", "", "independently confirmed logical digest")
	drained := fs.Bool("drained", false, "writer frozen and payments, withdrawals and usage drained")
	verified := fs.Bool("restored", false, "recovery test and change window confirmed")
	readback := fs.String("read-back", "", "business records read back independently from previous destination")
	path := fs.String("out", "", "new private file for hand-back entries")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return usage
	}
	var x cutover.Export
	var summary cutover.Summary
	var receipt cutover.Evidence
	enc := json.NewEncoder(out)
	switch action {
	case "stage", "check", "review-access":
		raw, e := io.ReadAll(io.LimitReader(in, cutover.MaxSize+1))
		if e != nil {
			return e
		}
		if action == "review-access" {
			if strictjson.Decode(raw, &x, cutover.MaxSize) != nil {
				return cutover.ErrManifest
			}
			report, e := x.ReviewAccess()
			if e != nil {
				return e
			}
			if e = enc.Encode(report); e != nil {
				return e
			}
			if len(report.Issues) > 0 {
				return cutover.ErrHold
			}
			return nil
		}
		x, summary, e = cutover.Parse(raw)
		if e != nil {
			return e
		}
		if action == "check" {
			return enc.Encode(summary)
		}
		if !*drained || *approve != summary.Digest {
			return cutover.ErrHold
		}
	case "audit", "review-stop", "export-return":
		if *batch == "" || action == "export-return" && (*wave < 1 || *path == "") {
			return usage
		}
	case "open", "pause", "resume", "hand_back", "retire_source":
		data, e := io.ReadAll(io.LimitReader(in, 4097))
		if e != nil {
			return e
		}
		if strictjson.Decode(data, &receipt, 4096) != nil || receipt.Digest != *approve || receipt.Batch != *batch || receipt.Wave != *wave {
			return cutover.ErrState
		}
		if !*drained || action == "retire_source" && !*verified || action == "hand_back" && *readback == "" {
			return cutover.ErrHold
		}
	default:
		return usage
	}
	db, e := open(ctx, dsn)
	if e != nil {
		return e
	}
	defer db.Close()
	m := cutover.Manager{DB: db}
	switch action {
	case "stage":
		receipt, e = m.Stage(ctx, x, *approve)
	case "audit":
		receipt, e = m.Audit(ctx, *batch, *wave)
	case "review-stop":
		b, err := m.ReviewForStop(ctx, *batch, *wave)
		receipt = b.Evidence
		e = err
	case "export-return":
		b, err := m.Backfill(ctx, *batch, *wave)
		if err != nil {
			return err
		}
		if e = b.Recheck(); e != nil {
			return e
		}
		if b.Digest != *approve {
			return cutover.ErrState
		}
		// Keep customer data off diagnostic output. Never overwrite an existing export.
		f, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		fenc := json.NewEncoder(f)
		for _, row := range b.Rows {
			if e = fenc.Encode(row.Data); e != nil {
				break
			}
		}
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return e
		}
		receipt = b.Evidence
	default:
		if action == "hand_back" {
			file, err := os.Open(*readback)
			if err != nil {
				return err
			}
			defer file.Close()
			if e = receipt.VerifyReturn(file); e != nil {
				return e
			}
		}
		receipt, e = m.Move(ctx, cutover.Action(action), receipt)
	}
	if e != nil {
		return e
	}
	return enc.Encode(receipt)
}
