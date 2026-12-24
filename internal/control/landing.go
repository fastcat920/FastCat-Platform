package control

import (
	"reflect"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// A landing owns an FCP listener, certificate and, when configured, outlet
// services. Borrow only an exact, live snapshot. Never override its rules or
// attach a moving HA target to an independent route.
func (r *routeBuild) landing(q *request, tx pgx.Tx) ([]api.RouteNode, error) {
	in := r.plan.Input
	switch in.Landing {
	case "", "private", "auto":
		if in.SharedExit != "" {
			return nil, bad
		}
	case "shared":
		if !shortName.MatchString(in.SharedExit) {
			return nil, bad
		}
	default:
		return nil, bad
	}
	required := in.Landing == "shared"
	if !required && in.Landing != "auto" {
		return nil, nil
	}
	if in.Exit == "" || len(r.plan.Bindings) > 0 {
		if required {
			return nil, api.Error{Code: "landing_incompatible"}
		}
		return nil, nil
	}
	port := in.ExitPort
	if in.Mode == "direct" {
		port = in.Port
	}
	rows, err := tx.Query(q, `SELECT src.plan
 FROM machine_services m JOIN route_jobs src ON src.id=m.job
 JOIN agent_status s ON s.agent_id=m.agent_id
 JOIN agents a ON a.id=m.agent_id
 WHERE m.host_id=$1 AND m.enabled AND NOT m.standby AND a.scope='exit'
 AND ($2='' OR m.agent_id=$2) AND ($3::int=0 OR m.port=$3)
 AND src.plan->'input'->>'exit'=$1
 AND coalesce(src.plan->'input'->>'landing','')<>'private'
 AND coalesce(src.plan->'input'->>'policy','')=$4
 AND coalesce(src.plan->'input'->>'outlet','')=$5
 AND s.runtime->>'shared_landing'='true' AND s.runtime->>'diagnostics'='1'
 AND EXISTS (SELECT FROM route_slots slot JOIN route_jobs j ON slot.job=j.id
   WHERE slot.agent_id=m.agent_id AND j.state='active')
 AND NOT EXISTS (SELECT FROM managed_slots h WHERE h.job=m.job AND h.scope IN ('exit','outlet') AND NOT h.ready)
 ORDER BY (src.line_id=$6) DESC,m.port,m.agent_id`, in.Exit, in.SharedExit, port, in.Policy, in.Outlet, r.plan.Line)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var source api.RoutePlan
		if err = rows.Scan(&source); err != nil {
			return nil, err
		}
		if len(source.Bindings) != 0 || len(source.Alternates) != 0 || !reflect.DeepEqual(source.Policy, r.plan.Policy) {
			continue
		}
		var nodes []api.RouteNode
		for _, n := range source.Nodes {
			if n.Role != "exit" && n.Role != "outlet" {
				continue
			}
			h := r.hosts[n.Machine]
			if h == nil {
				return nil, conflict
			}
			n.Name, n.Version = h.name, h.version
			nodes = append(nodes, n)
		}
		if len(nodes) == 0 || nodes[0].Role != "exit" {
			return nil, conflict
		}
		r.plan.LandingSource = source.Line
		return nodes, nil
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if required {
		return nil, api.Error{Code: "landing_incompatible"}
	}
	return nil, nil
}
