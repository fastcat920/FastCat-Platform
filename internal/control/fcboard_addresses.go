package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type legacyAddresses struct {
	Revision int64    `json:"revision"`
	Enabled  bool     `json:"enabled"`
	Until    int64    `json:"until"`
	Gateways []string `json:"gateway_urls"`
	Domains  []string `json:"domains"`
	Member   string   `json:"member_url"`
}
type addressKey struct{}

func validLegacyAddresses(c legacyAddresses) bool {
	for _, list := range [][]string{c.Gateways, c.Domains} {
		if len(list) == 0 || len(list) > 16 {
			return false
		}
		seen := map[string]bool{}
		for _, a := range list {
			u, e := url.Parse(a)
			k := strings.ToLower(a)
			if e != nil || u.Hostname() == "" || a != "https://"+u.Host || seen[k] || strings.ContainsAny(a, "\\?#@%") {
				return false
			}
			seen[k] = true
		}
	}
	u, e := url.Parse(c.Member)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(c.Member, "?#\\") && c.Until > 0
}
func (s *Server) readLegacy(ctx context.Context) (legacyAddresses, error) {
	var c legacyAddresses
	var raw []byte
	var rev int64
	e := s.DB.QueryRow(ctx, "SELECT revision,addresses FROM legacy_client_settings WHERE singleton").Scan(&rev, &raw)
	if e == pgx.ErrNoRows {
		if b := s.FCBoard; b != nil {
			c.Member = b.MemberURL
			c.Until = b.Until
			if b.PublicOrigin != "" {
				c.Gateways = []string{b.PublicOrigin}
			}
		}
		return c, nil
	}
	if e != nil {
		return c, e
	}
	e = json.Unmarshal(raw, &c)
	c.Revision = rev
	return c, e
}
func (s *Server) legacySettings(q *request) (any, error) {
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	b := s.FCBoard
	ready := b.hasGateway() && !s.MigrationOnly
	var limit int64
	nodes := 0
	renderer := false
	if b != nil {
		limit = b.Until
		nodes = len(b.NodeLinks)
		renderer = b.Renderer != nil
		// One management credential replaces, rather than adds to, the mounted credential.
		rows, e := s.DB.Query(q, `SELECT n.source,n.legacy_id,n.retired_at>0 OR (n.definition->>'parent')::bigint<>0,n.token_hash<>''
 FROM fcboard_nodes n JOIN fcboard_import i USING(source)`)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		linked := 0
		for rows.Next() {
			var src string
			var id int64
			var excluded, managed bool
			if e = rows.Scan(&src, &id, &excluded, &managed); e != nil {
				return nil, e
			}
			_, mounted := s.nodeRuntime(src, id)
			if mounted && excluded {
				linked--
			}
			if !excluded && !mounted && managed {
				linked++
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		nodes += linked
	}
	if q.r.Method == "POST" {
		var c legacyAddresses
		if q.decode(&c) != nil || !validLegacyAddresses(c) || c.Revision < 0 || c.Enabled && (!ready || !renderer || nodes == 0 || c.Until > limit || c.Until <= time.Now().Unix()) {
			return nil, bad
		}
		raw, e := json.Marshal(c)
		if e != nil {
			return nil, e
		}
		query := "UPDATE legacy_client_settings SET addresses=$1,revision=revision+1 WHERE singleton AND revision=$2"
		args := []any{raw, c.Revision}
		if c.Revision == 0 {
			query = "INSERT INTO legacy_client_settings VALUES(true,1,$1) ON CONFLICT DO NOTHING"
			args = args[:1]
		}
		tag, e := s.DB.Exec(q, query, args...)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() != 1 {
			return nil, conflict
		}
	}
	c, e := s.readLegacy(q)
	if e != nil {
		return nil, e
	}
	return map[string]any{"config": c, "gateway": ready, "renderer": renderer, "nodes": nodes, "limit": limit, "active": s.legacyActive(c)}, nil
}
func (s *Server) legacyActive(c legacyAddresses) bool {
	b := s.FCBoard
	if !b.enabled() || s.MigrationOnly {
		return false
	}
	if c.Revision == 0 {
		return !b.RequireSettings
	}
	return c.Enabled && c.Until > time.Now().Unix() && b.hasGateway() && b.Renderer != nil && validLegacyAddresses(c)
}
func legacyAt(r *http.Request) legacyAddresses {
	c, _ := r.Context().Value(addressKey{}).(legacyAddresses)
	return c
}
func (s *Server) legacyClients(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.FCBoard.enabled() {
			http.NotFound(w, r)
			return
		}
		c, e := s.readLegacy(r.Context())
		if e != nil || !s.legacyActive(c) {
			fcFailure(w, 503, "旧版客户端服务未启用或已到期")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), addressKey{}, c)))
	})
}
