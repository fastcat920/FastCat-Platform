package control

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/entry"
	"github.com/jackc/pgx/v5"
)

const siteSchema = `
CREATE TABLE IF NOT EXISTS site_pages(
 page text NOT NULL, locale text NOT NULL, revision bigint NOT NULL,
 title text NOT NULL, body text NOT NULL, published boolean NOT NULL,
 actor text NOT NULL, updated bigint NOT NULL,
 PRIMARY KEY(page,locale,revision));
CREATE TABLE IF NOT EXISTS platform_origins(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL, urls jsonb NOT NULL);
INSERT INTO platform_origins VALUES(true,1,'{}') ON CONFLICT DO NOTHING;
ALTER TABLE articles ADD COLUMN IF NOT EXISTS locale text NOT NULL DEFAULT 'zh';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS audience text NOT NULL DEFAULT 'all';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS private_owner text NOT NULL DEFAULT '';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS category text NOT NULL DEFAULT '';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS starts bigint NOT NULL DEFAULT 0;
`

type sitePage struct {
	Page      string `json:"page"`
	Locale    string `json:"locale"`
	Revision  int64  `json:"revision"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Published bool   `json:"published"`
}
type platformOrigins struct {
	Revision int64             `json:"revision"`
	URLs     map[string]string `json:"urls"`
}

func (s *Server) siteRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/public/entry", s.wrap(s.entryLinks, "public"))
	m.HandleFunc("GET /v1/admin/enrollment-origin", s.wrap(s.enrollmentOrigin, "admin"))
	m.HandleFunc("GET /v1/admin/site", s.wrap(s.pageHistory, "admin"))
	m.HandleFunc("GET /v1/public/site", s.wrap(s.pageHistory, "public"))
	m.HandleFunc("POST /v1/admin/site", s.wrap(s.writePage, "admin"))
	m.HandleFunc("GET /v1/admin/settings", s.wrap(s.platformSettings, "admin"))
	m.HandleFunc("POST /v1/admin/settings", s.wrap(s.platformSettings, "admin"))
	m.HandleFunc("GET /v1/public/articles/{audience}", s.wrap(s.articles, "public"))
}
func (s *Server) pageHistory(q *request) (any, error) {
	if q.staff.ID == "" {
		return projection(q, s.DB, `SELECT DISTINCT ON(page,locale) page,locale,title,body,revision,updated FROM site_pages WHERE published ORDER BY page,locale,revision DESC`)
	}
	return projection(q, s.DB, `SELECT page,locale,title,body,revision,published,actor,updated FROM (
 SELECT *,row_number() OVER(PARTITION BY page,locale ORDER BY revision DESC) pos,
 max(revision) FILTER(WHERE published) OVER(PARTITION BY page,locale) current FROM site_pages
 ) ranked WHERE pos<=30 OR revision=current ORDER BY updated DESC,revision DESC`)
}
func (s *Server) writePage(q *request) (any, error) {
	var p sitePage
	if q.decode(&p) != nil || (p.Locale != "zh" && p.Locale != "en") || p.Revision < 0 || strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Body) == "" || len(p.Title) > 200 || len(p.Body) > 16000 {
		return nil, bad
	}
	switch p.Page {
	case "intro", "faq", "contact", "terms", "privacy":
	default:
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(q, `INSERT INTO site_pages(page,locale,revision,title,body,published,actor,updated)
    SELECT $1,$2,$3::bigint+1,$4,$5,$6,$7,$8 WHERE $3=(SELECT coalesce(max(revision),0) FROM site_pages WHERE page=$1 AND locale=$2)
    ON CONFLICT DO NOTHING`, p.Page, p.Locale, p.Revision, p.Title, p.Body, p.Published, q.staff.ID, time.Now().Unix())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		p.Revision++
		_, err = tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, p.Page, map[bool]string{true: "publish", false: "draft"}[p.Published])
		return err
	})
	return p, err
}

// Public pages need only the two customer-facing origins. Never serialize
// infrastructure or staff addresses, credentials or session state into links.
func (s *Server) entryLinks(q *request) (any, error) {
	var admin, member, website string
	err := s.DB.QueryRow(q, `SELECT coalesce(urls->>'admin',''),coalesce(urls->>'member',''),coalesce(urls->>'website','') FROM platform_origins WHERE singleton`).Scan(&admin, &member, &website)
	if err != nil {
		return nil, err
	}
	member, _ = entry.Origin(member, s.Simulation)
	website, _ = entry.Origin(website, s.Simulation)
	here := func(s string) bool {
		_, host, ok := strings.Cut(s, "://")
		return ok && strings.EqualFold(q.r.Host, host)
	}
	home := "site"
	if !here(website) {
		if here(member) {
			home = "member"
		} else if here(admin) {
			home = "console"
		}
	}
	return map[string]string{"home": home, "website": website, "member": member}, nil
}
func (s *Server) enrollmentOrigin(q *request) (any, error) {
	var origin string
	e := s.DB.QueryRow(q, "SELECT coalesce(urls->>'agent',urls->>'api','') FROM platform_origins WHERE singleton").Scan(&origin)
	if e != nil {
		return nil, e
	}
	if origin != "" {
		var ok bool
		origin, ok = entry.Origin(origin, false)
		if !ok {
			return nil, bad
		}
	}
	return map[string]string{"origin": origin}, nil
}

// Only non-secret origins are editable. This does not modify the list of
// trusted hosts, credentials or routing in a running reverse proxy.
func (s *Server) platformSettings(q *request) (any, error) {
	var v platformOrigins
	if q.r.Method == "GET" {
		err := s.DB.QueryRow(q, "SELECT revision,urls FROM platform_origins").Scan(&v.Revision, &v.URLs)
		if err != nil {
			return nil, err
		}
		var active bool
		if err = s.DB.QueryRow(q, epayEnabled).Scan(&active); err != nil {
			return nil, err
		}
		return map[string]any{"config": v, "mail": s.mailEnabled(q, s.DB), "payment": active || s.Gateway != nil || s.BeginPayment != nil, "signing": s.distribution.Load() != nil, "authority": s.CA != nil, "simulation": s.Simulation, "agents": len(s.AgentReleases)}, nil
	}
	if q.decode(&v) != nil || v.URLs == nil || v.Revision < 1 {
		return nil, bad
	}
	for k, value := range v.URLs {
		switch k {
		case "website", "member", "admin", "api", "payment", "agent":
		default:
			return nil, bad
		}
		if value == "" {
			delete(v.URLs, k)
			continue
		}
		origin, ok := entry.Origin(value, s.Simulation)
		if !ok {
			return nil, bad
		}
		v.URLs[k] = origin
	}
	raw, err := json.Marshal(v.URLs)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, "UPDATE platform_origins SET urls=$1,revision=revision+1 WHERE revision=$2", raw, v.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target='platform_origins',reason=$2 WHERE id=$1", q.auditID, string(raw))
		return e
	})
	return api.Result{OK: err == nil}, err
}
