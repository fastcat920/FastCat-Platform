package control

import (
	"encoding/json"
	"net/http"

	"fastcat.local/platform/sdk/remote"
)

// Search before pagination. The legacy GET endpoints retain their bounded responses.
func (s *Server) historyRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/audit/search", s.wrap(s.searchAudit, "admin"))
	m.HandleFunc("POST /v1/admin/refunds/search", s.wrap(s.searchRefunds, "admin"))
	m.HandleFunc("POST /v1/admin/campaigns/search", s.wrap(s.searchCampaigns, "admin"))
	m.HandleFunc("POST /v1/admin/releases/history", s.wrap(s.searchReleases, "admin"))
	m.HandleFunc("POST /v1/admin/releases/exceptions", s.wrap(s.searchUpdateExceptions, "admin"))
	m.HandleFunc("POST /v1/admin/releases/config-history", s.wrap(s.searchConfigHistory, "admin"))
}

type historyFilter struct {
	Conditions []filterCondition `json:"conditions"`
	Offset     int               `json:"offset"`
}

// The projection and order are controlled by the server. Do not expose helper columns
// used for searching staff names or ordering within a second.
func (s *Server) searchHistory(q *request, source, ordering string, fields map[string]filterColumn, scope ...any) (any, error) {
	var f historyFilter
	if q.decode(&f) != nil || f.Offset < 0 || f.Offset > 10000000 {
		return nil, bad
	}
	clause, args, e := filterSQL(fields, f.Conditions, append([]any{f.Offset}, scope...))
	if e != nil {
		return nil, e
	}
	var out json.RawMessage
	stmt := `WITH hits AS (SELECT * FROM (` + source + `) src WHERE true ` + clause + `)
 SELECT jsonb_build_object('total',(SELECT count(*) FROM hits),'items',coalesce(
 (SELECT jsonb_agg(to_jsonb(result_row)-'sort_key'-'staff_name') FROM
 (SELECT * FROM hits ORDER BY ` + ordering + ` LIMIT 50 OFFSET $1) result_row),'[]'::jsonb))`
	e = s.DB.QueryRow(q, stmt, args...).Scan(&out)
	return out, e
}

func (s *Server) searchAudit(q *request) (any, error) {
	return s.searchHistory(q, `SELECT e.id,floor(extract(epoch FROM e.occurred))::bigint AS at,e.actor,e.role,e.action,e.target,e.outcome,e.reason,e.changes,k.title AS task_title,e.occurred sort_key,coalesce(nullif(s.name,''),e.actor) actor_name
 FROM audit_events e LEFT JOIN `+taskKinds(q)+` LEFT JOIN staff s ON e.actor=s.id`, "sort_key DESC,id DESC",
		map[string]filterColumn{"id": {"id", "text"}, "actor": {"actor", "text"}, "name": {"actor_name", "text"}, "role": {"role", "roles"}, "action": {"action", "text"}, "target": {"target", "text"}, "outcome": {"outcome", "choice"}, "at": {"at", "date"}, "reason": {"reason", "text"}})
}
func (s *Server) searchReleases(q *request) (any, error) {
	return s.searchHistory(q, `SELECT revision,platform,action,published,version,build FROM client_release_history`, "revision DESC", map[string]filterColumn{
		"revision": {"revision", "number"}, "platform": {"platform", "choice"}, "action": {"action", "choice"}, "published": {"published", "date"}, "version": {"version", "text"}, "build": {"build", "number"},
	})
}
func (s *Server) searchUpdateExceptions(q *request) (any, error) {
	// The date is the last report for this build and error, not an arbitrary device sample.
	return s.searchHistory(q, `SELECT platform,build,step,max(recorded) recorded,count(*) devices FROM desktop_update_events
 WHERE deployment=$2 AND step IN ('install_failed','download_failed','rollback','restore_failed') GROUP BY platform,build,step`, "recorded DESC,platform,build DESC,step", map[string]filterColumn{
		"platform": {"platform", "choice"}, "step": {"step", "choice"}, "recorded": {"recorded", "date"}, "build": {"build", "number"}, "devices": {"devices", "number"},
	}, remote.PanelDeployment)
}
func (s *Server) searchConfigHistory(q *request) (any, error) {
	b := s.distribution.Load()
	deployment := ""
	if b != nil {
		deployment = b.Deployment
	}
	return s.searchHistory(q, `SELECT revision,digest,summary,(summary->>'published')::bigint published,(summary->>'expires')::bigint expires,summary->>'api' api FROM release_history WHERE deployment=$2 AND deployment<>''`, "revision DESC", map[string]filterColumn{
		"revision": {"revision", "number"}, "published": {"published", "date"}, "expires": {"expires", "date"}, "digest": {"digest", "text"}, "api": {"api", "text"},
	}, deployment)
}
func (s *Server) searchCampaigns(q *request) (any, error) {
	return s.searchHistory(q, campaignReceipts, "created DESC,key", map[string]filterColumn{
		"key": {"key", "text"}, "title": {"title", "text"}, "scope": {"scope", "choice"}, "author": {"author", "text"}, "created": {"created", "date"}, "count": {"count", "number"}, "redeemed": {"redeemed", "number"},
	})
}
func (s *Server) searchRefunds(q *request) (any, error) {
	const numbered = `SELECT r.*, n.number AS record_no FROM (` + refundRows + `) r JOIN order_numbers n ON n.order_id=r."order"`
	return s.searchHistory(q, numbered, "CASE WHEN state='review' THEN created END ASC NULLS LAST,created DESC,reference",
		map[string]filterColumn{
			"reference": {"reference", "text"}, "order_no": {"order_no", "text"},
			"record_no": {"record_no", "number"}, "id": {`"order"`, "text"},
			"state": {"state", "choice"}, "created": {"created", "date"}, "amount": {"amount", "money"},
		})
}
