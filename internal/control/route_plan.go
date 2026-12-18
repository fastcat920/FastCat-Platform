package control

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"fastcat.local/platform/api"

	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
)

type routeBuild struct {
	plan  api.RoutePlan
	specs map[string]json.RawMessage
	hosts map[string]*routeHost
}
type routeHost struct {
	id, name, address string
	version           int64
	count             int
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
	rows, e := tx.Query(q, "SELECT transport||'/'||port FROM machine_services WHERE host_id=$1 AND enabled", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if e = rows.Scan(&p); e != nil {
			return nil, e
		}
		h.ports[p] = true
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
	id := "svc-" + api.Hash([]byte(r.plan.Input.Key))[:18] + "-" + strconv.Itoa(len(r.plan.Nodes))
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
	in.Name = strings.TrimSpace(in.Name)
	if !shortName.MatchString(in.Key) || len(in.Key) < 16 || in.Name == "" || len(in.Name) > 160 || !hostID.MatchString(in.Exit) || in.Rate < 100 || in.Rate > 100000 || len(in.Plans) == 0 || len(in.Plans) > 1000 || in.Port != 0 && (in.Port < 30000 || in.Port > 49999) {
		return nil, bad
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
	var count int
	if e := tx.QueryRow(q, `SELECT count(*) FROM plans WHERE id=ANY($1) AND id<>'未开通'`, in.Plans).Scan(&count); e != nil {
		return nil, e
	}
	if count != len(in.Plans) {
		return nil, bad
	}
	ids := []string{in.Exit}
	r := &routeBuild{plan: api.RoutePlan{Input: in, Line: line}, hosts: hosts, specs: map[string]json.RawMessage{}}
	var fronts []api.FrontMember
	switch in.Mode {
	case "direct":
		if in.Front != "" || in.Pool != "" || in.Relay != "" {
			return nil, bad
		}
	case "forward", "tunnel":
		if (in.Front == "") == (in.Pool == "") {
			return nil, bad
		}
		if in.Mode == "tunnel" {
			if !hostID.MatchString(in.Relay) || in.Relay == in.Exit {
				return nil, bad
			}
			ids = append(ids, in.Relay)
		} else if in.Relay != "" {
			return nil, bad
		}
		if in.Pool != "" {
			var pool api.FrontPool
			if !hostID.MatchString(in.Pool) {
				return nil, bad
			}
			if e := tx.QueryRow(q, poolSelect+" WHERE id=$1 FOR SHARE", in.Pool).Scan(&pool.ID, &pool.Name, &pool.Version, &pool.Strategy, &pool.Members); e != nil {
				return nil, e
			}
			r.plan.Strategy, r.plan.PoolVersion, r.plan.PoolName = pool.Strategy, pool.Version, pool.Name
			fronts = pool.Members
			if pool.Strategy == "fixed" {
				fronts = fronts[:1]
			}
		} else {
			fronts = []api.FrontMember{{Machine: in.Front, Weight: 1}}
		}
		for _, m := range fronts {
			if !hostID.MatchString(m.Machine) || slices.Contains(ids, m.Machine) {
				return nil, api.Error{Code: "route_cycle"}
			}
			ids = append(ids, m.Machine)
		}
	default:
		return nil, bad
	}
	cfg, outlets, e := r.loadEgress(q, tx)
	if e != nil {
		return nil, e
	}
	for _, id := range outlets {
		if slices.Contains(ids, id) {
			return nil, api.Error{Code: "route_cycle"}
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if hosts[id] != nil {
			continue
		}
		h, e := reserveHost(q, tx, id)
		if e != nil {
			return nil, e
		}
		r.hosts[id] = h
	}
	entry := in.Port
	for i, m := range fronts {
		if _, err := r.listener(m.Machine, "front", in.Port, i); err != nil {
			return nil, err
		}
		r.plan.Nodes[len(r.plan.Nodes)-1].Weight = m.Weight
		if in.Mode == "tunnel" {
			if _, err := r.listener(in.Relay, "tunnel", 0, i); err != nil {
				return nil, err
			}
		}
		entry = 0
	}
	exit, e := r.listener(in.Exit, "exit", entry, 0)
	if e != nil {
		return nil, e
	}
	name := api.AgentName(exit.ID, "exit")
	if e = r.setExit(exit, cfg, outlets); e != nil {
		return nil, e
	}
	for i, front := range r.plan.Nodes {
		if front.Role != "front" {
			continue
		}
		ep := service.Endpoint{Address: exit.Address}
		if in.Mode == "tunnel" {
			relay := r.plan.Nodes[i+1]
			ep = service.Endpoint{Address: relay.Address, Peer: api.AgentName(relay.ID, "tunnel")}
			if e = r.set(relay, service.Spec{ProbeName: name, Endpoint: service.Endpoint{Address: exit.Address, Peer: api.AgentName(front.ID, "front")}}); e != nil {
				return nil, e
			}
		}
		if e = r.set(front, service.Spec{ProbeName: name, Endpoint: ep}); e != nil {
			return nil, e
		}
	}
	raw, e := json.Marshal([]any{r.plan, r.specs})
	if e != nil {
		return nil, e
	}
	r.plan.Digest = api.Hash(raw)
	return r, nil
}
