package control

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func (s *Server) monitorRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/machines/{id}/samples/{span}", s.wrap(s.machineHistory, "admin"))
	m.HandleFunc("GET /v1/admin/machines/{id}/samples", s.wrap(s.machineHistory, "admin"))
	m.HandleFunc("GET /v1/admin/routes/traffic", s.wrap(s.entryTraffic, "admin"))
	m.HandleFunc("POST /v1/admin/routes/{id}/diagnose", s.wrap(s.checkRoute, "admin"))
	m.HandleFunc("POST /v1/agent/diagnostic-usage", s.wrap(s.checkReceipt, "agent"))
}

// Group by physical machine within a logical line, including old generations.
// A batch from a multi-entry legacy connection cannot be assigned by guess.
func (s *Server) entryTraffic(q *request) (any, error) {
	rows, e := s.DB.Query(q, `WITH usage AS (
 SELECT g.line_id,b.entrance,sum(b.up) AS up,sum(b.down) AS down FROM usage_batches b
 JOIN grants g ON g.id=b.grant_id AND g.agent_id=b.agent_id
 WHERE b.received_at >= now()-interval '24 hours' GROUP BY g.line_id,b.entrance)
 SELECT u.line_id,COALESCE(m.host_id,''),sum(u.up)::bigint,sum(u.down)::bigint
 FROM usage u JOIN route_jobs j ON j.line_id=u.line_id AND j.state='active'
 LEFT JOIN machine_services m ON m.agent_id=u.entrance
 GROUP BY u.line_id,m.host_id ORDER BY u.line_id,m.host_id`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.EntryTraffic])
}

func recordMachine(q *request, tx pgx.Tx, info api.MachineInfo) error {
	// At most one sample per minute per machine. Never store open ports, visited
	// websites or device/account identifiers in the telemetry history.
	tag, e := tx.Exec(q, `INSERT INTO machine_samples(host_id,bucket,cpu,ram,disk,rx,tx,tcp)
 VALUES($1,floor(extract(epoch FROM now())/60),$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, q.agent, info.CPU, info.RAM, info.Disk, info.Rx, info.Tx, info.Connections)
	if e != nil || tag.RowsAffected() == 0 {
		return e
	}
	_, e = tx.Exec(q, `DELETE FROM machine_samples WHERE host_id=$1 AND bucket<=floor(extract(epoch FROM now())/60)-43200`, q.agent)
	return e
}
func (s *Server) machineHistory(q *request) (any, error) {
	// Keep the original two-hour endpoint. Longer windows return bucket peaks,
	// avoiding a 43,200-point response and preserving short resource spikes.
	window, ok := map[string][2]int64{"": {120, 1}, "1h": {60, 1}, "24h": {1440, 10}, "7d": {10080, 60}, "30d": {43200, 240}}[q.r.PathValue("span")]
	if !ok {
		return nil, bad
	}
	rows, e := s.DB.Query(q, `SELECT (bucket/$3::bigint)*$3::bigint*60,max(cpu),max(ram),max(disk),max(rx),max(tx),max(tcp)
 FROM machine_samples WHERE host_id=$1 AND bucket>floor(extract(epoch FROM now())/60)::bigint-$2::bigint
 GROUP BY (bucket/$3::bigint) ORDER BY 1`, q.r.PathValue("id"), window[0], window[1])
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.MachineSample])
}

// Read the samples taken by the actual source machines. A panel-to-server
// ping cannot stand in for an independent front-to-relay or relay-to-exit test.
func (s *Server) routeReport(ctx context.Context, p api.RoutePlan, live bool) (*api.RouteReport, error) {
	return s.inspectPath(ctx, p, live, true, false)
}
func (s *Server) inspectPath(ctx context.Context, p api.RoutePlan, live, internet, staging bool) (*api.RouteReport, error) {
	report := &api.RouteReport{Job: p.Input.Key, Entrances: []api.EntranceProbe{}}
	rows, e := s.DB.Query(ctx, `SELECT ms.agent_id,a.scope,s.desired,s.applied,COALESCE(h.revision,1),
 COALESCE(floor(extract(epoch FROM s.seen))::bigint,0),
 CASE WHEN NOT m.enabled OR NOT ms.enabled OR NOT a.enabled THEN 'disabled'
 WHEN m.seen IS NULL OR m.seen<now()-interval '30 seconds' THEN 'host_offline'
 WHEN s.seen IS NULL THEN 'pending' WHEN s.seen<now()-interval '30 seconds' THEN 'offline'
 WHEN NOT s.healthy THEN s.reason
 WHEN s.applied<>COALESCE(h.revision,1) OR s.desired<>COALESCE(h.revision,1) THEN 'needs_review'
 ELSE 'ok' END, s.runtime
 FROM machine_services ms JOIN machines m ON m.id=ms.host_id JOIN agents a ON a.id=ms.agent_id
 JOIN agent_status s ON s.agent_id=ms.agent_id
 LEFT JOIN path_hops h ON h.agent_id=ms.agent_id AND h.line_id=$2
 WHERE ms.agent_id=ANY($1)`, serviceIDs(p), p.Line)
	if e != nil {
		return nil, e
	}
	health := make(map[string]api.HopHealth)
	runtime := make(map[string]api.ServiceStats)
	for rows.Next() {
		var h api.HopHealth
		var stats *api.ServiceStats
		if err := rows.Scan(&h.Agent, &h.Role, &h.Desired, &h.Applied, &h.Pinned, &h.Seen, &h.State, &stats); err != nil {
			rows.Close()
			return nil, err
		}
		health[h.Agent] = h
		if stats != nil {
			runtime[h.Agent] = *stats
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(health) != len(p.Nodes) {
		return nil, conflict
	}
	addLink := func(from, to api.RouteNode) {
		h := health[from.ID]
		link := api.RouteLink{From: from.ID, To: to.ID, Seen: h.Seen, State: "missing"}
		switch h.State {
		case "ok", "probe", "upstream":
			for _, l := range runtime[from.ID].Links {
				if l.Peer == api.AgentName(to.ID, to.Role) {
					link.MS = l.MS
					link.State = l.State
					break
				}
			}
		default:
			link.State = h.State
		}
		report.Links = append(report.Links, link)
	}
	exit := nodeOf(p, "exit")
	var entries []api.RouteNode
	for i, n := range p.Nodes {
		h, ok := health[n.ID]
		if !ok || h.Role != n.Role {
			return nil, conflict
		}
		report.Hops = append(report.Hops, h)
		switch n.Role {
		case "front":
			eligible := h.State == "ok"
			if p.Input.Mode == "tunnel" {
				if i+1 >= len(p.Nodes) || p.Nodes[i+1].Role != "tunnel" || p.Nodes[i+1].Branch != n.Branch {
					return nil, conflict
				}
				prior := n
				for _, hop := range p.Nodes[i+1:] {
					if hop.Role != "tunnel" || hop.Branch != n.Branch {
						break
					}
					addLink(prior, hop)
					eligible = eligible && health[hop.ID].State == "ok"
					prior = hop
				}
				addLink(prior, exit)
			} else {
				addLink(n, exit)
			}
			// In a failover check only an entry that is still eligible for
			// clients can prove the path is usable. Operator diagnostics and
			// pre-deployment checks continue to include every branch.
			if internet || eligible {
				entries = append(entries, n)
			}
		case "exit":
			if p.Input.Mode == "direct" {
				entries = append(entries, n)
			}
		case "outlet":
			addLink(exit, n)
		}
	}
	if live && s.CA != nil {
		checkCtx, cancel := context.WithTimeout(ctx, 14*time.Second)
		defer cancel()
		var wg errgroup.Group
		wg.SetLimit(4)
		report.Entrances = make([]api.EntranceProbe, len(entries))
		for i, n := range entries {
			wg.Go(func() error {
				report.Entrances[i] = s.testEntrance(checkCtx, n, exit, p.Line, p.LandingSource, runtime[exit.ID].Diagnostics == 1, internet)
				return nil
			})
		}
		// The managed name does not exist until publication. The external
		// name is validated independently, using the pinned exit identity.
		if p.Input.GTMDomain != "" && !(p.Input.ManagedDNS && staging) && (internet || p.Input.Delivery == "gtm" && !p.Input.ManagedDNS) {
			ep := api.RouteNode{ServiceSlot: api.ServiceSlot{ID: "gtm"}, Address: net.JoinHostPort(p.Input.GTMDomain, strconv.Itoa(nodeOf(p, "front").Port))}
			wg.Go(func() error {
				probe := s.testEntrance(checkCtx, ep, exit, p.Line, p.LandingSource, runtime[exit.ID].Diagnostics == 1, internet)
				report.Domain = &probe
				return nil
			})
		}
		_ = wg.Wait()
		// Only expose names of outlets present in this immutable route plan.
		allowed := map[string]bool{"direct": true}
		for _, n := range p.Nodes {
			if n.Role == "outlet" {
				allowed["exit:"+n.Machine] = true
			}
		}
		probes := report.Entrances
		if report.Domain != nil {
			probes = append(probes, *report.Domain)
		}
		for _, entry := range probes {
			for i, check := range entry.Checks {
				if !allowed[check.Via] {
					entry.Checks[i].Via = ""
				}
			}
		}
	}
	report.At = time.Now().Unix()
	return report, nil
}

func (s *Server) checkRoute(q *request) (any, error) {
	job := q.r.PathValue("id")
	var input struct {
		Rank *int `json:"rank,omitempty"`
	}
	if s.CA == nil || q.decode(&input) != nil || !shortName.MatchString(job) {
		return nil, bad
	}
	if !s.throttle(q.r, "check_route", 30) {
		return nil, api.Error{Code: "retry_later"}
	}
	// The browser cannot provide addresses, ports, test credentials or a URL.
	var p api.RoutePlan
	if e := s.DB.QueryRow(q, `SELECT j.plan FROM route_jobs j JOIN lines l ON l.id=j.line_id WHERE j.id=$1 AND j.state='active' AND l.enabled`, job).Scan(&p); e != nil {
		return nil, e
	}
	// A standby may be tested without promoting it. Only use an immutable
	// server-side path. The live DNS name still points at the primary.
	activeRank := p.Rank
	if input.Rank != nil && *input.Rank != activeRank {
		for _, candidate := range p.Alternates {
			if candidate.Rank == *input.Rank {
				p.Rank, p.Nodes = candidate.Rank, candidate.Nodes
				p.Input.GTMDomain = ""
				break
			}
		}
		if p.Rank == activeRank {
			return nil, bad
		}
	}
	report, e := s.routeReport(q, p, true)
	if e != nil {
		return nil, e
	}
	report.Standby = p.Rank != activeRank
	if e = s.DB.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM available_lines v WHERE v.id=j.line_id) FROM route_jobs j JOIN lines l ON l.id=j.line_id WHERE j.id=$1 AND j.state='active' AND l.enabled AND coalesce((j.plan->>'rank')::int,0)=$2`, job, activeRank).Scan(&report.Available); e != nil {
		return nil, e
	}
	return report, nil
}
