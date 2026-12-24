package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// Each target is an operator-provided mount, keyed by the inventory resource
// ID. No API operation accepts a directory, upload URL, or a document body.
func (s *Server) ConfigureMirrors(raw string) error {
	if raw == "" {
		return nil
	}
	entries := map[string]string{}
	if json.Unmarshal([]byte(raw), &entries) != nil || len(entries) > 32 {
		return bad
	}
	seen := map[string]bool{}
	for key, path := range entries {
		if !resourceID.MatchString(key) || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || seen[path] {
			return bad
		}
		seen[path] = true
	}
	s.mirrorDirs = entries
	return nil
}

func (s *Server) mirrorStatus(ctx context.Context, tx pgx.Tx, v *api.Inventory) error {
	b := s.distribution.Load()
	deployment := ""
	if b != nil {
		deployment = b.Deployment
		if e := tx.QueryRow(ctx, "SELECT coalesce(max(revision),0) FROM release_history WHERE deployment=$1", deployment).Scan(&v.Publication); e != nil {
			return e
		}
	}
	rows, e := tx.Query(ctx, `SELECT r.id,r.spec->>'account',r.spec->>'name',coalesce(m.revision,0),'fastcat.json',coalesce(m.state,'pending'),coalesce(m.checked,0)
 FROM resource_jobs r LEFT JOIN LATERAL (SELECT revision,state,checked FROM mirror_events WHERE job=r.id AND deployment=$1 ORDER BY seq DESC LIMIT 1) m ON true
 WHERE r.state='active' AND r.spec->>'kind'='bucket' ORDER BY r.id`, deployment)
	if e != nil {
		return e
	}
	v.Mirrors, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.MirrorReceipt])
	for i, m := range v.Mirrors {
		if s.mirrorDirs[m.Resource] == "" {
			v.Mirrors[i].State = "unconfigured"
		} else if v.Publication == 0 || m.Revision != v.Publication {
			v.Mirrors[i].State = "pending"
		}
	}
	return e
}

func matchesMirror(root *os.Root, raw []byte) bool {
	info, e := root.Lstat("fastcat.json")
	if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(raw)) {
		return false
	}
	f, e := root.Open("fastcat.json")
	if e != nil {
		return false
	}
	defer f.Close()
	got, e := io.ReadAll(io.LimitReader(f, 262145))
	return e == nil && bytes.Equal(got, raw)
}
func deliverObject(dir string, raw []byte, write bool) string {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return "unreachable"
	}
	defer root.Close()
	if matchesMirror(root, raw) {
		return "synced"
	}
	if !write {
		return "mismatch"
	}
	name := ".fastcat-" + id()
	temp, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if e != nil {
		return "failed"
	}
	defer root.Remove(name)
	_, e = temp.Write(raw)
	if e == nil {
		e = temp.Sync()
	}
	if err := temp.Close(); e != nil || err != nil {
		return "failed"
	}
	if root.Rename(name, "fastcat.json") != nil {
		return "failed"
	}
	if !matchesMirror(root, raw) {
		return "mismatch"
	}
	return "synced"
}
func (s *Server) verifyMirror(ctx context.Context, job, actor string, write bool) (api.MirrorReceipt, error) {
	v := api.MirrorReceipt{Resource: job, Object: "fastcat.json", Updated: time.Now().Unix()}
	b := s.distribution.Load()
	if b == nil || s.mirrorDirs[job] == "" {
		return v, conflict
	}
	e := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Serialise dispatches per target, then re-read the most recent release.
		// A concurrent deployment can leave a pending copy, but never a false
		// success for its newer revision.
		if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,912))", job); e != nil {
			return e
		}
		var data []byte
		var digest string
		e := tx.QueryRow(ctx, `SELECT j.spec->>'account',j.spec->>'name',r.raw,r.digest,r.revision FROM resource_jobs j CROSS JOIN release_history r
   WHERE j.id=$1 AND j.state='active' AND j.spec->>'kind'='bucket' AND r.deployment=$2 ORDER BY r.revision DESC LIMIT 1`, job, b.Deployment).Scan(&v.Account, &v.Bucket, &data, &digest, &v.Revision)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		d, e := b.Verify(data, time.Now())
		if e != nil || v.Revision != d.Revision || d.Digest() != digest {
			v.State = "invalid"
		} else {
			v.State = deliverObject(s.mirrorDirs[job], data, write)
		}
		_, e = tx.Exec(ctx, `INSERT INTO mirror_events(job,deployment,revision,state,actor,checked) VALUES($1,$2,$3,$4,$5,$6)`, job, b.Deployment, v.Revision, v.State, actor, v.Updated)
		return e
	})
	return v, e
}
func (s *Server) syncMirrors(ctx context.Context) {
	if len(s.mirrorDirs) == 0 || s.distribution.Load() == nil {
		return
	}
	for job := range s.mirrorDirs {
		if ctx.Err() != nil {
			return
		}
		_, _ = s.verifyMirror(ctx, job, "system", true)
	}
}
func (s *Server) mirrorAction(q *request) (any, error) {
	var req struct {
		Action string `json:"action"`
	}
	if q.decode(&req) != nil || req.Action != "check" && req.Action != "retry" {
		return nil, bad
	}
	return s.verifyMirror(q, q.r.PathValue("id"), q.staff.ID, req.Action == "retry")
}
