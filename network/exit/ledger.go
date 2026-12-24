package exit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

type Ledger struct {
	Dir    string
	Remote client.Client
	flush  sync.Mutex
}

// Record before upload. Interrupted uploads reuse the same batch ID on retry.
func (l *Ledger) Record(grant string, up, down int64) error {
	return l.record(grant, "", up, down)
}
func (l *Ledger) record(grant, entrance string, up, down int64) error {
	if up < 0 || down < 0 || up > 1<<50 || down > 1<<50 || grant == "" {
		return errors.New("invalid usage counters")
	}
	if up == 0 && down == 0 {
		return nil
	}
	if l.Dir == "" {
		return errors.New("meter spool directory missing")
	}
	if e := os.MkdirAll(l.Dir, 0700); e != nil {
		return e
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	u := api.Usage{Entrance: entrance, ID: hex.EncodeToString(nonce[:]), Grant: grant, Up: up, Down: down}
	dst := filepath.Join(l.Dir, u.ID+".json")
	f, e := os.OpenFile(dst+".tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if e = json.NewEncoder(f).Encode(u); e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if err := os.Rename(dst+".tmp", dst); err != nil {
		return err
	}
	dir, err := os.Open(l.Dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (l *Ledger) Flush(ctx context.Context) error {
	return l.upload(ctx, nil)
}

// A probe exercises the same write, fsync, read and upload path. Its isolated
// spool is never picked up by the background subscriber usage worker.
func (l *Ledger) check(ctx context.Context, token []byte, id string, up, down int64) error {
	if l.Dir == "" {
		return errors.New("meter spool directory missing")
	}
	if err := os.MkdirAll(l.Dir, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(l.Dir, ".check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	trial := &Ledger{Dir: dir, Remote: l.Remote}
	if err = trial.Record(id, up, down); err != nil {
		return err
	}
	return trial.upload(ctx, token)
}

func (l *Ledger) upload(ctx context.Context, permit []byte) error {
	l.flush.Lock()
	defer l.flush.Unlock()
	entries, e := os.ReadDir(l.Dir)
	if permit != nil && (e != nil || len(entries) != 1) {
		return errors.New("diagnostic usage batch missing")
	}
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	var damaged error
	for _, f := range entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		file := filepath.Join(l.Dir, f.Name())
		data, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		var u api.Usage
		if e = json.Unmarshal(data, &u); e != nil || f.Name() != u.ID+".json" {
			damaged = errors.New("invalid usage batch retained")
			continue
		}
		var response api.Result
		path := "/v1/agent/usage"
		var body any = u
		if permit != nil {
			path = "/v1/agent/diagnostic-usage"
			body = api.ProbeReceipt{Permit: permit, Usage: u}
		}
		if e = l.Remote.Do(ctx, "POST", path, body, &response); e != nil {
			return e
		}
		if !response.OK {
			return errors.New("missing usage receipt")
		}
		if e = os.Remove(file); e != nil {
			return e
		}
	}
	return damaged
}
