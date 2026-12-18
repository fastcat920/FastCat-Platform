package control

import (
	"context"
	"crypto/x509"
	"errors"
	"log"
	"net/http"
	"net/netip"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/network/protocol"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func (s *Server) routeHandlers(m *http.ServeMux) {
	s.monitorRoutes(m)
	s.poolRoutes(m)
	s.egressHandlers(m)
	m.HandleFunc("POST /v1/admin/routes/preview", s.wrap(s.routePreview, "admin"))
	m.HandleFunc("POST /v1/admin/routes/apply", s.wrap(s.routeApply, "admin"))
	m.HandleFunc("GET /v1/admin/routes", s.wrap(s.routeJobs, "admin"))
	m.HandleFunc("POST /v1/admin/routes/{id}/cancel", s.wrap(s.abortRoute, "admin"))
	m.HandleFunc("POST /v1/admin/routes/{id}/archive", s.wrap(s.archiveRoute, "admin"))
}
func (s *Server) routePreview(q *request) (any, error) {
	var in api.RouteInput
	if s.CA == nil || q.decode(&in) != nil {
		return nil, bad
	}
	var result api.RoutePlan
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		b, e := planRoute(q, tx, in)
		if e != nil {
			return e
		}
		result = b.plan
		return nil
	})
	return result, err
}
func (s *Server) routeApply(q *request) (any, error) {
	var v api.RouteApproval
	if s.CA == nil || q.decode(&v) != nil || len(v.Digest) != 64 || !shortName.MatchString(v.Input.Key) {
		return nil, bad
	}
	var result api.RouteJob
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,6221))", v.Input.Key); e != nil {
			return e
		}
		e := tx.QueryRow(q, jobSQL+" WHERE id=$1", v.Input.Key).Scan(&result.ID, &result.State, &result.Reason, &result.Created, &result.Plan)
		if e == nil {
			if result.Plan.Digest != v.Digest {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		b, e := planRoute(q, tx, v.Input)
		if e != nil {
			return e
		}
		if b.plan.Digest != v.Digest {
			return api.Error{Code: "replan"}
		}
		result, e = stageRoute(q, tx, b)
		return e
	})
	return result, err
}
func stageRoute(q *request, tx pgx.Tx, b *routeBuild) (api.RouteJob, error) {
	result := api.RouteJob{ID: b.plan.Input.Key, Plan: b.plan, State: "pending"}
	err := tx.QueryRow(q, `INSERT INTO route_jobs(id,line_id,plan,state,actor) VALUES($1,$2,$3,'pending',$4) RETURNING extract(epoch from created)::bigint`, result.ID, b.plan.Line, b.plan, q.staff.ID).Scan(&result.Created)
	if err != nil {
		return result, err
	}
	for _, n := range b.plan.Nodes {
		if _, err = tx.Exec(q, "INSERT INTO agents(id,scope,secret_hash) VALUES($1,$2,'')", n.ID, n.Role); err != nil {
			return result, err
		}
		if _, err = tx.Exec(q, "INSERT INTO machine_services(agent_id,host_id,port,transport,job,branch) VALUES($1,$2,$3,$4,$5,$6)", n.ID, n.Machine, n.Port, n.Transport, result.ID, n.Branch); err != nil {
			return result, err
		}
		if err = saveRevision(q, tx, api.Deployment{Agent: n.ID, Revision: 1, Spec: b.specs[n.ID]}); err != nil {
			return result, err
		}
	}
	return result, nil
}

const jobSQL = `SELECT id,state,reason,extract(epoch from created)::bigint,plan FROM route_jobs`

func (s *Server) routeJobs(q *request) (any, error) {
	rows, e := s.DB.Query(q, jobSQL+` WHERE state IN ('pending','active') OR id IN (SELECT id FROM route_jobs WHERE state NOT IN ('pending','active') ORDER BY created DESC LIMIT 50) ORDER BY created DESC`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.RouteJob])
}
func retireRoute(ctx context.Context, tx pgx.Tx, key, state, reason string) error {
	if _, e := tx.Exec(ctx, "UPDATE machine_services SET enabled=false WHERE job=$1", key); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, "UPDATE route_jobs SET state=$2,reason=$3,finished=now() WHERE id=$1", key, state, reason)
	return e
}
func (s *Server) abortRoute(q *request) (any, error) {
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var key string
		if e := tx.QueryRow(q, "SELECT id FROM route_jobs WHERE id=$1 AND state='pending' FOR UPDATE", q.r.PathValue("id")).Scan(&key); e != nil {
			return e
		}
		return retireRoute(q, tx, key, "cancelled", "operator")
	})
	return api.Result{OK: err == nil}, err
}

func nodeOf(plan api.RoutePlan, role string) api.RouteNode {
	for _, n := range plan.Nodes {
		if n.Role == role {
			return n
		}
	}
	return api.RouteNode{}
}

// Publish only after every reserved service is healthy and the public entrance
// has completed a real QUIC handshake with the intended exit certificate.
func activateRoute(ctx context.Context, tx pgx.Tx, job api.RouteJob) error {
	p := job.Plan
	in := p.Input
	exit := nodeOf(p, "exit")
	endpoint := p.Nodes[0].Address
	identity := api.AgentName(exit.ID, "exit")
	var plans int
	if e := tx.QueryRow(ctx, "SELECT count(*) FROM plans WHERE id=ANY($1)", in.Plans).Scan(&plans); e != nil {
		return e
	}
	if plans != len(in.Plans) {
		return retireRoute(ctx, tx, job.ID, "failed", "plan_changed")
	}
	if in.Revision == 0 {
		tag, e := tx.Exec(ctx, `INSERT INTO lines(id,name,address,server_name,agent_id,rate_bp) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, p.Line, in.Name, endpoint, identity, exit.ID, in.Rate)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return retireRoute(ctx, tx, job.ID, "failed", "conflict")
		}
	} else {
		var old string
		e := tx.QueryRow(ctx, `SELECT j.id FROM route_jobs j JOIN lines l ON j.line_id=l.id WHERE l.id=$1 AND l.enabled AND l.revision=$2 AND j.state='active' FOR UPDATE OF j,l`, p.Line, in.Revision).Scan(&old)
		if errors.Is(e, pgx.ErrNoRows) {
			return retireRoute(ctx, tx, job.ID, "failed", "conflict")
		}
		if e != nil {
			return e
		}
		if e = retireRoute(ctx, tx, old, "retired", "replaced"); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE lines SET name=$2,address=$3,server_name=$4,agent_id=$5,rate_bp=$6,revision=revision+1 WHERE id=$1`, p.Line, in.Name, endpoint, identity, exit.ID, in.Rate); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "DELETE FROM path_hops WHERE line_id=$1", p.Line); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "DELETE FROM plan_lines WHERE line_id=$1", p.Line); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "UPDATE grants SET expires=$2 WHERE line_id=$1 AND expires>$2", p.Line, time.Now().Unix()); e != nil {
			return e
		}
	}
	if _, e := tx.Exec(ctx, "INSERT INTO plan_lines(line_id,plan_id) SELECT $1,unnest($2::text[])", p.Line, in.Plans); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, "INSERT INTO line_paths(line_id,group_id) VALUES($1,$1) ON CONFLICT(line_id) DO NOTHING", p.Line); e != nil {
		return e
	}
	for i, n := range p.Nodes {
		if _, e := tx.Exec(ctx, "INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES($1,$2,$3,1)", p.Line, n.ID, i); e != nil {
			return e
		}
	}
	_, e := tx.Exec(ctx, "UPDATE route_jobs SET state='active',reason='',finished=now() WHERE id=$1", job.ID)
	return e
}

const readySlots = `SELECT count(*),count(*) FILTER(WHERE m.enabled AND a.enabled AND h.enabled AND h.seen>=now()-interval '30 seconds' AND s.healthy AND s.desired=1 AND s.applied=1 AND s.seen>=now()-interval '30 seconds'),
 coalesce(bool_or(s.reason='listen' OR s.reason='config' OR NOT h.enabled OR NOT a.enabled),false)
 FROM machine_services m JOIN machines h ON h.id=m.host_id JOIN agents a ON a.id=m.agent_id JOIN agent_status s ON s.agent_id=a.id WHERE m.job=$1`

func (s *Server) probeEntrance(ctx context.Context, n api.RouteNode, name string) error {
	if s.CA == nil {
		return bad
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	roots := x509.NewCertPool()
	roots.AddCert(s.CA.Root)
	c, e := protocol.DialPeer(ctx, n.Address, name, roots, func(ip netip.Addr) bool {
		return publicRouteIP(ip) || s.Simulation && ip.IsLoopback()
	})
	if e != nil {
		return e
	}
	_ = c.CloseWithError(0, "check")
	return nil
}
func publicRouteIP(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && ip.Zone() == "" && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("198.18.0.0/15").Contains(ip)
}
func (s *Server) reconcileRoute(ctx context.Context, job api.RouteJob) error {
	var total, healthy int
	var fatal bool
	if e := s.DB.QueryRow(ctx, readySlots, job.ID).Scan(&total, &healthy, &fatal); e != nil {
		return e
	}
	reason := "waiting"
	if fatal || total != len(job.Plan.Nodes) {
		reason = "service_failed"
	} else if healthy == total {
		reason = ""
		if e := s.probePlan(ctx, job.Plan); e != nil {
			reason = "public_probe"
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var expired bool
		e := tx.QueryRow(ctx, "SELECT created<now()-interval '120 seconds' FROM route_jobs WHERE id=$1 AND state='pending' FOR UPDATE", job.ID).Scan(&expired)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if reason == "" {
			if e = tx.QueryRow(ctx, readySlots, job.ID).Scan(&total, &healthy, &fatal); e != nil {
				return e
			}
			if healthy == len(job.Plan.Nodes) && total == healthy {
				return activateRoute(ctx, tx, job)
			}
			reason = "waiting"
		}
		if expired || reason == "service_failed" {
			return retireRoute(ctx, tx, job.ID, "failed", reason)
		}
		_, e = tx.Exec(ctx, "UPDATE route_jobs SET reason=$2 WHERE id=$1 AND reason<>$2", job.ID, reason)
		return e
	})
}

func (s *Server) ReconcileRoutes(ctx context.Context) error {
	rows, e := s.DB.Query(ctx, jobSQL+" WHERE state='pending' ORDER BY created")
	if e != nil {
		return e
	}
	list, e := pgx.CollectRows(rows, pgx.RowToStructByPos[api.RouteJob])
	if e != nil {
		return e
	}
	var group errgroup.Group
	group.SetLimit(4)
	failures := make([]error, len(list))
	for i, job := range list {
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error { failures[i] = s.reconcileRoute(ctx, job); return nil })
	}
	_ = group.Wait()
	return errors.Join(ctx.Err(), errors.Join(failures...))
}
func (s *Server) RunRoutes(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e := s.expireTasks(ctx); e != nil && ctx.Err() == nil {
				log.Printf("maintenance cleanup failed (%T)", e)
			}
			if e := s.ReconcileRoutes(ctx); e != nil && ctx.Err() == nil {
				log.Printf("route rollout failed (%T)", e)
			}
		}
	}
}

// Validate every independent entrance against the shared exit. A test on
// one healthy front cannot prove that all addresses are usable.
func (s *Server) probePlan(ctx context.Context, p api.RoutePlan) error {
	checks := s.entranceReports(ctx, p)
	if len(checks) == 0 {
		return bad
	}
	for _, r := range checks {
		if r.State != "ok" {
			return errors.New(r.State)
		}
	}
	return nil
}

// An archived line retains its identity and historical accounting. Removing the
// active topology frees listener reservations; the next heartbeat stops them.
func (s *Server) archiveRoute(q *request) (any, error) {
	var ref api.RouteRef
	key := q.r.PathValue("id")
	if q.decode(&ref) != nil || !shortName.MatchString(key) || !shortName.MatchString(ref.ID) || ref.Revision < 1 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
		var rev int64
		var state, reason string
		var enabled, blocked bool
		err := tx.QueryRow(q, `SELECT l.revision,l.enabled,j.state,j.reason,
         EXISTS(SELECT 1 FROM route_jobs x WHERE x.line_id=l.id AND x.state='pending') OR
         EXISTS(SELECT 1 FROM machine_services m JOIN maintenance_tasks t ON t.host_id=m.host_id
          WHERE m.job=j.id AND t.state IN ('queued','running'))
         FROM route_jobs j JOIN lines l ON j.line_id=l.id
         WHERE j.id=$1 AND l.id=$2 FOR UPDATE OF j,l`, key, ref.ID).Scan(&rev, &enabled, &state, &reason, &blocked)
		if err != nil {
			return err
		}
		if state == "retired" && reason == "archived" && rev == ref.Revision+1 {
			return nil
		}
		if enabled || rev != ref.Revision || state != "active" {
			return conflict
		}
		if blocked {
			return api.Error{Code: "machine_busy"}
		}
		if err := retireRoute(q, tx, key, "retired", "archived"); err != nil {
			return err
		}
		if _, err := tx.Exec(q, `UPDATE grants SET expires=$2 WHERE line_id=$1 AND expires>$2`, ref.ID, time.Now().Unix()); err != nil {
			return err
		}
		for _, sql := range []string{
			"DELETE FROM plan_lines WHERE line_id=$1",
			"DELETE FROM path_hops WHERE line_id=$1",
			"DELETE FROM line_paths WHERE line_id=$1",
			"UPDATE lines SET revision=revision+1 WHERE id=$1",
		} {
			if _, err := tx.Exec(q, sql, ref.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return api.Result{OK: e == nil}, e
}
