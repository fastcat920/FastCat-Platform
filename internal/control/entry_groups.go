package control

import (
	"encoding/json"
	"slices"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// A machine may belong to several groups. Explicit overrides come first,
// followed by each group in selection order. Re-use approved snapshots when
// rolling just one group, including when a downstream pool changes.
func (r *routeBuild) combinedEntries(q *request, tx pgx.Tx) ([]api.FrontMember, error) {
	in := r.plan.Input
	members := slices.Clone(in.Fronts)
	seen := map[string]bool{}
	for _, m := range members {
		if seen[m.Machine] {
			return nil, bad
		}
		seen[m.Machine] = true
	}
	for i, id := range in.EntryPools {
		if slices.Contains(in.EntryPools[:i], id) {
			return nil, bad
		}
		var p api.FrontPool
		if r.source != nil && id != r.refresh {
			idx := slices.IndexFunc(r.source.EntryGroups, func(g api.FrontPool) bool { return g.ID == id })
			if idx < 0 {
				return nil, conflict
			}
			p = r.source.EntryGroups[idx]
		} else {
			var err error
			p, err = readServerPool(q, tx, id)
			if err != nil {
				return nil, err
			}
		}
		if len(p.Members) == 0 || len(p.Members) > 8 {
			return nil, api.Error{Code: "group_size"}
		}
		r.plan.EntryGroups = append(r.plan.EntryGroups, p)
		for _, m := range p.Members {
			if !seen[m.Machine] {
				members = append(members, m)
				seen[m.Machine] = true
			}
			if p.Strategy == "fixed" {
				break
			}
		}
	}
	if len(members) == 0 || len(members) > 8 {
		return nil, api.Error{Code: "group_size"}
	}
	return members, nil
}

func refreshRouteGroup(q *request, tx pgx.Tx, old api.RoutePlan, in api.RouteInput, group string) (*routeBuild, error) {
	i := slices.Index(in.EntryPools, group)
	if i < 0 {
		return buildRoute(q, tx, in, map[string]*routeHost{}, &old, group)
	}
	r := &routeBuild{source: &old, refresh: group, plan: api.RoutePlan{Input: in}}
	members, err := r.combinedEntries(q, tx)
	if err != nil {
		return nil, err
	}
	source := old.Input.Key
	old.Input = in
	old.Input.Key = source
	b, err := replaceMembers(q, tx, old, api.FrontPool{Strategy: in.FrontStrategy, Members: members})
	if err != nil {
		return nil, err
	}
	b.plan.EntryGroups = r.plan.EntryGroups
	b.plan.SyncOf = ""
	b.plan.Rollout = &api.PoolRollout{Source: source, Pool: group, Version: r.plan.EntryGroups[i].Version}
	b.plan.Digest = ""
	raw, err := json.Marshal([]any{b.plan, b.specs})
	if err != nil {
		return nil, err
	}
	b.plan.Digest = api.Hash(raw)
	return b, nil
}
