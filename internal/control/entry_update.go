package control

import (
	"net"
	"reflect"
	"slices"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// An operator editing entries should get the same continuity as a group
// rollout. Run this after role/cycle checks and before allocating any ports.
// Keep the old HA rank, never merge an unrelated policy or a new grant scope.
func (r *routeBuild) updateEntries(q *request, tx pgx.Tx, fronts []api.FrontMember) (bool, error) {
	in := r.plan.Input
	var old api.RoutePlan
	var plans []string
	var rate int64
	if err := tx.QueryRow(q, `SELECT j.plan,l.rate_bp,ARRAY(SELECT plan_id FROM plan_lines WHERE line_id=l.id ORDER BY plan_id)
 FROM route_jobs j JOIN lines l ON l.id=j.line_id WHERE j.state='active' AND l.id=$1 AND l.revision=$2`, in.Line, in.Revision).Scan(&old, &rate, &plans); err != nil {
		return false, err
	}
	current := slices.Clone(in.Plans)
	slices.Sort(current)
	if rate != in.Rate || !slices.Equal(current, plans) || !reflect.DeepEqual(old.Policy, r.plan.Policy) || len(old.Bindings) != len(r.plan.Bindings) {
		return false, nil
	}
	for i, binding := range r.plan.Bindings {
		prior := old.Bindings[i]
		if binding.Role != prior.Role || !reflect.DeepEqual(binding.Pool, prior.Pool) {
			return false, nil
		}
	}
	prev := old.Input
	// The prior editor did not have an explicit reuse preference.
	if prev.Landing == "" && in.Landing == "auto" {
		prev.Landing = "auto"
	}
	changed := prev.Front != in.Front || prev.Pool != in.Pool || !slices.Equal(prev.Fronts, in.Fronts) ||
		!slices.Equal(prev.EntryPools, in.EntryPools) || prev.FrontStrategy != in.FrontStrategy ||
		old.PoolVersion != r.plan.PoolVersion || !reflect.DeepEqual(old.EntryGroups, r.plan.EntryGroups) ||
		prev.Delivery != in.Delivery || prev.GTMDomain != in.GTMDomain || prev.ManagedDNS != in.ManagedDNS
	if !changed {
		return false, nil
	}
	// Empty port fields on edit mean preserve the current listeners.
	if in.ExitPort == 0 {
		in.ExitPort = prev.ExitPort
	}
	if in.RelayPort == 0 {
		in.RelayPort = prev.RelayPort
	}
	if in.Port == 0 {
		in.Port = prev.Port
	}
	if len(in.ExtraRelays) == len(prev.ExtraRelays) {
		in.ExtraRelays = slices.Clone(in.ExtraRelays)
		for i := range in.ExtraRelays {
			if in.ExtraRelays[i].Port == 0 {
				in.ExtraRelays[i].Port = prev.ExtraRelays[i].Port
			}
		}
	}
	prev.Key, prev.Line, prev.Revision, prev.Name, prev.Plans, prev.Rate = in.Key, in.Line, in.Revision, in.Name, in.Plans, in.Rate
	prev.Folder, prev.AccessGroups = "", nil
	in.AccessGroups = nil
	prev.Front, prev.Pool, prev.Fronts, prev.EntryPools, prev.FrontStrategy = in.Front, in.Pool, in.Fronts, in.EntryPools, in.FrontStrategy
	prev.Delivery, prev.GTMDomain, prev.ManagedDNS = in.Delivery, in.GTMDomain, in.ManagedDNS
	if len(prev.ExtraRelays) == 0 && len(in.ExtraRelays) == 0 {
		prev.ExtraRelays = nil
		in.ExtraRelays = nil
	}
	if !reflect.DeepEqual(prev, in) {
		return false, nil
	}
	for _, path := range routePaths(old) {
		port := 0
		for _, node := range path.Nodes {
			h := r.hosts[node.Machine]
			if node.Role == "front" {
				if !slices.ContainsFunc(fronts, func(m api.FrontMember) bool { return m.Machine == node.Machine }) {
					continue
				}
				if in.Delivery != "" {
					if port != 0 && port != node.Port {
						return false, nil
					}
					port = node.Port
					if h != nil && (h.address == in.GTMDomain || in.ManagedDNS && !validManagedAddress(h.address)) {
						return false, api.Error{Code: "gtm_ip"}
					}
				}
			}
			host, _, err := net.SplitHostPort(node.Address)
			if h == nil || err != nil || host != h.address {
				return false, nil
			}
		}
		if in.Delivery != "" && port != 0 && port != path.Nodes[0].Port {
			return false, nil
		}
	}
	source := old.Input.Key
	old.Input = in
	old.Input.Key = source
	old.EntryGroups = r.plan.EntryGroups
	pool := api.FrontPool{ID: in.Pool, Name: r.plan.PoolName, Version: r.plan.PoolVersion, Strategy: r.plan.Strategy, Members: fronts}
	b, err := buildMembers(q, tx, old, pool, in.Key, r.hosts)
	if err != nil {
		return false, err
	}
	b.plan.EntryUpdate, b.plan.SyncOf, b.plan.Digest = source, "", ""
	*r = *b
	return true, nil
}
