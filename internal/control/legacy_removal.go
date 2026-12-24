package control

import (
	"encoding/json"
	"net/http"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) legacyLineRemoval(q *request) (any, error) {
	return s.legacyRemoval(q, "line")
}
func (s *Server) legacyAgentRemoval(q *request) (any, error) {
	return s.legacyRemoval(q, "agent")
}

func (s *Server) legacyRemoval(q *request, kind string) (any, error) {
	target := q.r.PathValue("id")
	apply := q.r.Method == http.MethodPost
	var confirm api.LegacyConfirmation
	if !shortName.MatchString(target) || apply && (q.decode(&confirm) != nil || confirm.ID != target || len(confirm.Digest) != 64) {
		return nil, bad
	}
	preview := api.LegacyRemoval{Kind: kind, ID: target, Name: target, Agents: []api.LegacyAgentRef{}, Lines: []api.LegacyLineRef{}, Peers: []string{}}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Share the planner lock with cloud binding and route publication. Row
		// locks below also serialize against legacy provisioning and grants.
		if apply {
			if e := lockPlan(q, tx); e != nil {
				return e
			}
		}
		if kind == "line" {
			if e := inspectLegacyLine(q, tx, &preview); e != nil {
				return e
			}
		} else if e := inspectLegacyAgent(q, tx, &preview); e != nil {
			return e
		}
		raw, e := json.Marshal(preview)
		if e != nil {
			return e
		}
		preview.Digest = api.Hash(raw)
		if !apply {
			return nil
		}
		if confirm.Digest != preview.Digest {
			return conflict
		}
		if kind == "line" {
			return retireLegacyLine(q, tx, target)
		}
		if len(preview.Lines) > 0 || len(preview.Peers) > 0 {
			return api.Error{Code: "legacy_in_use"}
		}
		if preview.Cloud {
			return api.Error{Code: "machine_in_cloud"}
		}
		// An ID cannot be reused. Old certificates and historical usage remain
		// attributable, but the service can no longer authenticate or renew.
		_, e = tx.Exec(q, "UPDATE agents SET enabled=false, secret_hash='',retired_at=now() WHERE id=$1", target)
		return e
	})
	if apply {
		return api.Result{OK: err == nil}, err
	}
	return preview, err
}

func inspectLegacyLine(q *request, tx pgx.Tx, p *api.LegacyRemoval) error {
	e := tx.QueryRow(q, `SELECT l.name,l.revision,l.enabled,(SELECT count(*) FROM effective_plan_lines WHERE line_id=l.id)
    FROM lines l JOIN agents a ON a.id=l.agent_id
    WHERE l.id=$1 AND l.retired_at IS NULL AND a.scope<>'host'
    AND NOT EXISTS(SELECT 1 FROM machine_services m WHERE m.agent_id=l.agent_id)
    AND NOT EXISTS(SELECT 1 FROM route_jobs j WHERE j.line_id=l.id AND (j.state IN ('active','pending') OR j.reason='archived'))
    FOR UPDATE OF l`, p.ID).Scan(&p.Name, &p.Revision, &p.Enabled, &p.Plans)
	if e != nil {
		return e
	}
	// Direct lines made before paths were introduced have only lines.agent_id.
	rows, e := tx.Query(q, `SELECT a.id,a.scope,
    EXISTS(SELECT 1 FROM line_assignments x WHERE x.agent_id=a.id AND x.line_id<>$1)
    FROM line_assignments ph JOIN agents a ON ph.agent_id=a.id
    WHERE ph.line_id=$1 ORDER BY ph.pos NULLS LAST,a.id`, p.ID)
	if e != nil {
		return e
	}
	p.Agents, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.LegacyAgentRef])
	return e
}

func inspectLegacyAgent(q *request, tx pgx.Tx, p *api.LegacyRemoval) error {
	var role string
	// A host and its service identities must always use managed retirement,
	// including inactive identities belonging to an older route revision.
	if e := tx.QueryRow(q, `SELECT scope,enabled FROM agents a WHERE a.id=$1 AND a.scope<>'host' AND a.retired_at IS NULL
    AND NOT EXISTS(SELECT 1 FROM machine_services ms WHERE ms.agent_id=a.id)
    AND NOT EXISTS(SELECT 1 FROM machines h WHERE h.id=a.id) FOR UPDATE`, p.ID).Scan(&role, &p.Enabled); e != nil {
		return e
	}
	if e := tx.QueryRow(q, `SELECT coalesce((SELECT max(rev) FROM revisions WHERE agent_id=$1),0),
    EXISTS(SELECT 1 FROM resource_jobs WHERE agent_id=$1 AND state='active')`, p.ID).Scan(&p.Revision, &p.Cloud); e != nil {
		return e
	}
	rows, e := tx.Query(q, `SELECT l.id,l.name,l.enabled FROM lines l JOIN line_assignments h ON l.id=h.line_id
    WHERE h.agent_id=$1
    ORDER BY l.name,l.id`, p.ID)
	if e != nil {
		return e
	}
	p.Lines, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.LegacyLineRef])
	if e != nil {
		return e
	}
	// Outlets and TLS peers may appear in applied or pending configurations
	// without being part of path_hops. Ignore historical, unbound revisions.
	return tx.QueryRow(q, `SELECT ARRAY(
    SELECT DISTINCT r.agent_id FROM revisions r JOIN agent_status st ON st.agent_id=r.agent_id
    JOIN agents a ON a.id=r.agent_id
    WHERE a.enabled AND a.id<>$1 AND r.rev IN(st.applied,st.desired)
    AND (r.spec->'endpoint'->>'peer'=$2 OR r.spec->>'probe_name'=$2
      OR EXISTS(SELECT FROM jsonb_each(nullif(r.spec->'outlets','null'::jsonb)) o WHERE o.value->>'peer'=$2))
    AND EXISTS (SELECT 1 FROM line_assignments h WHERE h.agent_id=a.id)
    ORDER BY r.agent_id)`, p.ID, api.AgentName(p.ID, role)).Scan(&p.Peers)
}

func retireLegacyLine(q *request, tx pgx.Tx, id string) error {
	// Retain the line, grants and usage for settlement. Revoke grants before
	// releasing the path, without touching a shared Agent's current revision.
	if _, e := tx.Exec(q, `UPDATE lines SET enabled=false,retired_at=now(),revision=revision+1 WHERE id=$1`, id); e != nil {
		return e
	}
	return releaseLineBindings(q, tx, id)
}
