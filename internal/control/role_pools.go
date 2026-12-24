package control

import (
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// A group behind the entry is scheduled per logical line. The client can
// continue using the same front protocol and the existing single-exit grant.
// Provision every permitted combination before making the route public.
const maxRoutePaths = 8

func allRouteNodes(p api.RoutePlan) []api.RouteNode {
	if len(p.Alternates) == 0 {
		return p.Nodes
	}
	nodes := slices.Clone(p.Nodes)
	for _, v := range p.Alternates {
		nodes = append(nodes, v.Nodes...)
	}
	return nodes
}
func routePaths(p api.RoutePlan) []api.RouteVariant {
	return append([]api.RouteVariant{{Rank: p.Rank, Nodes: p.Nodes}}, p.Alternates...)
}

func (r *routeBuild) bindGroup(q *request, tx pgx.Tx, role, id string) error {
	if id == "" {
		return nil
	}
	if id == r.plan.Input.Pool || slices.Contains(r.plan.Input.EntryPools, id) || slices.ContainsFunc(r.plan.Bindings, func(b api.RolePool) bool { return b.Pool.ID == id }) {
		return api.Error{Code: "route_cycle"}
	}
	if r.source != nil && id != r.refresh {
		for _, b := range r.source.Bindings {
			if b.Pool.ID == id && b.Role == role {
				r.plan.Bindings = append(r.plan.Bindings, b)
				return nil
			}
		}
		return conflict
	}
	p, err := readServerPool(q, tx, id)
	if err != nil {
		return err
	}
	if len(p.Members) < 1 || len(p.Members) > 8 {
		return api.Error{Code: "group_size"}
	}
	r.plan.Bindings = append(r.plan.Bindings, api.RolePool{Pool: p, Role: role})
	return nil
}

// Use the number of allocated primary services, rather than rapidly changing
// CPU readings. Preview and confirmation can only differ on real allocation
// changes. A weighted selection is stable across retries for the same line.
func (r *routeBuild) orderPool(b *api.RolePool) error {
	if len(b.Order) > 0 {
		return nil
	}
	members := slices.Clone(b.Pool.Members)
	switch b.Pool.Strategy {
	case "fixed":
		members = members[:1]
	case "failover":
	case "least":
		slices.SortStableFunc(members, func(a, b api.FrontMember) int {
			return (r.hosts[a.Machine].active+1)*b.Weight - (r.hosts[b.Machine].active+1)*a.Weight
		})
	case "auto":
		slices.SortStableFunc(members, func(a, b api.FrontMember) int { return r.hosts[a.Machine].active - r.hosts[b.Machine].active })
	case "weighted":
		total := 0
		for _, m := range members {
			if m.Weight < 1 || m.Weight > 100 {
				return bad
			}
			total += m.Weight
		}
		n, err := strconv.ParseUint(api.Hash([]byte(r.plan.Line + "\x00" + b.Pool.ID))[:16], 16, 64)
		if err != nil {
			return err
		}
		ticket := int(n % uint64(total))
		for i, m := range members {
			ticket -= m.Weight
			if ticket < 0 {
				members = append(members[i:], members[:i]...)
				break
			}
		}
	default:
		return bad
	}
	for _, m := range members {
		b.Order = append(b.Order, m.Machine)
	}
	return nil
}

func validLanding(in api.RouteInput) bool {
	if in.Exit != "" {
		return hostID.MatchString(in.Exit) && in.ExitPool == "" && len(in.ExitMembers) == 0 && in.ExitStrategy == ""
	}
	if in.ExitPool != "" {
		return hostID.MatchString(in.ExitPool) && len(in.ExitMembers) == 0 && in.ExitStrategy == ""
	}
	if len(in.ExitMembers) < 2 || len(in.ExitMembers) > 8 {
		return false
	}
	switch in.ExitStrategy {
	case "weighted", "failover", "auto":
	default:
		return false
	}
	for _, m := range in.ExitMembers {
		if !hostID.MatchString(m.Machine) || m.Weight < 1 || m.Weight > 100 {
			return false
		}
	}
	return true
}

func (r *routeBuild) compilePaths(q *request, tx pgx.Tx, fronts []api.FrontMember) error {
	in := r.plan.Input
	if in.Mode != "tunnel" && (in.Relay != "" || in.RelayPool != "" || len(in.ExtraRelays) > 0) || len(in.ExtraRelays) >= maxRelayHops {
		return bad
	}
	hops := relayHops(in)
	for _, h := range hops {
		if (h.Machine == "") == (h.Pool == "") || h.Port != 0 && (h.Port < 30000 || h.Port > 49999) {
			return bad
		}
	}
	if err := r.bindGroup(q, tx, "exit", in.ExitPool); err != nil {
		return err
	}
	if len(in.ExitMembers) > 0 {
		b := api.RolePool{Role: "exit", Pool: api.FrontPool{Strategy: in.ExitStrategy, Members: in.ExitMembers}}
		if r.source != nil {
			for _, pinned := range r.source.Bindings {
				if pinned.Role == "exit" {
					b = pinned
				}
			}
		}
		r.plan.Bindings = append(r.plan.Bindings, b)
	}
	for _, h := range hops {
		if err := r.bindGroup(q, tx, "tunnel", h.Pool); err != nil {
			return err
		}
	}
	policy, err := r.loadEgress(q, tx)
	if err != nil {
		return err
	}
	outletGroups, ids, err := policyRefs(policy)
	if err != nil {
		return err
	}
	for _, g := range outletGroups {
		if err := r.bindGroup(q, tx, "outlet", g); err != nil {
			return err
		}
	}
	if in.Exit != "" {
		ids = append(ids, in.Exit)
	}
	for _, h := range hops {
		if h.Machine != "" {
			ids = append(ids, h.Machine)
		}
	}
	for _, m := range fronts {
		ids = append(ids, m.Machine)
	}
	paths := 1
	for _, b := range r.plan.Bindings {
		members := b.Pool.Members
		if b.Pool.Strategy == "fixed" {
			members = members[:1]
		}
		paths *= len(members)
		if paths > maxRoutePaths {
			return api.Error{Code: "path_capacity"}
		}
		for _, m := range members {
			ids = append(ids, m.Machine)
		}
	}
	slices.Sort(ids)
	for i, id := range ids {
		if !hostID.MatchString(id) {
			return bad
		}
		if i > 0 && ids[i-1] == id {
			return api.Error{Code: "route_cycle"}
		}
		if r.hosts[id] != nil {
			continue
		}
		h, e := reserveHost(q, tx, id)
		if e != nil {
			return e
		}
		r.hosts[id] = h
	}
	if in.Line != "" && in.Mode != "direct" && r.source == nil {
		if updated, err := r.updateEntries(q, tx, fronts); updated || err != nil {
			return err
		}
	}
	for i := range r.plan.Bindings {
		if err := r.orderPool(&r.plan.Bindings[i]); err != nil {
			return err
		}
	}
	// Updating one group may reorder that group, but must not pre-empt
	// a healthy choice made in any other group after a manual or automatic
	// switch. Keep the mixed-radix path order used by materialize.
	if r.source != nil {
		stride := 1
		for _, b := range r.plan.Bindings {
			if b.Pool.ID != r.refresh {
				i := slices.IndexFunc(b.Order, func(host string) bool {
					return slices.ContainsFunc(r.source.Nodes, func(n api.RouteNode) bool { return n.Role == b.Role && n.Machine == host })
				})
				if i < 0 {
					return conflict
				}
				r.plan.Rank += i * stride
			}
			stride *= len(b.Order)
		}
	}
	borrowed, err := r.landing(q, tx)
	if err != nil {
		return err
	}
	for i := 0; i < paths; i++ {
		resolved, egress := r.materialize(i, policy)
		// A new variant must not take a port from the published path or from
		// another variant on a shared front, relay or exit.
		if i > 0 || r.source != nil {
			resolved.Port, resolved.ExitPort, resolved.RelayPort = 0, 0, 0
			for j := range resolved.ExtraRelays {
				resolved.ExtraRelays[j].Port = 0
			}
		}
		var nodes []api.RouteNode
		if old, ok := r.matchPath(resolved, egress); ok {
			nodes = old
			if r.retained == nil {
				r.retained = map[string]bool{}
			}
			for _, n := range nodes {
				r.retained[n.ID] = true
			}
		} else {
			part := &routeBuild{variant: i, hosts: r.hosts, specs: r.specs, plan: api.RoutePlan{Input: in, Line: r.plan.Line}}
			if err := part.buildPath(resolved, fronts, egress, borrowed); err != nil {
				return err
			}
			nodes = part.plan.Nodes
		}
		if i == r.plan.Rank {
			r.plan.Nodes = nodes
		} else {
			r.plan.Alternates = append(r.plan.Alternates, api.RouteVariant{Rank: i, Nodes: nodes})
		}
	}
	return nil
}

func (r *routeBuild) materialize(rank int, p api.EgressPolicy) (api.RouteInput, api.EgressPolicy) {
	in := r.plan.Input
	in.ExtraRelays = slices.Clone(in.ExtraRelays)
	chosen := map[string]string{}
	for _, b := range r.plan.Bindings {
		host := b.Order[rank%len(b.Order)]
		rank /= len(b.Order)
		switch b.Role {
		case "exit":
			in.Exit = host
		case "tunnel":
			if in.RelayPool == b.Pool.ID {
				in.Relay = host
			}
			for i, h := range in.ExtraRelays {
				if h.Pool == b.Pool.ID {
					in.ExtraRelays[i].Machine = host
				}
			}
		case "outlet":
			chosen[b.Pool.ID] = host
		}
	}
	return in, mapActions(p, func(action string) string {
		if group, ok := strings.CutPrefix(action, "pool:"); ok {
			return "exit:" + chosen[group]
		}
		return action
	})
}

// During a role-only rollout every other policy, group and entry stays pinned.
// A matching set of concrete hosts therefore identifies a complete reusable
// path. Groups may not overlap, including dormant alternatives.
func (r *routeBuild) matchPath(in api.RouteInput, p api.EgressPolicy) ([]api.RouteNode, bool) {
	if r.source == nil {
		return nil, false
	}
	_, outlets, err := policyRefs(p)
	if err != nil {
		return nil, false
	}
	for _, path := range routePaths(*r.source) {
		old := api.RoutePlan{Nodes: path.Nodes}
		if !sameRelayPath(old.Nodes, relayHops(in)) || nodeOf(old, "exit").Machine != in.Exit {
			continue
		}
		var actual []string
		for _, n := range path.Nodes {
			if n.Role == "outlet" {
				actual = append(actual, n.Machine)
			}
		}
		slices.Sort(outlets)
		slices.Sort(actual)
		if slices.Equal(actual, outlets) {
			return path.Nodes, true
		}
	}
	return nil, false
}

func sameRelayPath(nodes []api.RouteNode, hops []api.RelayHop) bool {
	for _, n := range nodes {
		if n.Role != "tunnel" || n.Branch != 0 {
			continue
		}
		if len(hops) == 0 || hops[0].Machine != n.Machine {
			return false
		}
		hops = hops[1:]
	}
	return len(hops) == 0
}
