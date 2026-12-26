package control

import (
	"encoding/json"
	"net/http"
	"strings"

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
INSERT INTO platform_origins (singleton,revision,urls) VALUES(true,1,'{}') ON CONFLICT DO NOTHING;
ALTER TABLE platform_origins ADD COLUMN IF NOT EXISTS previous_urls jsonb;
ALTER TABLE articles ADD COLUMN IF NOT EXISTS locale text NOT NULL DEFAULT 'zh';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS audience text NOT NULL DEFAULT 'all';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS private_owner text NOT NULL DEFAULT '';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS category text NOT NULL DEFAULT '';
ALTER TABLE articles ADD COLUMN IF NOT EXISTS starts bigint NOT NULL DEFAULT 0;
`

type platformOrigins struct {
	Revision int64             `json:"revision"`
	URLs     map[string]string `json:"urls"`
}

func (s *Server) siteRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/public/entry", s.wrap(s.entryLinks, "public"))
	m.HandleFunc("GET /v1/admin/enrollment-origin", s.wrap(s.enrollmentOrigin, "admin"))
	m.HandleFunc("POST /v1/admin/site/history/{page}/{locale}", s.wrap(s.siteRevisions, "admin"))
	m.HandleFunc("GET /v1/admin/site", s.wrap(s.pageHistory, "admin"))
	m.HandleFunc("GET /v1/public/site", s.wrap(s.pageHistory, "public"))
	m.HandleFunc("GET /v1/admin/settings", s.wrap(s.platformSettings, "admin"))
	m.HandleFunc("POST /v1/admin/settings", s.wrap(s.platformSettings, "admin"))
	m.HandleFunc("GET /v1/public/articles/{audience}", s.wrap(s.articles, "public"))
}
func (s *Server) pageHistory(q *request) (any, error) {
	if q.staff.ID == "" {
		return []any{}, nil // Older website bundles use their built-in copy for an empty list.
	}
	return projection(q, s.DB, `SELECT page,locale,title,body,revision,published,actor,updated FROM (
 SELECT *,row_number() OVER(PARTITION BY page,locale ORDER BY revision DESC) pos,
 max(revision) FILTER(WHERE published) OVER(PARTITION BY page,locale) current FROM site_pages
 ) ranked WHERE pos<=30 OR revision=current ORDER BY updated DESC,revision DESC`)
}
func (s *Server) siteRevisions(q *request) (any, error) {
	page, locale := q.r.PathValue("page"), q.r.PathValue("locale")
	if !validSitePage(page, locale) {
		return nil, bad
	}
	return s.searchHistory(q, `SELECT page,locale,title,body,revision,published,actor,updated FROM site_pages WHERE page=$2 AND locale=$3`, "revision DESC", map[string]filterColumn{
		"revision": {"revision", "number"}, "title": {"title", "text"}, "published": {"published", "bool"}, "actor": {"actor", "text"}, "updated": {"updated", "date"},
	}, page, locale)
}
func validSitePage(page, locale string) bool {
	if locale != "zh" && locale != "en" {
		return false
	}
	switch page {
	case "intro", "faq", "contact", "terms", "privacy":
		return true
	}
	return false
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
		var previous map[string]string
		err := s.DB.QueryRow(q, "SELECT revision,urls,previous_urls FROM platform_origins WHERE singleton").Scan(&v.Revision, &v.URLs, &previous)
		if err != nil {
			return nil, err
		}
		var active bool
		if err = s.DB.QueryRow(q, epayEnabled).Scan(&active); err != nil {
			return nil, err
		}
		return map[string]any{"config": v, "previous": previous, "mail": s.mailEnabled(q, s.DB), "payment": active || s.Gateway != nil || s.BeginPayment != nil, "signing": s.discoveryConfig.Load() != nil, "authority": s.CA != nil, "simulation": s.Simulation, "agents": len(s.AgentReleases)}, nil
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
		var prev map[string]string
		e := tx.QueryRow(q, "UPDATE platform_origins SET previous_urls=urls,urls=$1,revision=revision+1 WHERE singleton AND revision=$2 AND urls<>$1 RETURNING previous_urls", raw, v.Revision).Scan(&prev)
		if e == pgx.ErrNoRows {
			return conflict
		}
		if e != nil {
			return e
		}
		var changes []auditChange
		address := func(raw string) string {
			if raw == "" {
				return "统一域名"
			}
			if value, ok := entry.Origin(raw, s.Simulation); ok {
				return value
			}
			return "历史地址（已隐藏）"
		}
		for _, pair := range [][2]string{{"website", "官网"}, {"member", "会员中心"}, {"admin", "管理后台"}, {"api", "应用接口"}, {"payment", "支付回跳"}, {"agent", "Agent 分发"}} {
			changes = append(changes, auditChange{pair[1], address(prev[pair[0]]), address(v.URLs[pair[0]])})
		}
		return auditChanges(q, tx, "platform_origins", "调整接入地址", changes...)
	})
	return api.Result{OK: err == nil}, err
}
