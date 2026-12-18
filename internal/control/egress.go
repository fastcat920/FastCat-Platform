package control

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/network/transit"
	"github.com/jackc/pgx/v5"
)

func (s *Server) egressHandlers(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/egress", s.wrap(s.egressList, "admin"))
	m.HandleFunc("POST /v1/admin/egress/save", s.wrap(s.egressSave, "admin"))
	m.HandleFunc("POST /v1/admin/egress/{id}/remove", s.wrap(s.egressRemove, "admin"))
	m.HandleFunc("POST /v1/admin/routes/batch/preview", s.wrap(s.previewRouteBatch, "admin"))
	m.HandleFunc("POST /v1/admin/routes/batch/apply", s.wrap(s.applyRouteBatch, "admin"))
}
func (s *Server) egressRemove(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM egress_policies WHERE id=$1 AND version=$2 AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE state IN ('active','pending') AND plan->'input'->>'policy'=$1)`)
}

const policySelect = `SELECT id,name,version,fallback,dns,rules FROM egress_policies`

func (s *Server) egressList(q *request) (any, error) {
	rows, e := s.DB.Query(q, policySelect+" ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.EgressPolicy])
}
func compileEgress(p api.EgressPolicy) (policy.Config, []string, error) {
	config := policy.Config{Default: p.Default, DNS: p.DNS}
	links := map[string]transit.DialTarget{}
	var ids []string
	add := func(action string) {
		if id, ok := strings.CutPrefix(action, "exit:"); ok && hostID.MatchString(id) && links[id] == nil {
			ids = append(ids, id)
			links[id] = func(context.Context, string, string) (net.Conn, error) { return nil, policy.ErrOutlet }
		}
	}
	add(p.Default)
	for _, r := range p.Rules {
		if r.Domain == "" && r.Prefix == "" && r.Network == "" && r.From == 0 || r.Priority > 1000000 {
			return config, nil, bad
		}
		add(r.Action)
		config.Rules = append(config.Rules, policy.Rule(r))
	}
	if _, e := policy.New(config, links, nil); e != nil || len(links) > 8 {
		return config, nil, api.Error{Code: "invalid_policy"}
	}
	slices.Sort(ids)
	return config, ids, nil
}
func (s *Server) egressSave(q *request) (any, error) {
	var p api.EgressPolicy
	if q.decode(&p) != nil {
		return nil, bad
	}
	p.Name = strings.TrimSpace(p.Name)
	p.DNS = strings.TrimSpace(p.DNS)
	if p.ID == "" && p.Version == 0 {
		p.ID = "policy-" + id()[:14]
	}
	if !hostID.MatchString(p.ID) || p.Version < 0 || p.Name == "" || len(p.Name) > 160 || len(p.Rules) > 256 || len(q.raw) > 48<<10 {
		return nil, bad
	}
	if p.Rules == nil {
		p.Rules = []api.EgressRule{}
	}
	slices.SortFunc(p.Rules, func(a, b api.EgressRule) int {
		if a.Priority < b.Priority {
			return -1
		}
		if a.Priority > b.Priority {
			return 1
		}
		return 0
	})
	_, ids, e := compileEgress(p)
	if e != nil {
		return nil, e
	}
	query := `UPDATE egress_policies SET name=$2,fallback=$3,dns=$4,rules=$5,version=version+1 WHERE id=$1 AND version=$6 RETURNING version`
	if p.Version == 0 {
		query = `INSERT INTO egress_policies(id,name,fallback,dns,rules,version) VALUES($1,$2,$3,$4,$5,$6::bigint+1) RETURNING version`
	}
	e = s.saveTemplate(q, ids, query, &p.Version, p.ID, p.Name, p.Default, p.DNS, p.Rules, p.Version)
	if e == pgx.ErrNoRows {
		return nil, conflict
	}
	return p, e
}

func (r *routeBuild) loadEgress(q *request, tx pgx.Tx) (policy.Config, []string, error) {
	id := r.plan.Input.Policy
	if id == "" {
		return policy.Config{Default: "direct"}, nil, nil
	}
	if !hostID.MatchString(id) {
		return policy.Config{}, nil, bad
	}
	var p api.EgressPolicy
	if e := tx.QueryRow(q, policySelect+" WHERE id=$1 FOR SHARE", id).Scan(&p.ID, &p.Name, &p.Version, &p.Default, &p.DNS, &p.Rules); e != nil {
		return policy.Config{}, nil, e
	}
	r.plan.Policy = &p
	return compileEgress(p)
}
func (r *routeBuild) setExit(exit api.RouteNode, cfg policy.Config, ids []string) error {
	name := api.AgentName(exit.ID, "exit")
	targets := map[string]service.Endpoint{}
	for i, host := range ids {
		outlet, e := r.listener(host, "outlet", 0, i)
		if e != nil {
			return e
		}
		if e = r.set(outlet, service.Spec{Endpoint: service.Endpoint{Peer: name}, Policies: map[string]policy.Config{"default": {Default: "direct"}}}); e != nil {
			return e
		}
		targets[host] = service.Endpoint{Address: outlet.Address, Peer: api.AgentName(outlet.ID, "outlet")}
	}
	return r.set(exit, service.Spec{ProbeName: name, Policies: map[string]policy.Config{r.plan.Line: cfg}, Outlets: targets})
}
