package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// Line groups are operator-owned labels. They must never change line_paths,
// eligibility, service assignments, or any entitlement.
func (s *Server) lineGroupRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/line-groups/layout", s.wrap(s.lineLayout, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/batch/preview", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/batch/publish", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("GET /v1/admin/line-groups", s.wrap(s.lineGroups, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/save", s.wrap(s.saveLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/preview", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/publish", s.wrap(s.reviewLineGroup, "admin"))
	m.HandleFunc("POST /v1/admin/line-groups/{id}/remove", s.wrap(s.removeLineGroup, "admin"))
}

const groupFields = `SELECT g.icon,g.description,g.manual_only,
 ARRAY(SELECT line_id FROM line_group_members m WHERE m.group_id=g.id AND m.pinned ORDER BY line_id),
 g.client_name,g.position,g.published,g.id,g.name,g.version,
 ARRAY(SELECT m.line_id FROM line_group_members m JOIN lines l ON l.id=m.line_id WHERE m.group_id=g.id ORDER BY m.position,l.display_rank,l.name,l.id)
 FROM line_groups g `

func (s *Server) lineGroups(q *request) (any, error) {
	rows, e := s.DB.Query(q, groupFields+"ORDER BY g.position,g.id")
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
	g.Icon = strings.TrimSpace(g.Icon)
	g.Description = strings.TrimSpace(g.Description)
	if len(g.Icon) > 32 || len(g.Description) > 480 || strings.IndexFunc(g.Icon+g.Description+g.Name+g.ClientName, unicode.IsControl) >= 0 {
		return nil, bad
	}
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
			if _, e := tx.Exec(q, "INSERT INTO line_groups(id,name,version,client_name,position,icon,description,manual_only) VALUES($1,$2,1,$3,$4,$5,$6,$7)", g.ID, g.Name, g.ClientName, g.Position, g.Icon, g.Description, g.ManualOnly); e != nil {
				return e
			}
			g.Version = 1
		} else {
			if e := tx.QueryRow(q, `UPDATE line_groups SET name=$2,version=version+1,client_name=$4,position=$5,icon=$6,description=$7,manual_only=$8 WHERE id=$1 AND version=$3 RETURNING version,published`, g.ID, g.Name, g.Version, g.ClientName, g.Position, g.Icon, g.Description, g.ManualOnly).Scan(&g.Version, &g.Published); e != nil {
				if errors.Is(e, pgx.ErrNoRows) {
					return conflict
				}
				return e
			}
			if _, e := tx.Exec(q, "DELETE FROM line_group_members WHERE group_id=$1 AND NOT(line_id=ANY($2))", g.ID, g.Lines); e != nil {
				return e
			}
		}
		if _, e := tx.Exec(q, `INSERT INTO line_group_members(group_id,line_id,position)
  SELECT $1,id,ord FROM unnest($2::text[]) WITH ORDINALITY AS u(id,ord)
  ON CONFLICT(group_id,line_id) DO UPDATE SET position=excluded.position`, g.ID, g.Lines); e != nil {
			return e
		}
		// Main-group pins are changed only by the version-checked layout operation.
		return tx.QueryRow(q, "SELECT ARRAY(SELECT line_id FROM line_group_members WHERE group_id=$1 AND pinned ORDER BY line_id)", g.ID).Scan(&g.Primary)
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
	batch := q.r.PathValue("id") == ""
	publish := strings.HasSuffix(q.r.Pattern, "/publish")
	var in api.GroupReview
	if q.decode(&in) != nil || (publish && in.Token == "") {
		return nil, bad
	}
	if batch {
		if len(in.Changes) == 0 || len(in.Changes) > 1000 {
			return nil, bad
		}
	} else {
		if len(in.Changes) != 0 {
			return nil, bad
		}
		in.Changes = []api.GroupChange{{ID: q.r.PathValue("id"), Version: in.Version, Withdraw: in.Withdraw}}
	}
	var result any
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		changes := make([]api.GroupPreview, 0, len(in.Changes))
		names := map[string]bool{}
		seen := map[string]bool{}
		changed := make([]string, 0, len(in.Changes))
		for _, r := range in.Changes {
			if seen[r.ID] || !hostID.MatchString(r.ID) || r.Version <= 0 {
				return bad
			}
			seen[r.ID] = true
			changed = append(changed, r.ID)
		}
		for _, r := range in.Changes {
			rows, e := tx.Query(q, groupFields+"WHERE g.id=$1 FOR UPDATE OF g", r.ID)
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
			if g.Version != r.Version {
				return conflict
			}
			if !r.Withdraw {
				if names[g.ClientName] {
					return conflict
				}
				names[g.ClientName] = true
			}
			var p api.GroupPreview
			if e = previewLineGroup(q, tx, g, r.Withdraw, changed, &p); e != nil {
				return e
			}
			changes = append(changes, p)
		}
		token := changes[0].Token
		result = changes[0]
		if batch {
			data, err := json.Marshal(changes)
			if err != nil {
				return err
			}
			token = api.Hash(data)
			result = api.GroupBatchPreview{Changes: changes, Token: token}
		}
		if !publish {
			return nil
		}
		if in.Token != token {
			return conflict
		}
		for _, p := range changes {
			if e := writeLineGroup(q, tx, p); e != nil {
				return e
			}
		}
		target := changes[0].Group.ID
		if batch {
			target = "groups-" + token[:16]
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET target=$2 WHERE id=$1", q.auditID, target)
		return e
	})
	if publish {
		return api.Result{OK: err == nil}, err
	}
	return result, err
}

func previewLineGroup(q *request, tx pgx.Tx, g api.LineGroup, withdraw bool, changed []string, out *api.GroupPreview) error {
	var e error
	var rows pgx.Rows
	out.Group = g
	out.Withdraw = withdraw
	prior := []string{}
	if g.Published != nil {
		prior = g.Published.Lines
	}
	next := g.Lines
	if withdraw {
		if g.Published == nil {
			return conflict
		}
		next = []string{}
	} else {
		if len(next) == 0 || g.ClientName == "" {
			return bad
		}
		var exists bool
		// Compare with the final directory, not snapshots being replaced in
		// this transaction. Two groups may exchange names or a main member.
		e = tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM line_groups
       WHERE NOT(id=ANY($3::text[])) AND published IS NOT NULL
         AND (published->>'name'=$2 OR (published->'primary') ?| $4::text[]))
   OR EXISTS(SELECT FROM line_paths WHERE group_id=$1)`, g.ID, g.ClientName, changed, g.Primary).Scan(&exists)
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

	return nil
}

func writeLineGroup(q *request, tx pgx.Tx, out api.GroupPreview) error {
	g := out.Group
	key := g.ID
	now := time.Now().Unix()
	var release *api.GroupPublication
	if !out.Withdraw {
		release = &api.GroupPublication{Version: g.Version + 1, Name: g.ClientName, Position: g.Position, Lines: g.Lines, Icon: g.Icon, Description: g.Description, ManualOnly: g.ManualOnly, Primary: g.Primary, Ordered: true, Time: now}
	}
	if _, e := tx.Exec(q, `UPDATE line_groups SET published=$2,version=version+1,client_name=CASE WHEN $2::jsonb IS NULL THEN '' ELSE client_name END WHERE id=$1`, key, release); e != nil {
		return e
	}
	if _, e := tx.Exec(q, `INSERT INTO line_group_publications(group_id,version,actor,created,snapshot) VALUES($1,$2,$3,$4,$5)`, key, g.Version+1, q.staff.ID, now, release); e != nil {
		return e
	}

	return nil
}
