package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/network/policy"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"fastcat.local/platform/api"

	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
)

type routeBuild struct {
	variant  int
	source   *api.RoutePlan
	refresh  string
	retained map[string]bool
	plan     api.RoutePlan
	specs    map[string]json.RawMessage
	hosts    map[string]*routeHost
}
type routeHost struct {
	id, name, address string
	version           int64
	count, active     int
	ports             map[string]bool
}

func reserveHost(q *request, tx pgx.Tx, id string) (*routeHost, error) {
	var h routeHost
	var info api.MachineInfo
	var busy bool
	e := tx.QueryRow(q, `SELECT id,name,address,version,info,
 EXISTS(SELECT 1 FROM maintenance_tasks WHERE host_id=$1 AND state IN ('queued','running'))
 FROM machines WHERE id=$1 AND enabled AND seen>=now()-interval '30 seconds' FOR UPDATE`, id).Scan(&h.id, &h.name, &h.address, &h.version, &info, &busy)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, api.Error{Code: "machine_offline"}
	}
	if e != nil {
		return nil, e
	}
	if busy {
		return nil, api.Error{Code: "machine_busy"}
	}
	h.ports = map[string]bool{}
	for _, p := range info.Ports {
		h.ports[p] = true
	}
	rows, e := tx.Query(q, "SELECT transport||'/'||port,standby FROM machine_services WHERE host_id=$1 AND enabled UNION ALL SELECT (config->>'protocol')||'/'||(config->>'port'),true FROM server_forwards WHERE config->'hosts' ? $1", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var standby bool
		if e = rows.Scan(&p, &standby); e != nil {
			return nil, e
		}
		h.ports[p] = true
		if !standby {
			h.active++
		}
		h.count++
	}
	return &h, rows.Err()
}
func (r *routeBuild) listener(host, role string, port, branch int) (api.RouteNode, error) {
	h := r.hosts[host]
	if h == nil || h.count >= 128 {
		return api.RouteNode{}, api.Error{Code: "machine_full"}
	}
	proto := transport(role)
	if port == 0 {
		port = map[string]int{"exit": 30501, "front": 40501, "tunnel": 35501, "outlet": 45501}[role]
		for port <= 49999 && h.ports[proto+"/"+strconv.Itoa(port)] {
			port++
		}
	}
	tag := proto + "/" + strconv.Itoa(port)
	if port < 30000 || port > 49999 || h.ports[tag] {
		return api.RouteNode{}, api.Error{Code: "port_taken"}
	}
	h.ports[tag] = true
	h.count++
	if r.variant == 0 {
		h.active++
	}
	id := "svc-" + api.Hash([]byte(r.plan.Input.Key))[:18] + "-" + strconv.Itoa(len(r.plan.Nodes))
	if r.variant > 0 {
		id += "-v" + strconv.Itoa(r.variant)
	}
	n := api.RouteNode{ServiceSlot: api.ServiceSlot{ID: id, Port: port, Role: role, Transport: proto}, Machine: h.id, Name: h.name, Version: h.version, Address: net.JoinHostPort(h.address, strconv.Itoa(port)), Branch: branch}
	r.plan.Nodes = append(r.plan.Nodes, n)
	return n, nil
}
func (r *routeBuild) set(n api.RouteNode, s service.Spec) error {
	listen := "0.0.0.0"
	if a, e := netip.ParseAddrPort(n.Address); e == nil && a.Addr().Is6() {
		listen = "::"
	}
	s.Role = n.Role
	s.Listen = net.JoinHostPort(listen, strconv.Itoa(n.Port))
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	if _, e = service.Parse(b); e != nil || len(b) > 64<<10 {
		return bad
	}
	r.specs[n.ID] = b
	return nil
}

func planRoute(q *request, tx pgx.Tx, in api.RouteInput) (*routeBuild, error) {
	if e := lockPlan(q, tx); e != nil {
		return nil, e
	}
	return planRouteWith(q, tx, in, map[string]*routeHost{})
}
func planRouteWith(q *request, tx pgx.Tx, in api.RouteInput, hosts map[string]*routeHost) (*routeBuild, error) {
	return buildRoute(q, tx, in, hosts, nil, "")
}
func buildRoute(q *request, tx pgx.Tx, in api.RouteInput, hosts map[string]*routeHost, source *api.RoutePlan, refresh string) (*routeBuild, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !shortName.MatchString(in.Key) || len(in.Key) < 16 || in.Name == "" || len(in.Name) > 160 || !validLanding(in) || in.Rate < 100 || in.Rate > 100000 || len(in.Plans) > 1000 || in.Port != 0 && (in.Port < 30000 || in.Port > 49999) {
		return nil, bad
	}
	// A direct route has a single socket. A tunnel reserves a consecutive
	// relay port per branch only when an explicit base port was requested.
	if in.Mode == "direct" && in.ExitPort != 0 || in.Mode != "tunnel" && in.RelayPort != 0 {
		return nil, bad
	}
	for _, p := range []int{in.RelayPort, in.ExitPort} {
		if p != 0 && (p < 30000 || p > 49999) {
			return nil, bad
		}
	}
	line := in.Line
	if line == "" {
		if in.Revision != 0 {
			return nil, bad
		}
		line = "ln-" + api.Hash([]byte(in.Key))[:16]
	} else {
		var ok bool
		if !shortName.MatchString(line) || in.Revision < 1 {
			return nil, bad
		}
		e := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM lines l JOIN route_jobs j ON j.line_id=l.id AND j.state='active' WHERE l.id=$1 AND l.revision=$2 AND l.enabled)`, line, in.Revision).Scan(&ok)
		if e != nil {
			return nil, e
		}
		if !ok {
			return nil, conflict
		}
	}
	if err := prepareDelivery(q, &in, line); err != nil {
		return nil, err
	}
	if in.AccessGroups != nil && (in.Line != "" || len(in.AccessGroups) > 0) {
		if len(in.AccessGroups) > 1000 || !q.staff.HasRole("operator") {
			return nil, forbidden
		}
		var count int
		if err := tx.QueryRow(q, "SELECT count(*) FROM access_groups WHERE id=ANY($1)", in.AccessGroups).Scan(&count); err != nil {
			return nil, err
		}
		if count != len(in.AccessGroups) {
			return nil, conflict
		}
	}
	var count int
	if e := tx.QueryRow(q, `SELECT count(*) FROM plans WHERE id=ANY($1) AND id<>'未开通'`, in.Plans).Scan(&count); e != nil {
		return nil, e
	}
	if len(in.Plans) == 0 && len(in.AccessGroups) == 0 && in.Line != "" {
		var inherited bool
		if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM access_lines WHERE line_id=$1)", in.Line).Scan(&inherited); e != nil {
			return nil, e
		}
		if !inherited || in.AccessGroups != nil {
			return nil, bad
		}
		in.Plans = []string{}
	}
	if count != len(in.Plans) {
		return nil, bad
	}
	if in.Line != "" {
		if err := checkLineGroups(q, tx, line, in.AccessGroups, in.Plans); err != nil {
			return nil, err
		}
		if err := checkReplacement(q, tx, line, in.Plans); err != nil {
			return nil, err
		}
	}
	r := &routeBuild{source: source, refresh: refresh, plan: api.RoutePlan{Input: in, Line: line}, hosts: hosts, specs: map[string]json.RawMessage{}}
	if in.Folder != "" {
		if in.Line != "" || !hostID.MatchString(in.Folder) {
			return nil, bad
		}
		var ok bool
		if e := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM line_groups WHERE id=$1)", in.Folder).Scan(&ok); e != nil {
			return nil, e
		}
		if !ok {
			return nil, conflict
		}
	}
	fronts, e := r.chooseFronts(q, tx)
	if e != nil {
		return nil, e
	}
	if e = r.compilePaths(q, tx, fronts); e != nil {
		return nil, e
	}
	// The entry-only compiler shares code with automatic pool updates, which
	// clear previous membership instructions. Preserve this explicit edit.
	if r.plan.EntryUpdate != "" {
		r.plan.Input.AccessGroups = in.AccessGroups
	}
	if source != nil {
		for _, b := range r.plan.Bindings {
			if b.Pool.ID == refresh {
				r.plan.Rollout = &api.PoolRollout{Source: source.Input.Key, Pool: refresh, Version: b.Pool.Version}
			}
		}
		if r.plan.Rollout == nil {
			return nil, conflict
		}
	}
	raw, e := json.Marshal([]any{r.plan, r.specs})
	if e != nil {
		return nil, e
	}
	r.plan.Digest = api.Hash(raw)
	return r, nil
}

func (r *routeBuild) chooseFronts(q *request, tx pgx.Tx) ([]api.FrontMember, error) {
	in := r.plan.Input
	sources := 0
	if in.Front != "" {
		sources++
	}
	if in.Pool != "" {
		sources++
	}
	if len(in.Fronts) > 0 || len(in.EntryPools) > 0 {
		sources++
	} else if in.FrontStrategy != "" {
		return nil, bad
	}
	if in.Mode == "direct" && sources == 0 {
		return nil, nil
	}
	if (in.Mode != "forward" && in.Mode != "tunnel") || sources != 1 {
		return nil, bad
	}
	if in.Front != "" {
		return []api.FrontMember{{Machine: in.Front, Weight: 1}}, nil
	}
	if in.Pool != "" {
		if r.source != nil && in.Pool != r.refresh {
			r.plan.Strategy, r.plan.PoolName, r.plan.PoolVersion = r.source.Strategy, r.source.PoolName, r.source.PoolVersion
			var pinned []api.FrontMember
			for _, n := range r.source.Nodes {
				if n.Role == "front" {
					pinned = append(pinned, api.FrontMember{Machine: n.Machine, Weight: n.Weight})
				}
			}
			if len(pinned) == 0 {
				return nil, bad
			}
			return pinned, nil
		}
		pool, e := readServerPool(q, tx, in.Pool)
		if e != nil {
			return nil, e
		}
		if len(pool.Members) == 0 || len(pool.Members) > 8 {
			return nil, api.Error{Code: "group_size"}
		}
		r.plan.Strategy, r.plan.PoolVersion, r.plan.PoolName = pool.Strategy, pool.Version, pool.Name
		if pool.Strategy == "fixed" {
			return pool.Members[:1], nil
		}
		return pool.Members, nil
	}
	if len(in.Fronts) > 8 || len(in.EntryPools) > 8 {
		return nil, api.Error{Code: "group_size"}
	}
	switch in.FrontStrategy {
	case "weighted", "auto", "failover", "least":
	default:
		return nil, bad
	}
	for _, m := range in.Fronts {
		if m.Weight < 1 || m.Weight > 100 {
			return nil, bad
		}
	}
	r.plan.Strategy = in.FrontStrategy
	if len(in.EntryPools) == 0 {
		return in.Fronts, nil
	}
	return r.combinedEntries(q, tx)
}

func (r *routeBuild) buildPath(in api.RouteInput, fronts []api.FrontMember, egress api.EgressPolicy, borrowed []api.RouteNode) error {
	cfg, outlets, e := compileEgress(egress)
	if livePolicy(cfg) {
		if len(outlets) > 0 || egress.ID == "" {
			return bad
		}
		cfg = policy.Config{Default: "bundle:" + egress.ID}
	}
	if e != nil {
		return e
	}
	if in.Delivery != "" {
		if err := r.assignDomainPort(&in, fronts); err != nil {
			return err
		}
	}
	entry := in.Port
	for i, m := range fronts {
		if _, err := r.addBranch(in, m, i, false); err != nil {
			return err
		}
		entry = in.ExitPort
	}
	var exit api.RouteNode
	if len(borrowed) > 0 {
		exit = borrowed[0]
		r.plan.Nodes = append(r.plan.Nodes, borrowed...)
	} else {
		exit, e = r.listener(in.Exit, "exit", entry, 0)
		if e != nil {
			return e
		}
		if e = r.setExit(exit, cfg, outlets); e != nil {
			return e
		}
	}
	size := 1 + len(relayHops(in))
	for i := range fronts {
		if err := r.configureBranch(r.plan.Nodes[i*size:(i+1)*size], exit); err != nil {
			return err
		}
	}
	return nil
}

const maxRelayHops = 4

func relayHops(in api.RouteInput) []api.RelayHop {
	if in.Mode != "tunnel" {
		return nil
	}
	return append([]api.RelayHop{{Machine: in.Relay, Pool: in.RelayPool, Port: in.RelayPort}}, in.ExtraRelays...)
}

func (r *routeBuild) addBranch(in api.RouteInput, m api.FrontMember, index int, rolling bool) ([]api.RouteNode, error) {
	start := len(r.plan.Nodes)
	if _, err := r.listener(m.Machine, "front", in.Port, index); err != nil {
		return nil, err
	}
	r.plan.Nodes[start].Weight = m.Weight
	for _, hop := range relayHops(in) {
		port := hop.Port
		if port != 0 {
			if rolling {
				// A removed branch still owns its listeners until the cutover.
				for port <= 49999 && r.hosts[hop.Machine].ports["tcp/"+strconv.Itoa(port)] {
					port++
				}
			} else {
				port += index
			}
			if port > 49999 {
				return nil, bad
			}
		}
		if _, err := r.listener(hop.Machine, "tunnel", port, index); err != nil {
			return nil, err
		}
	}
	return r.plan.Nodes[start:], nil
}

// The front probes the final exit over the whole chain. Each relay additionally
// reports the health of its own immediate downstream neighbor.
func (r *routeBuild) configureBranch(nodes []api.RouteNode, exit api.RouteNode) error {
	for i, n := range nodes {
		s := service.Spec{ProbeName: api.AgentName(exit.ID, "exit"), Endpoint: service.Endpoint{Address: exit.Address}}
		if i > 0 {
			prev := nodes[i-1]
			s.Endpoint.Peer = api.AgentName(prev.ID, prev.Role)
		}
		if i+1 < len(nodes) {
			next := nodes[i+1]
			peer := api.AgentName(next.ID, next.Role)
			s.Endpoint.Address = next.Address
			if i == 0 {
				s.Endpoint.Peer = peer
			} else {
				s.NextPeer = peer
			}
		}
		if err := r.set(n, s); err != nil {
			return err
		}
	}
	return nil
}
