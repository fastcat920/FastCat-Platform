package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/downloads"
	"fastcat.local/platform/internal/strictjson"
	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
)

func (s *Server) releaseRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/releases/links", s.wrap(s.publicDownloads, "admin"))
	m.HandleFunc("GET /v1/admin/releases/studio", s.wrap(s.releaseStudio, "admin"))
	m.HandleFunc("POST /v1/admin/releases/apply", s.wrap(s.applyRelease, "admin"))
	m.HandleFunc("POST /v1/account/release-report", s.wrap(s.releaseReport, "device"))
	m.HandleFunc("GET /v1/public/downloads/{platform}/{arch}", s.downloadRedirect)
}

func panelCatalog(ctx context.Context, db rowsReader) (remote.Catalog, error) {
	c := remote.Catalog{Managed: []string{}, Releases: []remote.Release{}}
	err := db.QueryRow(ctx, "SELECT catalog FROM client_release_history ORDER BY revision DESC LIMIT 1").Scan(&c)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	return c, c.Validate()
}

func (s *Server) releaseStudio(q *request) (any, error) {
	c, err := panelCatalog(q, s.DB)
	if err != nil {
		return nil, err
	}
	history, err := projection(q, s.DB, "SELECT revision,platform,action,published,version,build FROM client_release_history ORDER BY revision DESC LIMIT 30")
	if err != nil {
		return nil, err
	}
	stats, err := s.releaseStats(q, remote.PanelDeployment)
	if err != nil {
		return nil, err
	}
	plans, err := projection(q, s.DB, `SELECT id,platform,build,release->>'version' AS version,due,problem FROM desktop_release_schedule ORDER BY due`)
	if err != nil {
		return nil, err
	}
	issues, err := projection(q, s.DB, `SELECT platform,build,step,recorded,count(*) AS devices FROM (
 SELECT platform,build,step,max(recorded) OVER (PARTITION BY platform,build,step) AS recorded FROM desktop_update_events WHERE deployment=$1 AND step IN ('install_failed','download_failed','rollback','restore_failed')) x GROUP BY 1,2,3,4 ORDER BY recorded DESC LIMIT 50`, remote.PanelDeployment)
	if err != nil {
		return nil, err
	}
	pause, err := projection(q, s.DB, `SELECT h.platform,h.build,CASE WHEN h.action='pause' THEN '管理员手动暂停' ELSE coalesce(nullif(e.fields->>'reason',''),'健康检查触发暂停') END reason
FROM (SELECT DISTINCT ON (platform) platform,action,revision,build FROM client_release_history ORDER BY platform,revision DESC) h
LEFT JOIN notification_events e ON e.kind='desktop.alert' AND e.target='' AND e.ref='stop/'||h.revision::text
WHERE h.action IN ('pause','stop')`)
	if err != nil {
		return nil, err
	}
	return map[string]any{"paused": pause, "scheduled": plans, "exceptions": issues, "auto_available": s.DesktopUpdateKey != "", "current": c.Revision, "releases": c.Releases, "history": history, "stats": stats}, nil
}

// Compute integrity metadata from the permanent link. No upload, local file or signing key.
func artifactDigest(ctx context.Context, tr http.RoundTripper, a *remote.Artifact) error {
	fail := api.Error{Code: "release_artifact"}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if e != nil {
		return fail
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := tr.RoundTrip(req)
	if e != nil {
		return fail
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > 8<<30 || strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/") || resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity" {
		return fail
	}
	h := sha256.New()
	size, e := io.Copy(h, io.LimitReader(resp.Body, (8<<30)+1))
	if e != nil || size < 1 || size > 8<<30 || resp.ContentLength >= 0 && size != resp.ContentLength {
		return fail
	}
	a.Size = size
	a.SHA256 = hex.EncodeToString(h.Sum(nil))
	return nil
}

// Proofs are always read from the same HTTPS origin as the file. Never accept
// a trust anchor, executable path, command or signer callback from the editor.
func (s *Server) readProof(ctx context.Context, tr http.RoundTripper, r remote.Release, a remote.Artifact) (remote.DesktopProof, error) {
	var proof remote.DesktopProof
	fail := api.Error{Code: "release_signature"}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, a.URL+".fcp.json", nil)
	if e != nil {
		return proof, fail
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := tr.RoundTrip(req)
	if e != nil {
		return proof, fail
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 4097))
	u := remote.Update{Build: r.Build, Version: r.Version, Artifact: a}
	if e != nil || resp.StatusCode != 200 || strictjson.Decode(raw, &proof, 4096) != nil || proof.Verify(s.DesktopUpdateKey, r.Platform, u) != nil {
		return remote.DesktopProof{}, fail
	}
	return proof, nil
}
func (s *Server) measureRelease(parent context.Context, r *remote.Release) error {
	ctx, cancel := context.WithTimeout(parent, 150*time.Second)
	defer cancel()
	tr := s.ReleaseTransport
	if tr == nil {
		t := downloads.Transport()
		defer t.CloseIdleConnections()
		tr = t
	}
	for i, a := range r.Artifacts {
		if a.Size > 0 {
			if err := artifactDigest(ctx, tr, &r.Artifacts[i]); err != nil {
				return err
			}
			if r.Desktop != nil && r.Desktop.AutoInstall {
				proof, e := s.readProof(ctx, tr, *r, r.Artifacts[i])
				if e != nil {
					return e
				}
				r.Proofs[a.Arch] = proof
			}
		}
	}
	return nil
}
func (s *Server) applyRelease(q *request) (any, error) {
	var in struct {
		Previous  int64
		Schedule  int64
		PublishAt int64 `json:"publish_at"`
		Action    string
		Release   remote.Release
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	c, err := panelCatalog(q, s.DB)
	if err != nil {
		return nil, err
	}
	if c.Revision != in.Previous {
		return nil, conflict
	}
	if in.Action == "unschedule" && in.Schedule > 0 {
		tag, err := s.DB.Exec(q, `DELETE FROM desktop_release_schedule WHERE id=$1`, in.Schedule)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, conflict
		}
		q.task = &taskContext{Reference: "取消定时发布 · " + strconv.FormatInt(in.Schedule, 10), State: "saved"}
		return c, nil
	}
	r := in.Release
	if in.PublishAt != 0 && (in.Action != "publish" || in.PublishAt <= time.Now().Unix() || in.PublishAt > time.Now().AddDate(1, 0, 0).Unix()) {
		return nil, bad
	}
	index := slices.IndexFunc(c.Releases, func(v remote.Release) bool { return v.Platform == r.Platform })
	if in.Action != "publish" {
		if index < 0 || r.Build != c.Releases[index].Build {
			return nil, conflict
		}
		r = c.Releases[index]
		switch in.Action {
		case "pause":
			if r.Rollout == 0 {
				return nil, conflict
			}
			r.Rollout = 0
			r.RequiredBelow = 0
		case "resume":
			if r.Rollout != 0 {
				return nil, conflict
			}
			var prior remote.Catalog
			if err = s.DB.QueryRow(q, `SELECT catalog FROM client_release_history WHERE platform=$1 AND build=$2 AND action NOT IN ('pause','stop','withdraw') ORDER BY revision DESC LIMIT 1`, r.Platform, r.Build).Scan(&prior); err != nil {
				return nil, err
			}
			idx := slices.IndexFunc(prior.Releases, func(x remote.Release) bool { return x.Platform == r.Platform && x.Build == r.Build })
			if idx < 0 || prior.Releases[idx].Rollout == 0 {
				return nil, conflict
			}
			r = prior.Releases[idx]
		case "withdraw":
		default:
			return nil, bad
		}
	} else {
		r.Proofs = nil
		r.Notes = strings.TrimSpace(r.Notes)
		if r.Notes == "" || r.Rollout == 0 {
			return nil, bad
		}
		if !c.Owns(r.Platform) {
			c.Managed = append(c.Managed, r.Platform)
		}
	}
	if index >= 0 {
		c.Releases = slices.Delete(c.Releases, index, index+1)
	}
	c.Revision++
	if in.Action != "withdraw" {
		for i, a := range r.Artifacts {
			if r.Rollout > 0 && a.Format != "appstore" && a.Format != "testflight" {
				r.Artifacts[i].Size = 1
				r.Artifacts[i].SHA256 = strings.Repeat("0", 64)
			}
		}
		if r.Rollout > 0 && r.Desktop != nil && r.Desktop.AutoInstall {
			if _, err := remote.ParseDesktopKey(s.DesktopUpdateKey); err != nil {
				return nil, api.Error{Code: "release_key"}
			}
			r.Proofs = make(map[string]remote.DesktopProof, len(r.Artifacts))
		}
		c.Releases = append(c.Releases, r)
		// Validate schemes, hosts, formats, platforms and request size before making any network call.
		if c.ValidateDraft() != nil {
			return nil, bad
		}
		if r.Rollout > 0 {
			_ = http.NewResponseController(q.w).SetWriteDeadline(time.Now().Add(160 * time.Second))
			if err = s.measureRelease(q, &r); err != nil {
				return nil, err
			}
		}
	}
	if c.Validate() != nil {
		return nil, bad
	}
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381115)"); e != nil {
			return e
		}
		var previous int64
		if e := tx.QueryRow(q, "SELECT coalesce(max(revision),0) FROM client_release_history").Scan(&previous); e != nil {
			return e
		}
		if previous != in.Previous {
			return conflict
		}
		var build int64
		var stamp string
		e := tx.QueryRow(q, "SELECT build,stamp FROM client_release_history WHERE platform=$1 ORDER BY revision DESC LIMIT 1", r.Platform).Scan(&build, &stamp)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if r.Build < build || r.Build == build && stamp != fileStamp(r) {
			return api.Error{Code: "release_build"}
		}
		if in.PublishAt > 0 {
			tag, e := tx.Exec(q, `INSERT INTO desktop_release_schedule(platform,build,release,due,actor) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, r.Platform, r.Build, r, in.PublishAt, q.staff.ID)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
			return nil
		}
		if in.Action == "publish" {
			var pending bool
			if e = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM desktop_release_schedule WHERE platform=$1)`, r.Platform).Scan(&pending); e != nil {
				return e
			}
			if pending {
				return conflict
			}
		} else if in.Action == "withdraw" || in.Action == "pause" {
			if _, e = tx.Exec(q, `DELETE FROM desktop_release_schedule WHERE platform=$1`, r.Platform); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(q, "INSERT INTO client_release_history(revision,catalog,platform,action,actor,published,build,version,stamp) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", c.Revision, c, r.Platform, in.Action, q.staff.ID, time.Now().Unix(), r.Build, r.Version, fileStamp(r)); e != nil {
			return e
		}
		return recordReleaseTargets(q, tx, remote.Document{Deployment: remote.PanelDeployment, Expires: 253402300799, Releases: c.Releases})
	})
	if err == nil {
		q.task = &taskContext{Reference: r.Platform + " · " + r.Version + " (" + strconv.FormatInt(r.Build, 10) + ")", State: "saved"}
		if in.PublishAt > 0 {
			q.task.State = "scheduled"
			return panelCatalog(q, s.DB)
		}
	}
	return c, err
}
