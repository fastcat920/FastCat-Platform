package control

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/downloads"
	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
)

// Reports are derived data. Never let a new check replace a verified
// predecessor until every architecture passes, or write URLs into this table.
const downloadSchema = `
CREATE TABLE IF NOT EXISTS release_checks (
 deployment text NOT NULL, platform text NOT NULL, build bigint NOT NULL,
 revision bigint NOT NULL, status text NOT NULL DEFAULT 'pending',
 checked bigint NOT NULL DEFAULT 0, lease bigint NOT NULL DEFAULT 0, worker text NOT NULL DEFAULT '',
 PRIMARY KEY(deployment,platform,build),
 FOREIGN KEY(deployment,revision) REFERENCES release_history(deployment,revision),
 FOREIGN KEY(deployment,platform,build) REFERENCES release_builds(deployment,platform,build)
);`

const (
	checkTimeout = 22 * time.Minute
	recheckAge   = 12 * 60 * 60
	retryAge     = 10 * 60
	maxCheckAge  = 24 * 60 * 60
)

type distributionJob struct {
	revision int64
	release  remote.Release
}
type distributionState struct {
	head   int64
	public []api.WebDownload
	checks []api.WebCheck
	jobs   []distributionJob
}
type report struct {
	build, revision, checked, lease int64
	status, stamp, digest           string
	raw                             []byte
}

func fileStamp(r remote.Release) string {
	raw, _ := json.Marshal([]any{r.Version, r.Artifacts})
	return api.Hash(raw)
}

func (s *Server) publicDownloads(q *request) (any, error) {
	return s.publicFiles(q)
}
func (s *Server) publicFiles(ctx context.Context) ([]api.WebDownload, error) {
	c, err := panelCatalog(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	v, err := s.downloadState(ctx)
	if err != nil {
		return nil, err
	}
	files := []api.WebDownload{}
	for _, x := range v.public {
		if !c.Owns(x.Platform) {
			files = append(files, x)
		}
	}
	for _, r := range c.Releases {
		if r.Rollout == 0 {
			continue
		}
		// A trial must not replace the last public file. Never cross a pause or withdrawal.
		if r.Rollout < 10000 || r.Artifacts[0].Format == "testflight" {
			var prior remote.Catalog
			err := s.DB.QueryRow(ctx, `SELECT catalog FROM client_release_history h
 WHERE platform=$1 AND revision<$2 AND (action IN ('pause','stop','withdraw') OR EXISTS(
 SELECT 1 FROM jsonb_array_elements(h.catalog->'releases') AS x
 WHERE x->>'platform'=$1 AND x->>'rollout_bps'='10000' AND x->'artifacts'->0->>'format'<>'testflight'))
 ORDER BY revision DESC LIMIT 1`, r.Platform, c.Revision).Scan(&prior)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if err = prior.Validate(); err != nil {
				return nil, err
			}
			var stable remote.Release
			for _, prev := range prior.Releases {
				if prev.Platform == r.Platform && prev.Rollout == 10000 && prev.Build < r.Build {
					stable = prev
					break
				}
			}
			if stable.Platform == "" {
				continue
			}
			r = stable
		}
		x := api.WebDownload{Platform: r.Platform, Version: r.Version, Build: r.Build}
		for _, a := range r.Artifacts {
			x.Artifacts = append(x.Artifacts, api.WebArtifact(a))
		}
		files = append(files, x)
	}
	return files, nil
}
func (s *Server) downloadRedirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	files, err := s.publicFiles(r.Context())
	if err != nil {
		sendError(w, err)
		return
	}
	for _, x := range files {
		if x.Platform == r.PathValue("platform") {
			for _, a := range x.Artifacts {
				if a.Arch == r.PathValue("arch") {
					http.Redirect(w, r, a.URL, http.StatusFound)
					return
				}
			}
		}
	}
	http.NotFound(w, r)
}
func (s *Server) downloadStatus(q *request) (any, error) {
	v, e := s.downloadState(q)
	return v.checks, e
}

// Read one consistent snapshot even during rollout or platform withdrawal.
// Re-authenticate old and new documents. The web never exposes a raw manifest,
// an unchecked URL, or a stale file after its signature or verification expires.
func (s *Server) downloadState(ctx context.Context) (distributionState, error) {
	state := distributionState{public: []api.WebDownload{}, checks: []api.WebCheck{}}
	b := s.distribution.Load()
	if b == nil {
		return state, nil
	}
	now := time.Now()
	var head remote.Document
	saved := map[string][]report{}
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var raw []byte
		var digest string
		e := tx.QueryRow(ctx, "SELECT raw,digest,revision FROM release_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 1", b.Deployment).Scan(&raw, &digest, &state.head)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		d, e := b.Verify(raw, now)
		if e != nil || d.Revision != state.head || d.Digest() != digest {
			return nil
		}
		head = d
		// The last two successes cover both a full release and the previous
		// fallback. Keep only the most recent non-success for the operator view.
		rows, e := tx.Query(ctx, `WITH ranked AS (
 SELECT c.*,row_number() OVER(PARTITION BY platform,(status='ok') ORDER BY build DESC) AS rank
 FROM release_checks c WHERE c.deployment=$1
 )
 SELECT c.platform,c.build,c.revision,c.status,c.checked,c.lease,h.raw,h.digest,f.stamp
 FROM ranked c JOIN release_history h USING(deployment,revision)
 JOIN release_builds f USING(deployment,platform,build)
 WHERE c.rank<=CASE WHEN c.status='ok' THEN 2 ELSE 1 END ORDER BY c.build DESC`, b.Deployment)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			var v report
			if e := rows.Scan(&p, &v.build, &v.revision, &v.status, &v.checked, &v.lease, &v.raw, &v.digest, &v.stamp); e != nil {
				return e
			}
			saved[p] = append(saved[p], v)
		}
		return rows.Err()
	})
	if err != nil {
		return state, err
	}
	for _, target := range head.Releases {
		check := api.WebCheck{Platform: target.Platform, Status: "pending"}
		if target.Rollout < 10000 {
			check.Status = "rollout"
		} else if target.Artifacts[0].Format == "testflight" {
			check.Status = "beta"
		} else {
			state.jobs = append(state.jobs, distributionJob{head.Revision, target})
		}
		for _, v := range saved[target.Platform] {
			if v.build > target.Build || v.build == target.Build && target.Rollout < 10000 {
				continue
			}
			if v.build == target.Build {
				check.Status = v.status
				check.Checked = v.checked
				if v.lease > now.Unix() {
					check.Status = "checking"
				}
			}
			if v.status != "ok" {
				continue
			}
			var r remote.Release
			if v.build == target.Build {
				r = target
			} else {
				previous, err := b.Verify(v.raw, now)
				if err != nil || previous.Revision != v.revision || previous.Digest() != v.digest {
					continue
				}
				for _, item := range previous.Releases {
					if item.Platform == target.Platform && item.Build == v.build && item.Rollout == 10000 {
						r = item
						break
					}
				}
			}
			if r.Platform == "" || fileStamp(r) != v.stamp || r.Artifacts[0].Format == "testflight" {
				continue
			}
			if v.build != target.Build {
				state.jobs = append(state.jobs, distributionJob{v.revision, r})
			}
			if v.checked < now.Unix()-maxCheckAge || v.checked > now.Unix()+120 {
				if v.build == target.Build {
					check.Status = "expired"
				}
				continue
			}
			link := api.WebDownload{Platform: r.Platform, Version: r.Version, Build: r.Build}
			for _, a := range r.Artifacts {
				link.Artifacts = append(link.Artifacts, api.WebArtifact(a))
			}
			state.public = append(state.public, link)
			check.PublicVersion = r.Version
			check.PublicBuild = r.Build
			break
		}
		state.checks = append(state.checks, check)
	}
	return state, nil
}

// Claim a short-lived job in a transaction, then do the network I/O outside
// the transaction. The worker ID prevents a late result overwriting a retry.
func (s *Server) verifyDistribution(ctx context.Context, head int64, job distributionJob, tr http.RoundTripper) error {
	r := job.release
	deployment := s.distribution.Load().Deployment
	owner := id()
	claimed := false
	e := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62381114)"); e != nil {
			return e
		}
		var latest int64
		if e := tx.QueryRow(ctx, "SELECT max(revision) FROM release_history WHERE deployment=$1", deployment).Scan(&latest); e != nil {
			return e
		}
		if latest != head {
			return nil
		}
		now := time.Now().Unix()
		tag, e := tx.Exec(ctx, `INSERT INTO release_checks AS c(deployment,platform,build,revision,worker,lease)
 VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(deployment,platform,build) DO UPDATE
 SET worker=excluded.worker,lease=excluded.lease,revision=excluded.revision
 WHERE c.lease<=$7 AND (c.checked<=CASE WHEN c.status='ok' THEN $8::bigint ELSE $9::bigint END
 OR c.status<>'ok' AND c.revision<excluded.revision)`, deployment, r.Platform, r.Build, job.revision, owner, now+int64(checkTimeout/time.Second)+30, now, now-recheckAge, now-retryAge)
		claimed = tag.RowsAffected() == 1
		return e
	})
	if e != nil || !claimed {
		return e
	}
	attempt, cancel := context.WithTimeout(ctx, checkTimeout)
	status := downloads.Check(attempt, r, tr)
	cancel()
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer stop()
	if ctx.Err() != nil {
		_, e = s.DB.Exec(finish, "UPDATE release_checks SET worker='',lease=0 WHERE deployment=$1 AND platform=$2 AND build=$3 AND worker=$4", deployment, r.Platform, r.Build, owner)
		return e
	}
	_, e = s.DB.Exec(finish, `UPDATE release_checks SET status=$5,checked=$6,worker='',lease=0
 WHERE deployment=$1 AND platform=$2 AND build=$3 AND worker=$4`, deployment, r.Platform, r.Build, owner, status, time.Now().Unix())
	return e
}

// VerifyDownloads can run independently on multiple replicas. Limit concurrent
// streams so one slow download cannot stall checks on every other platform.
func (s *Server) VerifyDownloads(ctx context.Context, tr http.RoundTripper) error {
	state, e := s.downloadState(ctx)
	if e != nil {
		return e
	}
	if tr == nil {
		t := downloads.Transport()
		defer t.CloseIdleConnections()
		tr = t
	}
	slots := make(chan struct{}, 3)
	errs := make(chan error, len(state.jobs))
	var wg sync.WaitGroup
	for _, job := range state.jobs {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			if e := s.verifyDistribution(ctx, state.head, job, tr); e != nil {
				errs <- e
			}
		})
	}
	wg.Wait()
	close(errs)
	return <-errs
}

func (s *Server) RunDownloads(ctx context.Context) {
	if s.distribution.Load() == nil {
		return
	}
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	// A new signature can supersede a large transfer. Stop it promptly.
	for {
		check, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if e := s.TrackJob(check, "下载地址验证", 60, func() error { return s.VerifyDownloads(check, nil) }); e != nil && check.Err() == nil {
				log.Printf("download verification unavailable (%T)", e)
			}
		}()
		select {
		case <-done:
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-s.downloadWake:
			case <-timer.C:
			}
		case <-ctx.Done():
			cancel()
			<-done
			return
		case <-s.downloadWake:
			cancel()
			<-done
		}
	}
}
