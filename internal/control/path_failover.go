package control

import (
	"context"
	"errors"
	"slices"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

type pathCheck struct {
	Plan     api.RoutePlan
	Revision int64
	Failures int
	Lease    string
}

// A candidate may keep serving through its remaining healthy entry branches.
// Every common hop is mandatory. An outlet failure cannot turn into direct
// access, and one bad front must not force a new exit for all clients.
const checkSlots = `WITH slots AS (
 SELECT * FROM managed_slots WHERE job=$1 AND agent_id=ANY($2)
)
SELECT count(*)=cardinality($2::text[]) AND bool_and(ready) FILTER(WHERE scope IN ('exit','outlet'))
 AND ($3 OR EXISTS(SELECT 1 FROM slots f WHERE f.scope='front' AND f.ready
 AND NOT EXISTS(SELECT 1 FROM slots t WHERE t.scope='tunnel' AND t.branch=f.branch AND NOT t.ready)))
 FROM slots`

type pathReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func pathReady(ctx context.Context, db pathReader, p api.RoutePlan) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, checkSlots, p.Input.Key, serviceIDs(p), p.Input.Mode == "direct").Scan(&ok)
	return ok, err
}

func (s *Server) verifyPath(ctx context.Context, p api.RoutePlan) (*api.RouteReport, string, error) {
	ok, err := pathReady(ctx, s.DB, p)
	if err != nil || !ok {
		return nil, "service_failed", err
	}
	// Authenticate the pinned destination, round-trip test data and check its
	// non-billable receipt. Do not contact external diagnostic sites here.
	report, err := s.inspectPath(ctx, p, true, false, false)
	if err != nil {
		return nil, "", err
	}
	if p.Input.Delivery == "gtm" && !p.Input.ManagedDNS && !domainReady(report) {
		return report, "gtm_probe", nil
	}
	reason := "public_probe"
	for _, probe := range report.Entrances {
		reason = deploymentFailure(&api.RouteReport{Entrances: []api.EntranceProbe{probe}})
		if reason == "" {
			return report, "", nil
		}
	}
	return report, reason, nil
}

func (s *Server) pathStatus(q *request) (any, error) {
	var out api.PathSummary
	rows, e := s.DB.Query(q, `SELECT w.job,w.failures,w.reason,extract(epoch FROM w.checked_at)::bigint
 FROM route_path_watch w JOIN route_jobs j ON w.job=j.id JOIN lines l ON l.id=j.line_id
 WHERE j.state='active' AND l.enabled ORDER BY w.job`)
	if e != nil {
		return nil, e
	}
	out.Watches, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.PathWatch])
	if e != nil {
		return nil, e
	}
	rows, e = s.DB.Query(q, `SELECT e.job,l.id,l.name,e.previous,e.current_rank,e.reason,extract(epoch FROM e.created)::bigint
 FROM route_path_events e JOIN route_jobs j ON e.job=j.id JOIN lines l ON l.id=j.line_id ORDER BY e.seq DESC LIMIT 50`)
	if e != nil {
		return nil, e
	}
	out.Events, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.PathEvent])
	return out, e
}

// Lease a bounded set of lines. Heartbeat loss bypasses the routine probe
// interval. No transaction or advisory lock is held across a network check.
func (s *Server) reconcilePaths(ctx context.Context) error {
	if s.CA == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	rows, e := s.DB.Query(ctx, `WITH due AS (
 SELECT w.job,j.plan,l.revision FROM route_path_watch w
 JOIN route_jobs j ON j.id=w.job JOIN lines l ON l.id=j.line_id
 WHERE j.state='active' AND l.enabled AND (w.lease_until IS NULL OR w.lease_until<=now())
 AND NOT EXISTS(SELECT 1 FROM route_jobs t WHERE t.line_id=j.line_id AND t.state='pending')
 AND (w.next_check<=now() OR (w.failures=0 AND NOT EXISTS(SELECT 1 FROM available_lines x WHERE x.id=l.id)))
 ORDER BY w.next_check,w.job LIMIT 4 FOR UPDATE OF w SKIP LOCKED
)
UPDATE route_path_watch w SET lease=$1,lease_until=now()+interval '150 seconds'
 FROM due WHERE w.job=due.job RETURNING due.plan,due.revision,w.failures,w.lease`, id())
	if e != nil {
		return e
	}
	checks, e := pgx.CollectRows(rows, pgx.RowToStructByPos[pathCheck])
	if e != nil {
		return e
	}
	var group errgroup.Group
	group.SetLimit(4)
	for _, v := range checks {
		group.Go(func() error {
			err := s.checkActive(ctx, v)
			if err != nil && ctx.Err() == nil {
				// A database error is not proof that the user's route failed.
				_, _ = s.DB.Exec(ctx, "UPDATE route_path_watch SET lease='',lease_until=NULL,next_check=now()+interval '5 seconds' WHERE job=$1 AND lease=$2", v.Plan.Input.Key, v.Lease)
				if errors.Is(err, conflict) {
					return nil
				}
			}
			return err
		})
	}
	return group.Wait()
}

func (s *Server) checkActive(ctx context.Context, v pathCheck) error {
	save := func(failures int, reason string, delay int) error {
		_, e := s.DB.Exec(ctx, `UPDATE route_path_watch SET checked_at=now(),failures=$3,reason=$4,
 next_check=now()+make_interval(secs=>$5),lease='',lease_until=NULL WHERE job=$1 AND lease=$2`, v.Plan.Input.Key, v.Lease, failures, reason, delay)
		return e
	}
	_, reason, err := s.verifyPath(ctx, v.Plan)
	if err != nil {
		return err
	}
	if reason == "" {
		return save(0, "", 45)
	}
	if v.Failures == 0 {
		return save(1, reason, 3)
	}
	// Never switch on the first failure, never silently downgrade to direct
	// and never pre-empt a working backup when its primary comes back.
	for _, path := range v.Plan.Alternates {
		next := promote(v.Plan, path)
		report, why, e := s.verifyPath(ctx, next)
		if e != nil {
			return e
		}
		if why != "" {
			continue
		}
		return s.commitPath(ctx, v, next, report, reason, "system")
	}
	return save(min(1000, v.Failures+1), "no_backup", 12)
}

func promote(p api.RoutePlan, path api.RouteVariant) api.RoutePlan {
	all := routePaths(p)
	p.Rank, p.Nodes = path.Rank, path.Nodes
	p.Alternates = slices.DeleteFunc(all, func(v api.RouteVariant) bool { return v.Rank == p.Rank })
	slices.SortFunc(p.Alternates, func(a, b api.RouteVariant) int { return a.Rank - b.Rank })
	return p
}

func (s *Server) switchPath(q *request) (any, error) {
	var input api.RouteSwitch
	key := q.r.PathValue("id")
	if s.CA == nil || !shortName.MatchString(key) || q.decode(&input) != nil || input.Revision < 1 || input.Rank < 0 || input.Rank >= maxRoutePaths {
		return nil, bad
	}
	if !s.throttle(q.r, "switch_path", 30) {
		return nil, api.Error{Code: "retry_later"}
	}
	var v pathCheck
	err := s.DB.QueryRow(q, `SELECT j.plan,l.revision FROM route_jobs j JOIN lines l ON l.id=j.line_id
 WHERE j.id=$1 AND j.state='active' AND l.enabled AND l.revision=$2`, key, input.Revision).Scan(&v.Plan, &v.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, conflict
	}
	if err != nil {
		return nil, err
	}
	for _, path := range v.Plan.Alternates {
		if path.Rank != input.Rank {
			continue
		}
		next := promote(v.Plan, path)
		report, reason, e := s.verifyPath(q, next)
		if e != nil {
			return nil, e
		}
		if reason != "" {
			return nil, api.Error{Code: "path_unavailable"}
		}
		err = s.commitPath(q, v, next, report, "manual", q.staff.ID)
		return api.Result{OK: err == nil}, err
	}
	return nil, bad
}

// Swap the entire, already running path atomically. The line and entitlement
// rows remain the same. Historical grants remain attributable but cannot be
// used for new connections to either this or the previous landing.
func (s *Server) commitPath(ctx context.Context, v pathCheck, next api.RoutePlan, report *api.RouteReport, reason, actor string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(&request{Context: ctx}, tx); e != nil {
			return e
		}
		var ok bool
		e := tx.QueryRow(ctx, `SELECT (w.lease=$4 OR $4='') AND NOT EXISTS(SELECT 1 FROM route_jobs t
 WHERE t.line_id=l.id AND t.state='pending') AND NOT EXISTS(
 SELECT 1 FROM machine_services ms JOIN maintenance_tasks mt ON mt.host_id=ms.host_id
 WHERE ms.job=j.id AND ms.enabled AND ms.agent_id=ANY($5) AND mt.state IN ('queued','running'))
 FROM lines l JOIN route_jobs j ON j.line_id=l.id JOIN route_path_watch w ON w.job=j.id
 WHERE j.id=$1 AND j.state='active' AND l.enabled AND l.revision=$2 AND l.agent_id=$3
 FOR UPDATE OF j,l,w`, next.Input.Key, v.Revision, nodeOf(v.Plan, "exit").ID, v.Lease, serviceIDs(next)).Scan(&ok)
		if errors.Is(e, pgx.ErrNoRows) || e == nil && !ok {
			return conflict
		}
		if e != nil {
			return e
		}
		if ok, e = pathReady(ctx, tx, next); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		if reason == "service_failed" {
			if recovered, e := pathReady(ctx, tx, v.Plan); e != nil {
				return e
			} else if recovered {
				return conflict
			}
		}
		// A repeated hardware fault must not cause an unbounded failover loop.
		if reason != "manual" {
			var blocked bool
			if e = tx.QueryRow(ctx, `SELECT count(*)>=2 FROM route_path_events WHERE job=$1 AND reason<>'manual' AND created>now()-interval '60 seconds'`, next.Input.Key).Scan(&blocked); e != nil {
				return e
			}
			if blocked {
				_, e = tx.Exec(ctx, `UPDATE route_path_watch SET checked_at=now(),reason='cooldown',failures=2,next_check=now()+interval '15 seconds',lease='',lease_until=NULL WHERE job=$1`, next.Input.Key)
				return e
			}
		}
		exit := nodeOf(next, "exit")
		if _, e = tx.Exec(ctx, `UPDATE machine_services SET standby=NOT (agent_id=ANY($2)) WHERE job=$1 AND enabled`, next.Input.Key, serviceIDs(next)); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE lines SET agent_id=$2,address=$3,server_name=$4,revision=revision+1 WHERE id=$1`, next.Line, exit.ID, next.Nodes[0].Address, api.AgentName(exit.ID, "exit")); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "DELETE FROM path_hops WHERE line_id=$1", next.Line); e != nil {
			return e
		}
		for i, n := range next.Nodes {
			if _, e = tx.Exec(ctx, "INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES($1,$2,$3,1)", next.Line, n.ID, i); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(ctx, `UPDATE grants SET expires=least(expires,floor(extract(epoch FROM now()))::bigint) WHERE line_id=$1 AND expires>extract(epoch FROM now())`, next.Line); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "UPDATE route_jobs SET plan=$2,report=$3 WHERE id=$1", next.Input.Key, next, report); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO route_path_events(job,previous,current_rank,reason,actor) VALUES($1,$2,$3,$4,$5)", next.Input.Key, v.Plan.Rank, next.Rank, reason, actor); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE route_path_watch SET checked_at=now(),reason='',failures=0,next_check=now()+interval '45 seconds',lease='',lease_until=NULL WHERE job=$1`, next.Input.Key)
		return e
	})
}
