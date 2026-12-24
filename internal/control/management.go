package control

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
)

func (s *Server) managementRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/plans/{id}/lines", s.wrap(s.planLines, "admin"))
	m.HandleFunc("POST /v1/admin/plans/{id}/lines", s.wrap(s.planLines, "admin"))
	m.HandleFunc("GET /v1/admin/network", s.wrap(s.networkInventory, "admin"))
	m.HandleFunc("GET /v1/admin/lines/{id}/removal", s.wrap(s.legacyLineRemoval, "admin"))
	m.HandleFunc("POST /v1/admin/lines/{id}/remove", s.wrap(s.legacyLineRemoval, "admin"))
	m.HandleFunc("GET /v1/admin/agents/{id}/removal", s.wrap(s.legacyAgentRemoval, "admin"))
	m.HandleFunc("POST /v1/admin/agents/{id}/remove", s.wrap(s.legacyAgentRemoval, "admin"))
	m.HandleFunc("POST /v1/admin/lines/{id}/settings", s.wrap(s.updateLine, "admin"))
	m.HandleFunc("GET /v1/admin/deployments/{id}", s.wrap(s.revisions, "admin"))
	m.HandleFunc("POST /v1/admin/deployments/preview", s.wrap(s.preview, "admin"))
	m.HandleFunc("POST /v1/admin/deployments/apply", s.wrap(s.apply, "admin"))
	m.HandleFunc("POST /v1/admin/enrollments/{id}/cancel", s.wrap(s.cancelEnrollment, "admin"))
}
func (s *Server) cancelEnrollment(q *request) (any, error) {
	var v api.Code
	if q.decode(&v) != nil || len(v.Code) != 48 {
		return nil, bad
	}
	// Digest match prevents a stale dialog cancelling a reissued ticket.
	tag, err := s.DB.Exec(q, `WITH retained AS (UPDATE host_enrollments SET expires=1,digest=$3 WHERE id=$1 AND digest=$2 AND quick->>'prepared'='true' RETURNING id),
 removed AS (DELETE FROM host_enrollments WHERE id=$1 AND digest=$2 AND quick->>'prepared' IS DISTINCT FROM 'true' RETURNING id)
 SELECT id FROM retained UNION ALL SELECT id FROM removed`, q.r.PathValue("id"), api.Hash([]byte(v.Code)), api.Hash([]byte(id())))
	if err == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, err
}
func (s *Server) networkInventory(q *request) (any, error) {
	plans, e := s.DB.Query(q, "SELECT id,name FROM plans WHERE id<>'未开通' ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	view := api.NetworkInventory{Enrollment: s.CA != nil}
	view.Plans, e = pgx.CollectRows(plans, pgx.RowToStructByPos[api.PlanName])
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(q, `SELECT l.id,l.name,l.address,l.server_name,l.agent_id,l.enabled,l.rate_bp,l.revision,
        ARRAY(SELECT plan_id FROM plan_lines WHERE line_id=l.id ORDER BY plan_id),ARRAY(SELECT DISTINCT plan_id FROM inherited_plan_lines WHERE line_id=l.id ORDER BY plan_id),
        EXISTS(SELECT 1 FROM available_lines v WHERE v.id=l.id)
        FROM lines l WHERE l.retired_at IS NULL AND NOT EXISTS(SELECT 1 FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived') ORDER BY l.display_rank,l.name,l.id`)
	if e != nil {
		return nil, e
	}
	view.Lines, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.ManagedLine, error) {
		var l api.ManagedLine
		err := row.Scan(&l.ID, &l.Name, &l.Address, &l.ServerName, &l.Agent, &l.Enabled, &l.RateBP, &l.Revision, &l.Plans, &l.Inherited, &l.Available)
		return l, err
	})
	return view, e
}

func (s *Server) updateLine(q *request) (any, error) {
	var r struct {
		api.LineSettings
		Groups []string `json:"access_groups"`
	}
	if q.decode(&r) != nil || r.Revision < 1 || r.RateBP < 100 || r.RateBP > 100000 || len(r.Name) > 160 || strings.TrimSpace(r.Name) == "" || len(r.Plans) > 1000 || (r.Enabled && r.Plans == nil) {
		return nil, bad
	}
	seen := map[string]bool{}
	for _, plan := range r.Plans {
		if seen[plan] || !shortName.MatchString(plan) {
			return nil, bad
		}
		seen[plan] = true
	}
	line := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var wasEnabled bool
		if e := tx.QueryRow(q, "SELECT enabled FROM lines WHERE id=$1 AND revision=$2 AND retired_at IS NULL FOR UPDATE", line, r.Revision).Scan(&wasEnabled); e != nil {
			if e == pgx.ErrNoRows {
				return conflict
			}
			return e
		}
		if len(r.Groups) > 1000 {
			return bad
		}
		if r.Groups != nil {
			if !q.staff.HasRole("operator") {
				return forbidden
			}
			if wasEnabled {
				if e := checkLineGroups(q, tx, line, r.Groups, r.Plans); e != nil {
					return e
				}
			}

			if e := replaceMembership(q, tx, true, line, r.Groups); e != nil {
				return e
			}
		}
		if r.Enabled && len(r.Plans) == 0 {
			var ok bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM access_lines WHERE line_id=$1)", line).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return bad
			}
		}
		retained := r.Plans
		if !r.Enabled {
			retained = nil
		}
		if wasEnabled {
			if e := checkReplacement(q, tx, line, retained); e != nil {
				return e
			}
		}
		tag, e := tx.Exec(q, "UPDATE lines SET name=$1,enabled=$2,rate_bp=$3,revision=revision+1 WHERE id=$4 AND revision=$5 AND retired_at IS NULL AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE line_id=$4 AND (reason='archived' OR state='pending'))", strings.TrimSpace(r.Name), r.Enabled, r.RateBP, line, r.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		if _, e = tx.Exec(q, "DELETE FROM plan_lines WHERE line_id=$1", line); e != nil {
			return e
		}
		if _, e = tx.Exec(q, "INSERT INTO plan_lines(line_id,plan_id) SELECT $1,unnest($2::text[])", line, r.Plans); e != nil {
			return e
		}
		// Explicit withdrawals also retire the affected grants. Re-enabling
		// the line must never resurrect a grant issued before suspension.
		_, e = tx.Exec(q, `UPDATE grants g SET expires=$1 FROM sessions t JOIN devices d ON t.device_id=d.id JOIN accounts a ON a.id=d.account_id
        WHERE g.session_digest=t.digest AND g.line_id=$2 AND g.expires>$1 AND (NOT $3 OR NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.line_id=g.line_id AND b.account_id=a.id))`, time.Now().Unix(), line, r.Enabled)
		return e
	})
	return api.Result{OK: true}, err
}
func (s *Server) revisions(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT rev,spec->>'role',spec->>'listen',spec,extract(epoch from created)::bigint
        FROM revisions WHERE agent_id=$1 ORDER BY rev DESC LIMIT 25`, q.r.PathValue("id"))
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.DeploymentRevision])
}

func previewDeployment(q *request, tx pgx.Tx, d api.Deployment) (api.ReleasePreview, error) {
	var result api.ReleasePreview
	if _, err := strictjson.Value(d.Spec, 64<<10); err != nil {
		return result, bad
	}
	spec, err := service.Parse(d.Spec)
	if err != nil || d.Revision < 1 || !shortName.MatchString(d.Agent) {
		return result, bad
	}
	var role string
	if err = tx.QueryRow(q, "SELECT scope FROM agents WHERE id=$1 AND enabled AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=$1) FOR UPDATE", d.Agent).Scan(&role); err != nil {
		return result, err
	}
	if role != "" && role != spec.Role || role == "exit" && spec.ProbeName != api.AgentName(d.Agent, role) {
		return result, bad
	}
	var current int64
	if err = tx.QueryRow(q, "SELECT COALESCE(max(rev),0) FROM revisions WHERE agent_id=$1", d.Agent).Scan(&current); err != nil {
		return result, err
	}
	if current+1 != d.Revision {
		return result, conflict
	}
	var affected []string
	if err = tx.QueryRow(q, "SELECT ARRAY(SELECT line_id FROM line_assignments WHERE agent_id=$1 ORDER BY line_id)", d.Agent).Scan(&affected); err != nil {
		return result, err
	}
	result = api.ReleasePreview{Agent: d.Agent, Revision: d.Revision, Role: spec.Role, Listen: spec.Listen, Affected: affected}
	raw, err := json.Marshal([]any{result, spec})
	if err != nil {
		return result, bad
	}
	result.Digest = api.Hash(raw)
	return result, nil
}
func (s *Server) preview(q *request) (any, error) {
	var d api.Deployment
	if q.decode(&d) != nil {
		return nil, bad
	}
	var result api.ReleasePreview
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var e error
		result, e = previewDeployment(q, tx, d)
		return e
	})
	return result, err
}
func (s *Server) apply(q *request) (any, error) {
	var v api.ApplyDeployment
	if q.decode(&v) != nil || len(v.Digest) != 64 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		live, err := previewDeployment(q, tx, v.Deployment)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(live.Digest), []byte(v.Digest)) != 1 {
			return conflict
		}
		return saveRevision(q, tx, v.Deployment)
	})
	return api.Result{OK: true}, err
}

// Caller holds the line lock and has disabled future grants. Preserve the
// accounting ledger when removing either a managed or a single-role line.
func releaseLineBindings(q *request, tx pgx.Tx, id string) error {
	if e := checkReplacement(q, tx, id, nil); e != nil {
		return e
	}
	if _, e := tx.Exec(q, `UPDATE grants SET expires=least($2::bigint,floor(extract(epoch from statement_timestamp()))::bigint) WHERE line_id=$1 AND expires>$2`, id, time.Now().Unix()); e != nil {
		return e
	}
	for _, sql := range []string{
		"DELETE FROM access_lines WHERE line_id=$1",
		"DELETE FROM plan_lines WHERE line_id=$1",
		"DELETE FROM path_hops WHERE line_id=$1",
		"DELETE FROM line_paths WHERE line_id=$1",
	} {
		if _, e := tx.Exec(q, sql, id); e != nil {
			return e
		}
	}
	return nil
}
