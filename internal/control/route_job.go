package control

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func (s *Server) routeHandlers(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/routes/gtm", s.wrap(func(q *request) (any, error) { return map[string]string{"zone": s.GTMZone}, nil }, "admin"))
	s.monitorRoutes(m)
	m.HandleFunc("GET /v1/admin/routes/paths", s.wrap(s.pathStatus, "admin"))
	m.HandleFunc("POST /v1/admin/routes/{id}/switch", s.wrap(s.switchPath, "admin"))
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
	q.task = &taskContext{Reference: v.Input.Key, Jobs: []string{v.Input.Key}}
	var result api.RouteJob
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,6221))", v.Input.Key); e != nil {
			return e
		}
		e := tx.QueryRow(q, jobSQL+" WHERE id=$1", v.Input.Key).Scan(&result.NodeNo, &result.ID, &result.State, &result.Reason, &result.Created, &result.Plan, &result.Report)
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
	var err error
	result.NodeNo, err = nodeNumber(q, tx, b.plan.Line)
	if err != nil {
		return result, err
	}
	err = tx.QueryRow(q, `INSERT INTO route_jobs(id,line_id,plan,state,actor) VALUES($1,$2,$3,'pending',$4) RETURNING extract(epoch from created)::bigint`, result.ID, b.plan.Line, b.plan, q.staff.ID).Scan(&result.Created)
	if err != nil {
		return result, err
	}
	for _, n := range allRouteNodes(b.plan) {
		if b.plan.LandingSource != "" && (n.Role == "exit" || n.Role == "outlet") {
			t, e := tx.Exec(q, "INSERT INTO route_service_refs(job,agent_id) SELECT $1,agent_id FROM machine_services WHERE agent_id=$2 AND enabled", result.ID, n.ID)
			if e != nil {
				return result, e
			}
			if t.RowsAffected() != 1 {
				return result, conflict
			}
			continue
		}
		if b.retained[n.ID] {
			continue
		}
		if _, err = tx.Exec(q, "INSERT INTO agents(id,scope,secret_hash) VALUES($1,$2,'')", n.ID, n.Role); err != nil {
			return result, err
		}
		if _, err = tx.Exec(q, "INSERT INTO machine_services(agent_id,host_id,port,transport,job,branch,standby) VALUES($1,$2,$3,$4,$5,$6,$7)", n.ID, n.Machine, n.Port, n.Transport, result.ID, n.Branch, !slices.ContainsFunc(b.plan.Nodes, func(v api.RouteNode) bool { return n.ID == v.ID })); err != nil {
			return result, err
		}
		if err = saveRevision(q, tx, api.Deployment{Agent: n.ID, Revision: 1, Spec: b.specs[n.ID]}); err != nil {
			return result, err
		}
	}
	return result, nil
}

const jobSQL = `SELECT (SELECT node_no FROM node_numbers n WHERE n.line_id=route_jobs.line_id),id,state,reason,extract(epoch from created)::bigint,plan,report FROM route_jobs`

func (s *Server) routeJobs(q *request) (any, error) {
	rows, e := s.DB.Query(q, jobSQL+` WHERE state IN ('pending','active') OR id IN (SELECT id FROM route_jobs WHERE state NOT IN ('pending','active') ORDER BY created DESC LIMIT 50) ORDER BY created DESC`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.RouteJob])
}
func retireRoute(ctx context.Context, tx pgx.Tx, key, state, reason string) error {
	if state == "failed" || state == "cancelled" {
		if _, e := tx.Exec(ctx, `INSERT INTO role_sync_failures(source,pool_id,target,reason)
 SELECT plan->'rollout'->>'source',plan->'rollout'->>'pool',(plan->'rollout'->>'version')::bigint,$2 FROM route_jobs WHERE id=$1 AND plan ? 'rollout'
 ON CONFLICT(source,pool_id) DO UPDATE SET target=excluded.target,reason=excluded.reason`, key, reason); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO pool_sync_failures(source,target,reason)
 SELECT plan->>'sync_of',(plan->>'pool_version')::bigint,$2 FROM route_jobs WHERE id=$1 AND plan ? 'sync_of'
 ON CONFLICT(source) DO UPDATE SET target=excluded.target,reason=excluded.reason`, key, reason); e != nil {
			return e
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM route_path_watch WHERE job=$1", key); err != nil {
		return err
	}
	// lockPlan serializes release with new borrows, including cancellation.
	if _, e := tx.Exec(ctx, `UPDATE machine_services m SET enabled=false
 WHERE enabled AND (m.job=$1 OR (EXISTS(SELECT FROM route_service_refs r WHERE r.job=$1 AND r.agent_id=m.agent_id)
 AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.id=m.job AND j.state IN ('active','pending'))))
 AND NOT EXISTS(SELECT FROM route_service_refs r WHERE r.agent_id=m.agent_id AND r.job<>$1)`, key); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, "DELETE FROM route_service_refs WHERE job=$1", key); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, "UPDATE route_jobs SET state=$2,reason=$3,finished=now() WHERE id=$1", key, state, reason)
	return e
}
func (s *Server) abortRoute(q *request) (any, error) {
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockPlan(q, tx); err != nil {
			return err
		}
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
	if p.LandingSource != "" {
		var supported bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM agent_status WHERE agent_id=$1 AND runtime->>'shared_landing'='true' AND runtime->>'diagnostics'='1')`, exit.ID).Scan(&supported); err != nil {
			return err
		}
		if !supported {
			return retireRoute(ctx, tx, job.ID, "failed", "landing_incompatible")
		}
	}
	identity := api.AgentName(exit.ID, "exit")
	var plans int
	if e := tx.QueryRow(ctx, "SELECT count(*) FROM plans WHERE id=ANY($1)", in.Plans).Scan(&plans); e != nil {
		return e
	}
	if plans != len(in.Plans) {
		return retireRoute(ctx, tx, job.ID, "failed", "plan_changed")
	}
	if in.Revision == 0 {
		var groups []string
		if e := tx.QueryRow(ctx, "SELECT ARRAY(SELECT jsonb_array_elements_text(config->'groups') FROM node_drafts WHERE job=$1)", job.ID).Scan(&groups); e != nil {
			return e
		}
		if len(in.AccessGroups) > 0 {
			groups = in.AccessGroups
		}
		if len(groups) > 0 {
			tag, e := tx.Exec(ctx, "UPDATE access_groups SET revision=revision+1 WHERE id=ANY($1)", groups)
			if e != nil {
				return e
			}
			if int(tag.RowsAffected()) != len(groups) {
				return retireRoute(ctx, tx, job.ID, "failed", "plan_changed")
			}
		}

		tag, e := tx.Exec(ctx, `INSERT INTO lines(id,name,address,server_name,agent_id,rate_bp,enabled) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, p.Line, in.Name, endpoint, identity, exit.ID, in.Rate, len(in.Plans) > 0)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return retireRoute(ctx, tx, job.ID, "failed", "conflict")
		}
		if len(groups) > 0 {
			if _, e = tx.Exec(ctx, "INSERT INTO access_lines(group_id,line_id) SELECT unnest($1::text[]),$2", groups, p.Line); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(ctx, "DELETE FROM node_drafts WHERE job=$1", job.ID); e != nil {
			return e
		}
		if in.Folder != "" {
			if _, e = tx.Exec(ctx, "INSERT INTO line_group_members(group_id,line_id,pinned) VALUES($1,$2,true)", in.Folder, p.Line); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, "UPDATE line_groups SET version=version+1 WHERE id=$1", in.Folder); e != nil {
				return e
			}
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
		// Recheck after probes, since other lines may have changed since preview.
		if err := checkReplacement(ctx, tx, p.Line, in.Plans); err != nil {
			var missing *missingCoverage
			if errors.As(err, &missing) {
				return retireRoute(ctx, tx, job.ID, "failed", missing.Error())
			}
			return err
		}
		if in.AccessGroups != nil {
			if err := checkLineGroups(ctx, tx, p.Line, in.AccessGroups, in.Plans); err != nil {
				var missing *missingCoverage
				if errors.As(err, &missing) {
					return retireRoute(ctx, tx, job.ID, "failed", missing.Error())
				}
				return err
			}
		}
		keepGrants := false
		if p.EntryUpdate != "" || p.SyncOf != "" || p.Rollout != nil {
			source := p.SyncOf
			if p.EntryUpdate != "" {
				source = p.EntryUpdate
			}
			if p.Rollout != nil {
				source = p.Rollout.Source
			}
			if old != source {
				return retireRoute(ctx, tx, job.ID, "failed", "conflict")
			}
			if e = tx.QueryRow(ctx, "SELECT agent_id=$2 FROM lines WHERE id=$1", p.Line, exit.ID).Scan(&keepGrants); e != nil {
				return e
			}
		}
		if in.AccessGroups != nil {
			if e = replaceMembership(ctx, tx, true, p.Line, in.AccessGroups); e != nil {
				if errors.Is(e, conflict) {
					return retireRoute(ctx, tx, job.ID, "failed", "plan_changed")
				}
				return e
			}
			if _, e = tx.Exec(ctx, `UPDATE grants g SET expires=$2 FROM sessions s JOIN devices d ON d.id=s.device_id
 WHERE g.session_digest=s.digest AND g.line_id=$1 AND g.expires>$2 AND NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=d.account_id AND b.line_id=$1)`, p.Line, time.Now().Unix()); e != nil {
				return e
			}
		}
		if p.EntryUpdate != "" || p.SyncOf != "" || p.Rollout != nil {
			// Move verified slots to the new owner before retiring unused ones.
			if _, e = tx.Exec(ctx, `UPDATE machine_services m SET job=$2,branch=(n->>'branch')::int,standby=NOT (m.agent_id=ANY($4))
 FROM jsonb_array_elements($3::jsonb) n WHERE m.job=$1 AND m.agent_id=n->>'id'`, old, job.ID, allRouteNodes(p), serviceIDs(p)); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, "DELETE FROM pool_sync_failures WHERE source=$1", old); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, "DELETE FROM role_sync_failures WHERE source=$1", old); e != nil {
				return e
			}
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
		// An entry-only change preserves the exit identity and active grants.
		if !keepGrants {
			if _, e = tx.Exec(ctx, "UPDATE grants SET expires=$2 WHERE line_id=$1 AND expires>$2", p.Line, time.Now().Unix()); e != nil {
				return e
			}
		}
	}
	if _, e := tx.Exec(ctx, "INSERT INTO plan_lines(line_id,plan_id) SELECT $1,unnest($2::text[])", p.Line, in.Plans); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, "INSERT INTO line_paths(line_id,group_id) VALUES($1,'') ON CONFLICT(line_id) DO NOTHING", p.Line); e != nil {
		return e
	}
	for i, n := range p.Nodes {
		if _, e := tx.Exec(ctx, "INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES($1,$2,$3,1)", p.Line, n.ID, i); e != nil {
			return e
		}
	}
	if len(p.Alternates) > 0 {
		if _, e := tx.Exec(ctx, "INSERT INTO route_path_watch(job,checked_at,next_check) VALUES($1,now(),now()+interval '45 seconds')", job.ID); e != nil {
			return e
		}
	}
	_, e := tx.Exec(ctx, "UPDATE route_jobs SET state='active',reason='',finished=now() WHERE id=$1", job.ID)
	return e
}

const readySlots = `SELECT count(*),count(*) FILTER(WHERE m.enabled AND a.enabled AND h.enabled AND h.seen>=now()-interval '30 seconds' AND s.healthy AND s.desired=1 AND s.applied=1 AND s.seen>=now()-interval '30 seconds'),
 coalesce(bool_or(s.reason='listen' OR s.reason='config' OR NOT h.enabled OR NOT a.enabled),false)
 FROM machine_services m JOIN machines h ON h.id=m.host_id JOIN agents a ON a.id=m.agent_id JOIN agent_status s ON s.agent_id=a.id WHERE m.agent_id=ANY($1)`

func serviceIDs(p api.RoutePlan) []string {
	ids := make([]string, len(p.Nodes))
	for i, n := range p.Nodes {
		ids[i] = n.ID
	}
	return ids
}

func publicRouteIP(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && ip.Zone() == "" && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("198.18.0.0/15").Contains(ip)
}
func (s *Server) reconcileRoute(ctx context.Context, job api.RouteJob) error {
	var total, healthy int
	var fatal bool
	var ids []string
	for _, n := range allRouteNodes(job.Plan) {
		ids = append(ids, n.ID)
	}
	if e := s.DB.QueryRow(ctx, readySlots, ids).Scan(&total, &healthy, &fatal); e != nil {
		return e
	}
	reason := "waiting"
	var report *api.RouteReport
	if fatal || total != len(ids) {
		reason = "service_failed"
	}
	live := reason != "service_failed" && total == healthy
	for _, path := range routePaths(job.Plan) {
		checked := job.Plan
		checked.Nodes, checked.Rank = path.Nodes, path.Rank
		test, err := s.inspectPath(ctx, checked, live, true, true)
		if err != nil && !errors.Is(err, conflict) {
			return err
		}
		if test == nil {
			reason = "service_failed"
			break
		}
		if report == nil {
			report = test
		}
		if !live {
			// Preserve the failing service and its address even when no
			// public probe can run. Prefer the fatal branch over pending ones.
			if slices.ContainsFunc(test.Hops, func(h api.HopHealth) bool {
				return h.State == "listen" || h.State == "config" || h.State == "disabled"
			}) {
				report = test
				break
			}
			if slices.ContainsFunc(test.Hops, func(h api.HopHealth) bool { return h.State != "ok" }) {
				report = test
			}
			continue
		}
		reason = deploymentFailure(test)
		if reason == "" && checked.Input.Delivery == "gtm" && !checked.Input.ManagedDNS && !domainReady(test) {
			reason = "gtm_probe"
		}
		if reason != "" {
			report = test
			break
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(&request{Context: ctx}, tx); e != nil {
			return e
		}
		var expired bool
		e := tx.QueryRow(ctx, "SELECT created<now()-interval '120 seconds' FROM route_jobs WHERE id=$1 AND state='pending' FOR UPDATE", job.ID).Scan(&expired)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if job.Plan.SyncOf != "" || job.Plan.Rollout != nil {
			group, version := job.Plan.Input.Pool, job.Plan.PoolVersion
			if r := job.Plan.Rollout; r != nil {
				group, version = r.Pool, r.Version
			}
			var allowed bool
			if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM front_pools WHERE id=$1 AND sync_version>0 AND sync_version<=$2)", group, version).Scan(&allowed); e != nil {
				return e
			}
			if !allowed {
				return retireRoute(ctx, tx, job.ID, "cancelled", "superseded")
			}
		}
		if report != nil {
			if _, e = tx.Exec(ctx, "UPDATE route_jobs SET report=$2 WHERE id=$1", job.ID, report); e != nil {
				return e
			}
		}
		if reason == "" {
			if e = tx.QueryRow(ctx, readySlots, ids).Scan(&total, &healthy, &fatal); e != nil {
				return e
			}
			if healthy == len(ids) && total == healthy {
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
	return errors.Join(s.reconcileDeployments(ctx), s.reconcilePaths(ctx))
}
func (s *Server) reconcileDeployments(ctx context.Context) error {
	syncErr := errors.Join(s.stageNodeDrafts(ctx), s.stagePoolChanges(ctx), s.stageRoleChanges(ctx))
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
	return errors.Join(syncErr, ctx.Err(), errors.Join(failures...))
}
func (s *Server) RunRoutes(ctx context.Context) {
	// Slow probes or a large batch of deployments must not stall the other queue.
	var worker errgroup.Group
	worker.Go(func() error {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				if e := s.TrackJob(ctx, "入口健康检查", 3, func() error { return s.reconcilePaths(ctx) }); e != nil && ctx.Err() == nil {
					log.Printf("route failover failed (%T)", e)
				}
			}
		}
	})
	defer worker.Wait()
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
			if e := s.TrackJob(ctx, "节点部署同步", 3, func() error { return s.reconcileDeployments(ctx) }); e != nil && ctx.Err() == nil {
				log.Printf("route rollout failed (%T)", e)
			}
		}
	}
}

// Keep the original handshake gate for already installed legacy agents.
// A denied or unconfigured HTTPS test site is informational: outbound rules
// may intentionally allow only particular destinations.
func domainReady(report *api.RouteReport) bool {
	return report.Domain != nil && deploymentFailure(&api.RouteReport{Entrances: []api.EntranceProbe{*report.Domain}}) == ""
}

func deploymentFailure(r *api.RouteReport) string {
	if len(r.Entrances) == 0 {
		return "public_probe"
	}
	for _, entry := range r.Entrances {
		if entry.State != "ok" {
			return "public_probe"
		}
		legacy := len(entry.Checks) == 4
		states := make(map[string]string, len(entry.Checks))
		for _, check := range entry.Checks {
			legacy = legacy && check.State == "unsupported"
			states[check.Kind] = check.State
		}
		for _, kind := range []string{"authorization", "transfer", "meter"} {
			if states[kind] != "ok" && !(legacy && states[kind] == "unsupported") {
				return "probe_" + kind
			}
		}
	}
	return ""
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
         EXISTS(SELECT 1 FROM route_slots m JOIN maintenance_tasks t ON t.host_id=m.host_id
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
		if _, err := tx.Exec(q, `WITH unbound AS (DELETE FROM line_group_members WHERE line_id=$1 RETURNING group_id)
 UPDATE line_groups SET version=version+1 WHERE id IN(SELECT group_id FROM unbound)`, ref.ID); err != nil {
			return err
		}
		if err := releaseLineBindings(q, tx, ref.ID); err != nil {
			return err
		}
		_, err = tx.Exec(q, "UPDATE lines SET revision=revision+1 WHERE id=$1", ref.ID)
		return err
	})
	return api.Result{OK: e == nil}, e
}
