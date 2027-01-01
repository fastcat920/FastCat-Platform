package control

import "github.com/jackc/pgx/v5"

type migrationGroup struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Legacy int64   `json:"legacy_id"`
	Plans  int64   `json:"plans"`
	Old    []int64 `json:"old_rates"`
	Rates  []int64 `json:"rates"`
	Ready  int64   `json:"ready"`
}

func (s *Server) migrationGroups(q *request) (any, error) {
	var exists bool
	if err := s.DB.QueryRow(q, "SELECT to_regclass('fcboard_groups') IS NOT NULL").Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return []migrationGroup{}, nil
	}
	rows, err := s.DB.Query(q, `SELECT g.group_id,a.name,g.legacy_id,
 (SELECT count(*) FROM access_plans p WHERE p.group_id=g.group_id),
 ARRAY(SELECT root.rate FROM fcboard_node_groups b JOIN fcboard_nodes n USING(source,legacy_id)
 JOIN fcboard_nodes root ON root.source=n.source AND root.legacy_id=coalesce(nullif((n.definition->>'parent')::bigint,0),n.legacy_id)
 WHERE b.group_id=g.group_id AND n.enabled AND root.enabled AND NOT coalesce((n.definition->>'hidden')::boolean,false) ORDER BY root.rate),
 ARRAY(SELECT l.rate_bp FROM access_lines p JOIN lines l ON l.id=p.line_id WHERE p.group_id=g.group_id ORDER BY l.rate_bp),
 (SELECT count(*) FROM access_lines p JOIN available_lines v ON p.line_id=v.id JOIN lines l ON v.id=l.id JOIN agents ag ON ag.id=l.agent_id
 WHERE p.group_id=g.group_id AND l.enabled AND l.retired_at IS NULL AND ag.enabled AND ag.retired_at IS NULL
 AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived'))
 FROM fcboard_groups g JOIN access_groups a ON g.group_id=a.id ORDER BY a.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[migrationGroup])
}
