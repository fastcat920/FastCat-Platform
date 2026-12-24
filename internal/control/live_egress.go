package control

import (
	"context"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/policy"
	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
	"strings"
)

func livePolicy(c policy.Config) bool {
	if strings.HasPrefix(c.Default, "proxy:") || strings.HasPrefix(c.Default, "bundle:") {
		return true
	}
	for _, r := range c.Rules {
		if strings.HasPrefix(r.Action, "proxy:") || strings.HasPrefix(r.Domain, "geosite:") || strings.HasPrefix(r.Prefix, "geoip:") {
			return true
		}
	}
	return false
}

// Groups contain ordinary policies only. Physical outlets need a deployment
// and cannot be added to a running topology by a rule-only update.
func (s *Server) snapshot(ctx context.Context, tx pgx.Tx, key string) (policy.Snapshot, error) {
	out := policy.Snapshot{Config: policy.Config{Default: "direct"}, Proxies: map[string]policy.Proxy{}}
	get := func(id string) (api.EgressPolicy, error) {
		var p api.EgressPolicy
		e := tx.QueryRow(ctx, "SELECT id,board,fallback,dns,rules FROM egress_policies WHERE id=$1 AND coalesce(board->>'unsupported','')=''", id).Scan(&p.ID, &p.Board, &p.Default, &p.DNS, &p.Rules)
		return p, e
	}
	p, e := get(key)
	if e != nil {
		return out, bad
	}
	members := []api.EgressPolicy{p}
	if p.Board != nil && p.Board.Action == "group" {
		members = nil
		seen := map[string]bool{}
		for _, id := range p.Board.Match {
			child, e := get(id)
			if e != nil || seen[id] || child.Board != nil && child.Board.Action == "group" {
				return out, bad
			}
			seen[id] = true
			members = append(members, child)
		}
	}
	add := func(a string) error {
		if tag, ok := strings.CutPrefix(a, "proxy:"); ok {
			if _, ok := out.Proxies[a]; !ok {
				v, e := s.proxyConfig(ctx, tx, tag)
				if e != nil {
					return bad
				}
				out.Proxies[a] = v
			}
		} else if a != "deny" && a != "direct" && !strings.HasPrefix(a, "dns:") {
			return bad
		}
		return nil
	}
	for i, m := range members {
		if m.Default != "direct" || m.Board != nil && m.Board.Action == "default_out" {
			if i != len(members)-1 {
				return out, bad
			}
			out.Config.Default = m.Default
		}
		if e := add(m.Default); e != nil {
			return out, e
		}
		if m.DNS != "" {
			if out.Config.DNS != "" && out.Config.DNS != m.DNS {
				return out, bad
			}
			out.Config.DNS = m.DNS
		}
		for _, r := range m.Rules {
			if e := add(r.Action); e != nil {
				return out, e
			}
			r.Priority = len(out.Config.Rules) + 1
			out.Config.Rules = append(out.Config.Rules, policy.Rule(r))
		}
	}
	if len(out.Proxies) > 32 || len(out.Config.Rules) > 4096 {
		return out, bad
	}
	_, e = policy.New(out.Config, nil, nil)
	if e != nil {
		return out, bad
	}
	return out, nil
}
func (s *Server) agentEgress(q *request) (any, error) {
	key := q.r.PathValue("id")
	var out policy.Snapshot
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var data []byte
		var spec service.Spec
		if tx.QueryRow(q, "SELECT spec FROM revisions WHERE agent_id=$1 ORDER BY rev DESC LIMIT 1", q.agent).Scan(&data) != nil || json.Unmarshal(data, &spec) != nil || spec.Role != "exit" {
			return forbidden
		}
		for _, c := range spec.Policies {
			if c.Default == "bundle:"+key {
				var err error
				out, err = s.snapshot(q, tx, key)
				return err
			}
		}
		return forbidden
	})
	return out, err
}
func (s *Server) validateDynamic(q *request, tx pgx.Tx, key string) error {
	rows, err := tx.Query(q, `SELECT id FROM egress_policies WHERE (board->>'action'='group' AND board->'match' ? $1) OR (id=$1 AND (fallback LIKE 'bundle:%' OR fallback LIKE 'proxy:%' OR EXISTS(SELECT FROM jsonb_array_elements(rules) r WHERE r->>'action' LIKE 'proxy:%' OR r->>'domain' LIKE 'geosite:%' OR r->>'prefix' LIKE 'geoip:%')))`, key)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.snapshot(q, tx, id); err != nil {
			return api.Error{Code: "invalid_policy"}
		}
	}
	return nil
}
