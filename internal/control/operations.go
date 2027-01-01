package control

import (
	_ "embed"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
	"net"
)

//go:embed operations.sql
var operationsSchema string

func (s *Server) publish(q *request) (any, error) {
	// Reserved for the initial provisioning CLI. Interactive staff must submit a preview digest.
	if q.staff.ID != "bootstrap" {
		return nil, forbidden
	}
	var d api.Deployment
	if q.decode(&d) != nil || !shortName.MatchString(d.Agent) || d.Revision < 1 {
		return nil, bad
	}
	spec, err := service.Parse(d.Spec)
	if err != nil {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var id, scope string
		if e := tx.QueryRow(q, "SELECT id,scope FROM agents WHERE id=$1 AND enabled AND (scope='' OR scope=$2) AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=$1) FOR UPDATE", d.Agent, spec.Role).Scan(&id, &scope); e != nil {
			return e
		}
		if scope == "exit" && spec.ProbeName != api.AgentName(id, scope) {
			return bad
		}
		var old int64
		if e := tx.QueryRow(q, "SELECT COALESCE(max(rev),0) FROM revisions WHERE agent_id=$1", id).Scan(&old); e != nil {
			return e
		}
		if d.Revision == old {
			var same bool
			if e := tx.QueryRow(q, "SELECT spec=$3::jsonb FROM revisions WHERE agent_id=$1 AND rev=$2", id, old, d.Spec).Scan(&same); e != nil {
				return e
			}
			if same {
				return nil
			}
		}
		if d.Revision != old+1 {
			return conflict
		}
		return saveRevision(q, tx, d)
	})
	return api.Result{OK: true}, e
}
func saveRevision(q *request, tx pgx.Tx, d api.Deployment) error {
	if _, e := tx.Exec(q, "INSERT INTO revisions(agent_id,rev,spec) VALUES ($1,$2,$3)", d.Agent, d.Revision, d.Spec); e != nil {
		return e
	}
	_, e := tx.Exec(q, `INSERT INTO agent_status(agent_id,desired) VALUES($1,$2)
   ON CONFLICT(agent_id) DO UPDATE SET desired=excluded.desired,healthy=false,reason='pending'`, d.Agent, d.Revision)
	return e
}
func (s *Server) config(q *request) (any, error) {
	var d api.Deployment
	d.Agent = q.agent
	e := s.DB.QueryRow(q, `SELECT rev,CASE WHEN $2::text = ('"' || agent_id || '-' || rev::text || '"') THEN NULL ELSE spec END
 FROM revisions WHERE agent_id=$1 ORDER BY rev DESC LIMIT 1`, q.agent, q.r.Header.Get("If-None-Match")).Scan(&d.Revision, &d.Spec)
	if errors.Is(e, pgx.ErrNoRows) {
		return d, nil
	}
	if e == nil {
		q.w.Header().Set("Cache-Control", "private, no-store")
		q.w.Header().Set("X-FCP-Device-Presence", "1")
		q.w.Header().Set("ETag", `"`+d.ConfigVersion()+`"`)
		if d.Spec == nil {
			q.w.WriteHeader(304)
			return nil, nil
		}
	}
	return d, e
}
func (s *Server) observe(q *request) (any, error) {
	var report api.AgentReport
	if q.decode(&report) != nil {
		return nil, bad
	}
	o := report.Observation
	var grants []string
	if report.ActiveGrants != nil {
		grants = *report.ActiveGrants
		if len(grants) > 512 {
			return nil, bad
		}
		for _, id := range grants {
			if len(id) != 48 || !shortName.MatchString(id) {
				return nil, bad
			}
		}
	}
	if o.Applied < 0 || o.Desired < 1 || o.Applied > o.Desired || o.Healthy && (o.Applied != o.Desired || o.Reason != "ok") || !o.Healthy && o.Reason == "ok" {
		return nil, bad
	}
	if o.Stats != nil && (o.Stats.Active < 0 || o.Stats.Active > 1000000 || o.Stats.ProbeMS < 0 || o.Stats.ProbeMS > 120000) {
		return nil, bad
	}
	if st := o.Stats; st != nil {
		if st.Diagnostics < 0 || st.Diagnostics > 1 || len(st.Links) > 8 {
			return nil, bad
		}
		if st.Sessions != nil {
			sessions := *st.Sessions
			// During a rolling change the exit may still be draining
			// sessions from several older sets of up to eight entrances.
			if len(sessions) > 512 {
				return nil, bad
			}
			var total int64
			seen := map[string]bool{}
			for _, s := range sessions {
				key := s.Line + "\x00" + s.ID
				if (s.Line != "" && !shortName.MatchString(s.Line)) || (s.ID != "" && !shortName.MatchString(s.ID)) || seen[key] || s.Active < 1 || s.Active > 512 || s.RTT < 0 || s.RTT > 120000 {
					return nil, bad
				}
				seen[key] = true
				total += s.Active
			}
			if total != st.Active || total > 512 {
				return nil, bad
			}
		}
		peers := map[string]bool{}
		for _, l := range st.Links {
			if l.Peer == "" || len(l.Peer) > 253 || peers[l.Peer] || l.MS < 1 || l.MS > 120000 {
				return nil, bad
			}
			peers[l.Peer] = true
			switch l.State {
			case "ok", "dns", "timeout", "unreachable", "certificate", "address":
			default:
				return nil, bad
			}
		}
	}
	switch o.Reason {
	case "ok", "config", "listen", "identity", "upstream", "probe", "rollback", "offline", "state", "meter":
	default:
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `UPDATE agent_status SET applied=$3,healthy=$4,reason=$5,runtime=$6,seen=now(),
 active_grants=CASE WHEN $7::text[] IS NULL THEN NULL ELSE ARRAY(
  SELECT g.id FROM grants g WHERE g.id=ANY($7) AND g.agent_id=$1 AND g.expires>extract(epoch FROM now())::bigint
 ) END
 WHERE agent_id=$1 AND desired=$2`, q.agent, o.Desired, o.Applied, o.Healthy, o.Reason, o.Stats, grants)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, e
}
func (s *Server) fleet(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT a.id,a.scope,COALESCE(s.desired,0),COALESCE(s.applied,0),
 COALESCE(s.healthy,false) AND a.enabled,COALESCE(s.reason,'pending'),
 COALESCE(s.seen>=now()-interval '30 seconds',false),COALESCE(extract(epoch from s.seen)::bigint,0)
 FROM agents a LEFT JOIN agent_status s ON a.id=s.agent_id WHERE a.scope<>'host' AND a.retired_at IS NULL AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=a.id) ORDER BY a.id`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.FleetMember, error) {
		var m api.FleetMember
		err := r.Scan(&m.ID, &m.Role, &m.Desired, &m.Applied, &m.Healthy, &m.Reason, &m.Fresh, &m.Seen)
		if !m.Fresh {
			m.Healthy = false
			if m.Seen != 0 {
				m.Reason = "offline"
			}
		}
		return m, err
	})
}
func (s *Server) path(q *request) (any, error) {
	var p api.Path
	if q.decode(&p) != nil || !shortName.MatchString(p.Line) || !shortName.MatchString(p.Group) || len(p.Agents) < 1 || len(p.Agents) > 3 || p.Revision < 0 || p.Revision > 0 && len(p.Targets) != len(p.Agents) || p.Revision == 0 && len(p.Targets) > 0 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var exit, address, identity string
		var version int64
		if err := tx.QueryRow(q, "SELECT agent_id,address,server_name,revision FROM lines WHERE id=$1 AND retired_at IS NULL AND NOT EXISTS(SELECT 1 FROM route_jobs WHERE line_id=$1 AND (state='active' OR reason='archived')) FOR UPDATE", p.Line).Scan(&exit, &address, &identity, &version); err != nil {
			return err
		}
		if p.Revision == 0 && q.staff.ID != "bootstrap" || p.Revision > 0 && version != p.Revision {
			return conflict
		}
		if exit != p.Agents[len(p.Agents)-1] {
			return bad
		}
		if _, err := tx.Exec(q, `INSERT INTO line_paths VALUES($1,$2) ON CONFLICT(line_id) DO UPDATE SET group_id=$2`, p.Line, p.Group); err != nil {
			return err
		}
		if _, err := tx.Exec(q, "DELETE FROM path_hops WHERE line_id=$1", p.Line); err != nil {
			return err
		}
		roles := [][]string{nil, {"exit"}, {"front", "exit"}, {"front", "tunnel", "exit"}}
		var prev service.Spec
		for i, agent := range p.Agents {
			if !shortName.MatchString(agent) {
				return bad
			}
			var locked string
			if err := tx.QueryRow(q, "SELECT id FROM agents WHERE id=$1 AND enabled AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=$1) FOR SHARE", agent).Scan(&locked); err != nil {
				return err
			}
			var raw []byte
			var current int64
			if err := tx.QueryRow(q, "SELECT spec,rev FROM revisions WHERE agent_id=$1 ORDER BY rev DESC LIMIT 1", agent).Scan(&raw, &current); err != nil {
				return err
			}
			if p.Revision > 0 && p.Targets[i] != current {
				return conflict
			}
			spec, err := service.Parse(raw)
			if err != nil || spec.ProbeName != identity || spec.Role != roles[len(p.Agents)][i] || spec.Role == "exit" && spec.Policies[p.Line].Default == "" {
				return bad
			}
			if i == 0 && spec.Role == "front" && (spec.Endpoint.Peer != "") != (len(p.Agents) == 3) {
				return bad
			}
			if !samePort(address, spec.Listen) && i == 0 || i > 0 && !samePort(prev.Endpoint.Address, spec.Listen) {
				return bad
			}
			if _, err = tx.Exec(q, "INSERT INTO path_hops(line_id,agent_id,pos,revision) SELECT $1,$2,$3,max(rev) FROM revisions WHERE agent_id=$2", p.Line, agent, i); err != nil {
				return err
			}
			prev = spec
		}
		_, e := tx.Exec(q, "UPDATE lines SET revision=revision+1 WHERE id=$1", p.Line)
		return e
	})
	return api.Result{OK: true}, e
}
func samePort(a, b string) bool {
	_, ap, e := net.SplitHostPort(a)
	_, bp, f := net.SplitHostPort(b)
	return e == nil && f == nil && ap == bp
}

func (s *Server) pathHealth(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT p.line_id,p.group_id,(al.id IS NOT NULL),h.agent_id,r.spec->>'role',
 s.desired,s.applied,h.revision,COALESCE(extract(epoch from s.seen)::bigint,0),
 CASE WHEN NOT a.enabled THEN 'disabled'
 WHEN s.seen IS NULL THEN 'pending'
 WHEN s.seen<now()-interval '30 seconds' THEN 'offline'
 WHEN NOT s.healthy THEN s.reason
 WHEN s.desired<>h.revision THEN 'needs_review'
 WHEN s.applied<>s.desired THEN 'pending'
 ELSE 'ok' END
 FROM line_paths p LEFT JOIN available_lines al ON al.id=p.line_id
 JOIN path_hops h ON p.line_id=h.line_id JOIN agents a ON h.agent_id=a.id
 JOIN agent_status s ON s.agent_id=h.agent_id
 JOIN revisions r ON r.agent_id=h.agent_id AND r.rev=s.desired
 ORDER BY p.line_id,h.pos`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := []api.PathHealth{}
	for rows.Next() {
		var item api.PathHealth
		var h api.HopHealth
		if e = rows.Scan(&item.Line, &item.Group, &item.Available, &h.Agent, &h.Role, &h.Desired, &h.Applied, &h.Pinned, &h.Seen, &h.State); e != nil {
			return nil, e
		}
		if len(list) == 0 || list[len(list)-1].Line != item.Line {
			list = append(list, item)
		}
		last := &list[len(list)-1]
		last.Hops = append(last.Hops, h)
	}
	return list, rows.Err()
}
