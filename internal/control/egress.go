package control

import (
	"context"
	"encoding/json"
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
	m.HandleFunc("POST /v1/admin/egress/import", s.wrap(s.importBoard, "admin"))
	m.HandleFunc("GET /v1/admin/proxies", s.wrap(s.proxyList, "admin"))
	m.HandleFunc("POST /v1/admin/proxies/save", s.wrap(s.proxySave, "admin"))
	m.HandleFunc("POST /v1/admin/proxies/{id}/remove", s.wrap(s.proxyRemove, "admin"))
	m.HandleFunc("POST /v1/admin/proxies/{id}/probe", s.wrap(s.proxyProbe, "admin"))
	m.HandleFunc("GET /v1/agent/egress/{id}", s.wrap(s.agentEgress, "agent"))
	m.HandleFunc("GET /v1/admin/egress", s.wrap(s.egressList, "admin"))
	m.HandleFunc("POST /v1/admin/egress/{id}/simulate", s.wrap(s.simulateEgress, "admin"))
	m.HandleFunc("POST /v1/admin/egress/save", s.wrap(s.egressSave, "admin"))
	m.HandleFunc("POST /v1/admin/egress/{id}/remove", s.wrap(s.egressRemove, "admin"))
	m.HandleFunc("POST /v1/admin/routes/batch/preview", s.wrap(s.previewRouteBatch, "admin"))
	m.HandleFunc("POST /v1/admin/routes/batch/apply", s.wrap(s.applyRouteBatch, "admin"))
}
func (s *Server) egressRemove(q *request) (any, error) {
	return s.removeTemplate(q, `DELETE FROM egress_policies WHERE NOT EXISTS(SELECT FROM egress_policies WHERE board->>'action'='group' AND board->'match' ? $1) AND id=$1 AND version=$2 AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE state IN ('active','pending') AND plan->'input'->>'policy'=$1)`)
}

const policySelect = `SELECT id,name,version,fallback,dns,rules FROM egress_policies`

func (s *Server) egressList(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT number,board,id,name,version,fallback,dns,rules FROM egress_policies ORDER BY number")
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
func (s *Server) simulateEgress(q *request) (any, error) {
	var v struct {
		Version                   int64
		Target, Resolved, Network string
		Port                      uint16
	}
	if q.decode(&v) != nil || v.Version < 1 || len(v.Target) > 512 || len(v.Resolved) > 64 {
		return nil, bad
	}
	var out policy.Preview
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var p api.EgressPolicy
		err := tx.QueryRow(q, policySelect+" WHERE id=$1 AND coalesce(board->>'unsupported','')=''", q.r.PathValue("id")).Scan(&p.ID, &p.Name, &p.Version, &p.Default, &p.DNS, &p.Rules)
		if err != nil {
			return err
		}
		if v.Version != p.Version {
			return conflict
		}
		cfg := policy.Config{Default: p.Default, DNS: p.DNS}
		if strings.HasPrefix(p.Default, "bundle:") {
			view, err := s.snapshot(q, tx, p.ID)
			if err != nil {
				return err
			}
			cfg = view.Config
		} else {
			for _, r := range p.Rules {
				cfg.Rules = append(cfg.Rules, policy.Rule(r))
			}
		}
		out, err = policy.Simulate(cfg, v.Network, strings.TrimSpace(v.Target), strings.TrimSpace(v.Resolved), v.Port)
		if err != nil {
			return bad
		}
		return nil
	})
	return out, err
}

func (s *Server) egressSave(q *request) (any, error) {
	var p api.EgressPolicy
	if q.decode(&p) != nil {
		return nil, bad
	}
	if p.ID == "" && p.Version == 0 {
		p.ID = "policy-" + id()[:14]
	}
	if p.Board == nil {
		if strings.HasPrefix(p.Default, "bundle:") {
			return nil, bad
		}
		for _, r := range p.Rules {
			if strings.HasPrefix(r.Action, "bundle:") {
				return nil, bad
			}
		}
	}
	var imported policy.Proxy
	var proxyKey string
	if p.Board != nil {
		if p.Board.Action == "route" || p.Board.Action == "route_ip" || p.Board.Action == "default_out" {
			if x, err := parseOutbound(strings.TrimSpace(p.Board.Value)); err == nil {
				imported = x
				proxyKey = "px-" + id()[:16]
				p.Board.Value = "proxy:" + proxyKey
			}
		}
		if e := compileBoard(&p); e != nil {
			return nil, e
		}
	}
	p.Name = strings.TrimSpace(p.Name)
	p.DNS = strings.TrimSpace(p.DNS)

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
	groups, ids, e := policyRefs(p)
	if e != nil {
		return nil, e
	}
	query := `UPDATE egress_policies SET name=$2,fallback=$3,dns=$4,rules=$5,board=$7,version=version+1 WHERE id=$1 AND version=$6 RETURNING version`
	if p.Version == 0 {
		query = `INSERT INTO egress_policies(id,name,fallback,dns,rules,version,board) VALUES($1,$2,$3,$4,$5,$6::bigint+1,$7) RETURNING version`
	}
	if proxyKey != "" && p.Board.Unsupported != "" {
		return nil, bad
	}
	validate := func(tx pgx.Tx) error {
		if proxyKey != "" {
			raw, _ := json.Marshal(imported)
			sealed := s.proxyCipher().Seal(nil, nil, raw, []byte(proxyKey))
			imported.Password = ""
			if _, err := tx.Exec(q, "INSERT INTO native_proxies(id,name,public,secret,version) VALUES($1,$2,$3,$4,1)", proxyKey, p.Name+" · "+proxyKey[3:9], imported, sealed); err != nil {
				return err
			}
		}
		return s.validateDynamic(q, tx, p.ID)
	}
	e = s.saveCheckedTemplate(q, validate, ids, groups, query, &p.Version, p.ID, p.Name, p.Default, p.DNS, p.Rules, p.Version, p.Board)
	if e == pgx.ErrNoRows {
		return nil, conflict
	}
	return p, e
}

func (r *routeBuild) loadEgress(q *request, tx pgx.Tx) (api.EgressPolicy, error) {
	in := r.plan.Input
	if in.Policy != "" {
		if !hostID.MatchString(in.Policy) || in.Outlet != "" || in.OutletPool != "" {
			return api.EgressPolicy{}, bad
		}
		if r.source != nil {
			if r.source.Policy == nil || r.source.Policy.ID != in.Policy {
				return api.EgressPolicy{}, conflict
			}
			r.plan.Policy = r.source.Policy
		} else {
			var p api.EgressPolicy
			if err := tx.QueryRow(q, policySelect+" WHERE id=$1 AND coalesce(board->>'unsupported','')='' FOR SHARE", in.Policy).Scan(&p.ID, &p.Name, &p.Version, &p.Default, &p.DNS, &p.Rules); err != nil {
				return p, err
			}
			r.plan.Policy = &p
		}
		return *r.plan.Policy, nil
	}
	if in.OutletPool != "" {
		if in.Outlet != "" {
			return api.EgressPolicy{}, bad
		}
		return api.EgressPolicy{Default: "pool:" + in.OutletPool}, nil
	}
	if in.Outlet != "" {
		return api.EgressPolicy{Default: "exit:" + in.Outlet}, nil
	}
	return api.EgressPolicy{Default: "direct"}, nil
}

// Resolve each action on a copy so the panel retains its pinned group and
// every service only sees its existing concrete outlet protocol.
func mapActions(p api.EgressPolicy, mapAction func(string) string) api.EgressPolicy {
	p.Default = mapAction(p.Default)
	p.Rules = slices.Clone(p.Rules)
	for i, r := range p.Rules {
		p.Rules[i].Action = mapAction(r.Action)
	}
	return p
}
func policyRefs(p api.EgressPolicy) ([]string, []string, error) {
	var groups, hosts []string
	invalid := false
	checked := mapActions(p, func(action string) string {
		if id, ok := strings.CutPrefix(action, "pool:"); ok {
			if !hostID.MatchString(id) {
				invalid = true
			}
			if !slices.Contains(groups, id) {
				groups = append(groups, id)
			}
			return "exit:" + id
		}
		if id, ok := strings.CutPrefix(action, "exit:"); ok && !slices.Contains(hosts, id) {
			hosts = append(hosts, id)
		}
		return action
	})
	if invalid || len(groups)+len(hosts) > 8 {
		return nil, nil, api.Error{Code: "invalid_policy"}
	}
	_, _, err := compileEgress(checked)
	return groups, hosts, err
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
