package control

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"

	"github.com/jackc/pgx/v5"
)

const registrySchema = `
CREATE TABLE IF NOT EXISTS panel_bootstrap(singleton boolean PRIMARY KEY CHECK(singleton),document bytea NOT NULL);
CREATE TABLE IF NOT EXISTS discovery_drafts(
 deployment text PRIMARY KEY, id bigserial NOT NULL, base bigint NOT NULL, apis jsonb NOT NULL, targets jsonb NOT NULL, actor text NOT NULL
);
CREATE TABLE IF NOT EXISTS discovery_history(
 deployment text NOT NULL, revision bigint NOT NULL, raw bytea NOT NULL, targets jsonb NOT NULL, actor text NOT NULL,
 PRIMARY KEY(deployment,revision)
);
CREATE TABLE IF NOT EXISTS discovery_delivery(
 deployment text NOT NULL, revision bigint NOT NULL, stamp text NOT NULL,
 status text NOT NULL DEFAULT 'queued', attempts int NOT NULL DEFAULT 0, due bigint NOT NULL DEFAULT 0, checked bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(deployment,revision,stamp)
);
CREATE TABLE IF NOT EXISTS release_history(
 deployment text NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 digest text NOT NULL, raw bytea NOT NULL CHECK(octet_length(raw)<=262144),
 actor text NOT NULL, summary jsonb NOT NULL, PRIMARY KEY(deployment,revision)
);
CREATE TABLE IF NOT EXISTS release_builds(
 deployment text NOT NULL, platform text NOT NULL, build bigint NOT NULL, stamp text NOT NULL,
 PRIMARY KEY(deployment,platform,build)
);` + downloadSchema + releaseAnalyticsSchema

// ConfigurePublic pins the same public key as the native apps. The control
// service does not generate or store a release signing key.
func (s *Server) ConfigurePublic(b remote.Bootstrap) error {
	if b.Validate() != nil || len(s.Key) != ed25519.PrivateKeySize || bytes.Equal(b.PublicKey, s.Key.Public().(ed25519.PublicKey)) {
		return remote.ErrInvalid
	}
	if s.CA != nil && (s.CA.Root == nil || ed25519.PublicKey(b.PublicKey).Equal(s.CA.Root.PublicKey)) {
		return remote.ErrInvalid
	}
	if len(s.PaymentKey) == ed25519.SeedSize && (bytes.Equal(b.PublicKey, s.PaymentKey) ||
		ed25519.PublicKey(b.PublicKey).Equal(ed25519.NewKeyFromSeed(s.PaymentKey).Public())) {
		return remote.ErrInvalid
	}
	b.PublicKey = bytes.Clone(b.PublicKey)
	b.URLs = append([]string(nil), b.URLs...)
	if !s.distribution.CompareAndSwap(nil, &b) {
		return conflict
	}
	return nil
}

func (s *Server) publicationRoutes(m *http.ServeMux) {
	s.releaseRoutes(m)
	m.HandleFunc("GET /v1/admin/releases/bootstrap", s.wrap(s.bootstrapDesk, "admin"))
	m.HandleFunc("POST /v1/admin/releases/bootstrap", s.wrap(s.bootstrapDesk, "admin"))
	m.HandleFunc("GET /oss/fastcat-v2.json", s.discoveryFile)
	m.HandleFunc("GET /v1/admin/discovery", s.wrap(s.discoveryDesk, "admin"))
	m.HandleFunc("POST /v1/admin/discovery", s.wrap(s.discoveryDesk, "admin"))
	s.downloadWake = make(chan struct{}, 1)
	m.HandleFunc("GET /v1/public/downloads", s.wrap(s.publicDownloads, "public"))
	m.HandleFunc("GET /v1/admin/releases/downloads", s.wrap(s.downloadStatus, "admin"))
	m.HandleFunc("GET /v1/admin/releases", s.wrap(s.registry, "admin"))
	m.HandleFunc("POST /v1/admin/releases/compare", s.wrap(s.comparePublication, "admin"))
	m.HandleFunc("POST /v1/admin/releases/preview", s.wrap(s.previewPublication, "admin"))
	m.HandleFunc("POST /v1/admin/releases", s.wrap(s.commitPublication, "admin"))
	m.HandleFunc("GET /oss/fastcat.json", s.servePublic)
}

func (s *Server) servePublic(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	b := s.distribution.Load()
	if b == nil || r.URL.RawQuery != "" || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	var raw []byte
	var revision int64
	var digest string
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	e := s.DB.QueryRow(ctx, "SELECT raw,revision,digest FROM release_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 1", b.Deployment).Scan(&raw, &revision, &digest)
	if e != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	d, e := b.Verify(raw, time.Now())
	if e != nil || revision != d.Revision || d.Digest() != digest {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("Cache-Control", "public, no-cache, must-revalidate")
	w.Header().Set("Content-Type", "application/json")
	tag := strconv.Quote(api.Hash(raw))
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(raw)
}
func (s *Server) registry(q *request) (any, error) {
	b := s.distribution.Load()
	v := api.Registry{Entries: []api.Publication{}}
	if b == nil {
		return v, nil
	}
	v.Enabled = true
	v.Deployment = b.Deployment
	rows, e := s.DB.Query(q, "SELECT summary,revision,digest,CASE WHEN row_number() OVER(ORDER BY revision DESC)=1 THEN raw END FROM release_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 30", b.Deployment)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var p api.Publication
		var raw []byte
		var id int64
		var digest string
		if e = rows.Scan(&p, &id, &digest, &raw); e != nil {
			return nil, e
		}
		if len(v.Entries) == 0 {
			d, err := b.Verify(raw, time.Now())
			v.Current = id
			v.Serving = err == nil && d.Revision == id && d.Digest() == digest
		}
		v.Entries = append(v.Entries, p)
	}
	return v, rows.Err()
}
func review(d remote.Document) api.Publication {
	p := api.Publication{Revision: d.Revision, Digest: d.Digest(), Issued: d.Issued, Expires: d.Expires, API: d.API, Registration: d.Features.Registration, Support: d.Features.Support, Latency: d.Features.Latency, Releases: []api.ReleaseTarget{}}
	for _, r := range d.Releases {
		entry := api.ReleaseTarget{Platform: r.Platform, Version: r.Version, Build: r.Build, RequiredBelow: r.RequiredBelow, Rollout: r.Rollout}
		for _, a := range r.Artifacts {
			entry.Artifacts = append(entry.Artifacts, a.Arch+" · "+a.Format)
		}
		p.Releases = append(p.Releases, entry)
	}
	return p
}

// Verify a mirror file offline without changing the active revision or fetching a caller-supplied URL.
func (s *Server) comparePublication(q *request) (any, error) {
	b := s.distribution.Load()
	if b == nil {
		return nil, api.Error{Code: "publishing_disabled"}
	}
	var v struct{ Document string }
	if q.decode(&v) != nil || len(v.Document) > 262144 {
		return nil, bad
	}
	d, e := b.Verify([]byte(v.Document), time.Now())
	if e != nil {
		return nil, api.Error{Code: "untrusted_publication"}
	}
	return review(d), nil
}
func (s *Server) previewPublication(q *request) (any, error) { return s.publication(q, false) }
func (s *Server) commitPublication(q *request) (any, error)  { return s.publication(q, true) }

// A rollout can be paused or changed without repacking. A released build
// number may never be reused for a different set of binaries.
func (s *Server) publication(q *request, commit bool) (any, error) {
	b := s.distribution.Load()
	if b == nil {
		return nil, api.Error{Code: "publishing_disabled"}
	}
	var in api.PublishConfig
	if q.decode(&in) != nil || in.Previous < 0 {
		return nil, bad
	}
	raw := []byte(in.Document)
	d, e := b.Verify(raw, time.Now())
	if e != nil || d.Format != remote.Format {
		return nil, api.Error{Code: "untrusted_publication"}
	}
	changed := false
	next := review(d)
	if commit && in.Digest != next.Digest {
		return nil, conflict
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381114)"); e != nil {
			return e
		}
		if s.BootstrapSetup {
			var active []byte
			e := tx.QueryRow(q, "SELECT document FROM panel_bootstrap WHERE singleton").Scan(&active)
			if e == nil {
				var current publicBootstrap
				if remote.Decode(active, &current) != nil || !reflect.DeepEqual(current.OSS, *b) {
					return conflict
				}
			} else if !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
		}
		var head int64
		var digest string
		var prior api.Publication
		e := tx.QueryRow(q, "SELECT revision,digest,summary FROM release_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 1", d.Deployment).Scan(&head, &digest, &prior)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if _, e = tx.Exec(q, "UPDATE audit_events SET target=$1 WHERE id=$2", strconv.FormatInt(d.Revision, 10), q.auditID); e != nil {
			return e
		}
		if head == d.Revision && digest == next.Digest && commit {
			next = prior
			return nil
		}
		if head != in.Previous || d.Revision <= head || !d.Fresh(time.Now()) {
			return conflict
		}
		for _, r := range d.Releases {
			stamp := fileStamp(r)
			var latest int64
			var old string
			e = tx.QueryRow(q, "SELECT build,stamp FROM release_builds WHERE deployment=$1 AND platform=$2 ORDER BY build DESC LIMIT 1", d.Deployment, r.Platform).Scan(&latest, &old)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
			if r.Build < latest || r.Build == latest && stamp != old {
				return api.Error{Code: "immutable_build"}
			}
			if commit && r.Build > latest {
				if _, e = tx.Exec(q, "INSERT INTO release_builds(deployment,platform,build,stamp) VALUES($1,$2,$3,$4)", d.Deployment, r.Platform, r.Build, stamp); e != nil {
					return e
				}
			}
		}
		if !commit {
			return nil
		}
		next.Published = time.Now().Unix()
		if _, e = tx.Exec(q, "INSERT INTO release_history(deployment,revision,digest,raw,actor,summary) VALUES($1,$2,$3,$4,$5,$6)", d.Deployment, d.Revision, next.Digest, raw, q.staff.ID, next); e != nil {
			return e
		}
		// Withdrawing a platform also withdraws previous web approvals. Reducing
		// the rollout for the same build may expose only an older full build.
		keep := []string{}
		for _, r := range d.Releases {
			keep = append(keep, r.Platform)
			// Keep the newest signed full release as proof of a verified
			// immutable build. Do not refresh its check time or a failed job.
			if r.Rollout == 10000 {
				if _, e = tx.Exec(q, "UPDATE release_checks SET revision=$4 WHERE deployment=$1 AND platform=$2 AND build=$3 AND status='ok'", d.Deployment, r.Platform, r.Build, d.Revision); e != nil {
					return e
				}
			} else {
				if _, e = tx.Exec(q, "DELETE FROM release_checks WHERE deployment=$1 AND platform=$2 AND build=$3", d.Deployment, r.Platform, r.Build); e != nil {
					return e
				}
			}
		}
		if _, e = tx.Exec(q, "DELETE FROM release_checks WHERE deployment=$1 AND NOT(platform=ANY($2::text[]))", d.Deployment, keep); e != nil {
			return e
		}
		// An older in-flight candidate must not become a new fallback
		// after a different revision has already been published.
		if _, e = tx.Exec(q, "UPDATE release_checks SET worker='', lease=0 WHERE deployment=$1 AND worker<>''", d.Deployment); e != nil {
			return e
		}
		changed = true
		_, e = tx.Exec(q, "INSERT INTO notices(id,topic,ref,audience,created) VALUES($1,'publication',$2,'publisher',$3)", id(), next.Digest, next.Published)
		return e
	})
	if changed && e == nil {
		select {
		case s.downloadWake <- struct{}{}:
		default:
		}
	}
	return next, e
}
