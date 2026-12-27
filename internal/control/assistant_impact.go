package control

import (
	"encoding/json"
	"github.com/jackc/pgx/v5"
)

func (s *Server) aiUsageHistory(q *request) (any, error) {
	return s.searchHistory(q, `SELECT seq,provider,model,purpose,success,input_tokens AS input,output_tokens AS output,duration,at,reason,cost,provider_id,model_id FROM support_ai_usage`, "seq DESC", map[string]filterColumn{
		"provider": {"provider", "text"}, "model": {"model", "text"}, "purpose": {"purpose", "choice"}, "success": {"success", "bool"}, "at": {"at", "date"},
		"input": {"input", "number"}, "output": {"output", "number"}, "duration": {"duration", "number"}, "model_id": {"model_id", "text"}, "provider_id": {"provider_id", "text"},
	})
}

type aiImpactReport struct {
	Bindings    json.RawMessage `json:"bindings"`
	Revision    string          `json:"revision"`
	Calls       int64           `json:"calls"`
	Failures    int64           `json:"failures"`
	LastFailure int64           `json:"last_failure"`
	LastPurpose string          `json:"last_purpose"`
}

// Compute live dependencies under the same catalogue lock used by aiChange.
// Telemetry is intentionally excluded from the change token.
func aiBindings(q *request, db rowsReader, kind, key string) (aiImpactReport, error) {
	var v aiImpactReport
	rows, err := projection(q, db, `WITH models AS (
  SELECT m.id,m.name,m.kind,m.is_default,m.revision,m.enabled AND p.enabled AS online,p.revision AS provider_revision
  FROM support_ai_models m JOIN support_ai_providers p ON p.id=m.provider
  WHERE ($1='model' AND m.id=$2) OR ($1='provider' AND m.provider=$2)
 ), dependencies AS (
 SELECT m.id,m.name,m.kind,m.revision,m.provider_revision,m.online AND a.enabled AS active,a.name AS target,
 CASE WHEN m.id=a.model THEN 'primary' ELSE 'fallback' END AS role,a.revision AS target_revision,a.id AS target_id
 FROM models m JOIN support_ai_agents a ON m.id IN (a.model,a.fallback)
 UNION ALL
 SELECT m.id,m.name,m.kind,m.revision,m.provider_revision,m.online AND c.enabled,c.name,'collection',c.revision,c.id
 FROM models m JOIN support_ai_collections c ON m.id=c.embedding
 UNION ALL
 SELECT m.id,m.name,m.kind,m.revision,m.provider_revision,m.online,m.name,'default',m.revision,m.id
 FROM models m WHERE m.is_default
 ) SELECT * FROM dependencies ORDER BY id,role,target_id`, kind, key)
	if err != nil {
		return v, err
	}
	v.Bindings = rows
	v.Revision = digest([]any{kind, key, rows})
	return v, nil
}
func confirmAIStop(q *request, tx pgx.Tx, kind, key, token string) error {
	report, err := aiBindings(q, tx, kind, key)
	if err != nil {
		return err
	}
	var bindings []struct{ Active bool }
	if err = json.Unmarshal(report.Bindings, &bindings); err != nil {
		return err
	}
	for _, x := range bindings {
		if x.Active && token != report.Revision {
			return conflict
		}
	}
	return nil
}
func (s *Server) aiImpact(q *request) (any, error) {
	kind, key := q.r.PathValue("kind"), q.r.PathValue("id")
	if !shortName.MatchString(key) || (kind != "model" && kind != "provider") {
		return nil, bad
	}
	v, err := aiBindings(q, s.DB, kind, key)
	if err != nil {
		return nil, err
	}
	column := "model_id"
	if kind == "provider" {
		column = "provider_id"
	}
	err = s.DB.QueryRow(q, `SELECT count(*),count(*) FILTER (WHERE NOT success),coalesce(max(at) FILTER (WHERE NOT success),0),
 coalesce((SELECT purpose FROM support_ai_usage WHERE `+column+`=$1 AND NOT success ORDER BY at DESC,seq DESC LIMIT 1),'')
 FROM support_ai_usage WHERE `+column+`=$1`, key).Scan(&v.Calls, &v.Failures, &v.LastFailure, &v.LastPurpose)
	return v, err
}
