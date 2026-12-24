package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"time"
)

// Line groups are operator-owned labels. They must never change line_paths,
// eligibility, service assignments, or any entitlement.
func (s *Server) lineGroupRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/line-groups", s.wrap(s.lineGroups, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/save", s.wrap(s.saveLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/preview", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/publish", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/remove", s.wrap(s.removeLineGroup, "admin"))
}

const groupFields = `SELECT g.client_name,g.position,g.published,g.id,g.name,g.version,
 ARRAY(SELECT line_id FROM line_group_members m WHERE m.group_id=g.id ORDER BY line_id)
 FROM line_groups g `

func (s *Server) lineGroups(q *request) (any, error) {
	rows, e := s.DB.Query(q, groupFields+"ORDER BY g.name,g.id")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.LineGroup])
}

func (s *Server) saveLineGroup(q *request) (any, error) {
	var g api.LineGroup
	if q.decode(&g) != nil {
		return nil, bad
	}
	g.Name = strings.TrimSpace(g.Name)
	g.ClientName = strings.TrimSpace(g.ClientName)
	g.Published = nil // never accept a caller's snapshot
	if len(g.ClientName) > 160 || g.Position < 0 || g.Position > 99999 {
		return nil, bad
	}
	if g.Name == "" || len(g.Name) > 160 || len(g.Lines) > 1000 || g.Version < 0 {
		return nil, bad
	}
	if g.Version == 0 {
		if g.ID != "" {
			return nil, bad
		}
		g.ID = "lg-" + id()[:16]
	} else if !hostID.MatchString(g.ID) {
		return nil, bad
	}
	if g.Lines == nil {
		g.Lines = []string{}
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		var count int
		if e := tx.QueryRow(q, `SELECT count(*) FROM route_jobs WHERE state='active' AND line_id=ANY($1)`, g.Lines).Scan(&count); e != nil {
			return e
		}
		if count != len(g.Lines) {
			return bad
		}
		if g.Version == 0 {
			if _, e := tx.Exec(q, "INSERT INTO line_groups(id,name,version,client_name,position) VALUES($1,$2,1,$3,$4)", g.ID, g.Name, g.ClientName, g.Position); e != nil {
				return e
			}
			g.Version = 1
		} else {
			if e := tx.QueryRow(q, `UPDATE line_groups SET name=$2,version=version+1,client_name=$4,position=$5 WHERE id=$1 AND version=$3 RETURNING version,published`, g.ID, g.Name, g.Version, g.ClientName, g.Position).Scan(&g.Version, &g.Published); e != nil {
				if errors.Is(e, pgx.ErrNoRows) {
					return conflict
				}
				return e
			}
			if _, e := tx.Exec(q, "DELETE FROM line_group_members WHERE group_id=$1", g.ID); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, "INSERT INTO line_group_members(group_id,line_id) SELECT $1,unnest($2::text[])", g.ID, g.Lines)
		return e
	})
	return g, e
}
func (s *Server) removeLineGroup(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM line_groups WHERE id=$1 AND version=$2 AND published IS NULL AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE state='pending' AND plan->'input'->>'folder'=$1)`)
}

// Recreate the preview under the same plan lock used for route edits and
// entitlements. A changed draft, previous release, or visible plan invalidates
// the confirmation. Authorization still comes exclusively from effective_plan_lines.
func (s *Server) reviewLineGroup(q *request) (any, error) {
	var in api.GroupReview
	publish := q.r.Pattern == "POST /v1/admin/line-groups/{id}/publish"
	if q.decode(&in) != nil || in.Version <= 0 || (publish && in.Token == "") {
		return nil, bad
	}
	var out api.GroupPreview
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		key := q.r.PathValue("id")
		rows, e := tx.Query(q, groupFields+"WHERE g.id=$1 FOR UPDATE OF g", key)
		if e != nil {
			return e
		}
		g, e := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[api.LineGroup])
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		if g.Version != in.Version {
			return conflict
		}
		out.Group = g
		out.Withdraw = in.Withdraw
		prior := []string{}
		if g.Published != nil {
			prior = g.Published.Lines
		}
		next := g.Lines
		if in.Withdraw {
			if g.Published == nil {
				return conflict
			}
			next = []string{}
		} else {
			if len(next) == 0 || g.ClientName == "" {
				return bad
			}
			var exists bool
			e = tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM line_groups WHERE id<>$1 AND published->>'name'=$2)
   OR EXISTS(SELECT FROM line_paths WHERE group_id=$1)`, g.ID, g.ClientName).Scan(&exists)
			if e != nil {
				return e
			}
			if exists {
				return conflict
			}
		}
		rows, e = tx.Query(q, `WITH viable AS MATERIALIZED(
    SELECT b.plan_id,b.line_id FROM effective_plan_lines b JOIN available_lines l ON b.line_id=l.id
    JOIN agents a ON l.agent_id=a.id WHERE l.enabled AND a.enabled AND (b.line_id=ANY($1) OR b.line_id=ANY($2))
  )
  SELECT p.id,p.name,
  ARRAY(SELECT line_id FROM viable WHERE plan_id=p.id AND line_id=ANY($1) ORDER BY line_id),
  ARRAY(SELECT line_id FROM viable WHERE plan_id=p.id AND line_id=ANY($2) ORDER BY line_id)
  FROM plans p WHERE p.id<>'未开通' ORDER BY p.id`, prior, next)
		if e != nil {
			return e
		}
		out.Plans, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.GroupImpact])
		if e != nil {
			return e
		}
		data, e := json.Marshal(out)
		if e != nil {
			return e
		}
		out.Token = api.Hash(data)
		if !publish {
			return nil
		}
		if out.Token != in.Token {
			return conflict
		}
		now := time.Now().Unix()
		var release *api.GroupPublication
		if !in.Withdraw {
			release = &api.GroupPublication{Version: g.Version + 1, Name: g.ClientName, Position: g.Position, Lines: next, Time: now}
		}
		if _, e = tx.Exec(q, `UPDATE line_groups SET published=$2,version=version+1 WHERE id=$1`, key, release); e != nil {
			return e
		}
		if _, e = tx.Exec(q, `INSERT INTO line_group_publications(group_id,version,actor,created,snapshot) VALUES($1,$2,$3,$4,$5)`, key, g.Version+1, q.staff.ID, now, release); e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2 WHERE id=$1", q.auditID, key)
		return e
	})
	if publish {
		return api.Result{OK: err == nil}, err
	}
	return out, err
}
