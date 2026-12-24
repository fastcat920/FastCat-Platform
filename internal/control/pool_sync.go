package control

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// The queue is the difference between an approved target and the published
// plans. It survives restarts, coalesces edits and never competes with a
// manual rollout. A failed source remains pinned until explicitly retried.
const poolCandidates = ` FROM route_jobs j
 JOIN lines l ON l.id=j.line_id
 JOIN front_pools p ON p.id=j.plan->'input'->>'pool'
 LEFT JOIN pool_sync_failures f ON f.source=j.id AND f.target>=p.sync_version
 LEFT JOIN route_jobs t ON t.line_id=j.line_id AND t.state='pending'
 WHERE j.state='active' AND p.sync_version>COALESCE((j.plan->>'pool_version')::bigint,0)`
const enrolledReady = ` AND (p.sync_actor NOT LIKE 'enroll:%' OR NOT EXISTS(
    SELECT FROM jsonb_array_elements(p.members) m JOIN machines h ON h.id=m->>'machine' WHERE h.seen IS NULL))`
const poolReady = poolCandidates + ` AND l.enabled AND f.source IS NULL AND t.id IS NULL` + enrolledReady

func (s *Server) poolSyncStatus(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT * FROM (SELECT p.id AS pool,l.id AS line,l.name,p.version,
 CASE WHEN t.plan->>'sync_of'=j.id THEN 'deploying' WHEN NOT l.enabled THEN 'paused'
 WHEN t.id IS NOT NULL THEN 'waiting' WHEN f.source IS NOT NULL THEN 'failed' ELSE 'queued' END,
 COALESCE(f.reason,'')`+poolCandidates+` UNION ALL SELECT p.id,l.id,l.name,p.version,
 CASE WHEN t.plan->'rollout'->>'pool'=p.id THEN 'deploying' WHEN NOT l.enabled THEN 'paused'
 WHEN t.id IS NOT NULL THEN 'waiting' WHEN f.source IS NOT NULL THEN 'failed' ELSE 'queued' END,
 COALESCE(f.reason,'')`+roleCandidates+") sync ORDER BY pool,name,line")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.PoolSync])
}

func (s *Server) retryPoolSync(q *request) (any, error) {
	var req api.TemplateDelete
	key := q.r.PathValue("id")
	if s.CA == nil || !hostID.MatchString(key) || q.decode(&req) != nil || req.Version < 1 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		t, e := tx.Exec(q, `UPDATE front_pools SET sync_version=version,sync_actor=$3 WHERE id=$1 AND version=$2`, key, req.Version, q.staff.ID)
		if e != nil {
			return e
		}
		if t.RowsAffected() == 0 {
			return conflict
		}
		if _, err := tx.Exec(q, `DELETE FROM role_sync_failures WHERE pool_id=$1`, key); err != nil {
			return err
		}
		_, e = tx.Exec(q, `DELETE FROM pool_sync_failures f USING route_jobs j WHERE j.id=f.source AND j.state='active' AND j.plan->'input'->>'pool'=$1`, key)
		return e
	})
	return api.Result{OK: err == nil}, err
}

func (s *Server) stagePoolChanges(ctx context.Context) error {
	if s.CA == nil {
		return nil
	}
	rows, e := s.DB.Query(ctx, "SELECT j.id"+poolReady+" ORDER BY j.created,j.id LIMIT 8")
	if e != nil {
		return e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return e
	}
	var failures []error
	for _, key := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			q := &request{Context: ctx, zone: s.GTMZone}
			if e := lockPlan(q, tx); e != nil {
				return e
			}
			var previous api.RoutePlan
			var pool api.FrontPool
			var current api.RouteInput
			e := tx.QueryRow(q, `SELECT j.plan,p.id,p.name,p.version,p.strategy,p.members,p.sync_actor,
 l.name,l.revision,l.rate_bp,ARRAY(SELECT plan_id FROM plan_lines pl WHERE pl.line_id=l.id ORDER BY plan_id)`+poolReady+
				" AND j.id=$1 FOR UPDATE OF j,l", key).Scan(&previous, &pool.ID, &pool.Name, &pool.Version, &pool.Strategy, &pool.Members, &q.staff.ID,
				&current.Name, &current.Revision, &current.Rate, &current.Plans)
			if errors.Is(e, pgx.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
			previous.Input.Name, previous.Input.Rate, previous.Input.Plans = current.Name, current.Rate, current.Plans
			previous.Input.Line, previous.Input.Revision = previous.Line, current.Revision
			b, e := replaceMembers(q, tx, previous, pool)
			if e != nil {
				var issue api.Error
				if !errors.As(e, &issue) {
					return e
				}
				_, e = tx.Exec(q, `INSERT INTO pool_sync_failures(source,target,reason) VALUES($1,$2,$3)
 ON CONFLICT(source) DO UPDATE SET target=excluded.target,reason=excluded.reason`, key, pool.Version, issue.Code)
				return e
			}
			_, e = stageRoute(q, tx, b)
			return e
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// A pool edit does not republish unrelated policy drafts or rotate the
// shared exit identity. Retain each front and its entire ordered chain together.
func replaceMembers(q *request, tx pgx.Tx, old api.RoutePlan, pool api.FrontPool) (*routeBuild, error) {
	return buildMembers(q, tx, old, pool, "sync-"+id()[:32], map[string]*routeHost{})
}

func buildMembers(q *request, tx pgx.Tx, old api.RoutePlan, pool api.FrontPool, key string, shared map[string]*routeHost) (*routeBuild, error) {
	var merged *routeBuild
	for i, path := range routePaths(old) {
		copy := old
		copy.Nodes = path.Nodes
		copy.Alternates = nil
		if i != 0 {
			copy.Input.Port, copy.Input.RelayPort = 0, 0
			copy.Input.ExtraRelays = slices.Clone(old.Input.ExtraRelays)
			for j := range copy.Input.ExtraRelays {
				copy.Input.ExtraRelays[j].Port = 0
			}
		}
		b, err := replaceBranch(q, tx, copy, pool, key, path.Rank, shared)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			merged = b
			continue
		}
		merged.plan.Alternates = append(merged.plan.Alternates, api.RouteVariant{Rank: path.Rank, Nodes: b.plan.Nodes})
		for k, v := range b.retained {
			merged.retained[k] = v
		}
		for k, v := range b.specs {
			merged.specs[k] = v
		}
	}
	raw, e := json.Marshal([]any{merged.plan, merged.specs})
	if e != nil {
		return nil, e
	}
	merged.plan.Digest = api.Hash(raw)
	return merged, nil
}

func replaceBranch(q *request, tx pgx.Tx, old api.RoutePlan, pool api.FrontPool, key string, rank int, shared map[string]*routeHost) (*routeBuild, error) {
	plan := old
	plan.EntryUpdate = ""
	plan.Rollout = nil
	plan.SyncOf = old.Input.Key

	plan.Input.Folder = ""
	plan.Input.AccessGroups = nil
	plan.Input.Key = key
	plan.Digest = ""
	plan.Nodes = nil
	plan.PoolName, plan.PoolVersion, plan.Strategy = pool.Name, pool.Version, pool.Strategy
	b := &routeBuild{variant: rank, plan: plan, retained: map[string]bool{}, hosts: shared, specs: map[string]json.RawMessage{}}
	exit := nodeOf(old, "exit")
	if exit.ID == "" || pool.ID != old.Input.Pool || len(pool.Members) == 0 {
		return nil, bad
	}
	fronts := map[string]api.RouteNode{}
	tunnels := map[int][]api.RouteNode{}
	var fixed []api.RouteNode
	hosts := map[string]bool{}
	for _, n := range old.Nodes {
		switch n.Role {
		case "front":
			fronts[n.Machine] = n
		case "tunnel":
			tunnels[n.Branch] = append(tunnels[n.Branch], n)
			hosts[n.Machine] = true
		default:
			fixed = append(fixed, n)
			hosts[n.Machine] = true
		}
	}
	resolved := old.Input
	if old.Input.Delivery != "" {
		resolved.Port = nodeOf(old, "front").Port
		if resolved.Port == 0 {
			return nil, bad
		}
	}
	if old.Input.Mode == "tunnel" {
		if len(tunnels[0]) != len(relayHops(old.Input)) {
			return nil, bad
		}
		resolved.Relay = tunnels[0][0].Machine
		resolved.ExtraRelays = slices.Clone(old.Input.ExtraRelays)
		for j := range resolved.ExtraRelays {
			resolved.ExtraRelays[j].Machine = tunnels[0][j+1].Machine
		}
	}
	members := pool.Members
	if pool.Strategy == "fixed" {
		members = members[:1]
	}
	for _, m := range members {
		if hosts[m.Machine] {
			return nil, api.Error{Code: "route_cycle"}
		}
		hosts[m.Machine] = true
	}
	ids := make([]string, 0, len(hosts))
	for k := range hosts {
		ids = append(ids, k)
	}
	slices.Sort(ids)
	for _, k := range ids {
		if shared[k] != nil {
			continue
		}
		h, e := reserveHost(q, tx, k)
		if e != nil {
			return nil, e
		}
		b.hosts[k] = h
	}
	retain := func(n api.RouteNode) {
		b.retained[n.ID] = true
		b.plan.Nodes = append(b.plan.Nodes, n)
	}
	for i, m := range members {
		if n, ok := fronts[m.Machine]; ok {
			prior := n.Branch
			n.Branch, n.Weight = i, m.Weight
			retain(n)
			if len(tunnels[prior]) != len(relayHops(resolved)) {
				return nil, bad
			}
			for _, relay := range tunnels[prior] {
				relay.Branch = i
				retain(relay)
			}
			continue
		}
		if resolved.GTMDomain == b.hosts[m.Machine].address || resolved.ManagedDNS && !validManagedAddress(b.hosts[m.Machine].address) {
			return nil, api.Error{Code: "gtm_ip"}
		}
		branch, err := b.addBranch(resolved, m, i, true)
		if err != nil {
			return nil, err
		}
		if err = b.configureBranch(branch, exit); err != nil {
			return nil, err
		}
	}
	for _, n := range fixed {
		retain(n)
	}
	return b, nil
}
