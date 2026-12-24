package control

import (
	"context"
	"errors"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

const roleCandidates = ` FROM route_jobs j
 JOIN lines l ON l.id=j.line_id
 JOIN route_role_pools b ON b.job=j.id
 JOIN front_pools p ON p.id=b.pool_id
 LEFT JOIN role_sync_failures f ON f.source=j.id AND f.pool_id=p.id AND f.target>=p.sync_version
 LEFT JOIN route_jobs t ON t.line_id=j.line_id AND t.state='pending'
 WHERE j.state='active' AND p.sync_version>b.version`
const roleReady = roleCandidates + " AND l.enabled AND f.source IS NULL AND t.id IS NULL" + enrolledReady

// Only the requested group is refreshed. Other groups and policies use the
// approved versions from the active job, even if newer drafts exist.
func (s *Server) stageRoleChanges(ctx context.Context) error {
	if s.CA == nil {
		return nil
	}
	rows, err := s.DB.Query(ctx, "SELECT j.id,p.id"+roleReady+" ORDER BY j.created,j.id,p.id LIMIT 8")
	if err != nil {
		return err
	}
	type work struct{ Job, Pool string }
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[work])
	if err != nil {
		return err
	}
	var failures []error
	for _, v := range changes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			q := &request{Context: ctx, zone: s.GTMZone}
			if e := lockPlan(q, tx); e != nil {
				return e
			}
			var old api.RoutePlan
			var current api.RouteInput
			var version int64
			err := tx.QueryRow(q, `SELECT j.plan,p.version,p.sync_actor,l.name,l.revision,l.rate_bp,
 ARRAY(SELECT plan_id FROM plan_lines pl WHERE pl.line_id=l.id ORDER BY plan_id)`+roleReady+" AND j.id=$1 AND p.id=$2 FOR UPDATE OF j,l", v.Job, v.Pool).Scan(&old, &version, &q.staff.ID, &current.Name, &current.Revision, &current.Rate, &current.Plans)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			in := old.Input
			in.Key, in.Line, in.Revision, in.Folder = "role-"+id()[:32], old.Line, current.Revision, ""
			in.AccessGroups = nil
			in.Name, in.Plans, in.Rate = current.Name, current.Plans, current.Rate
			b, e := refreshRouteGroup(q, tx, old, in, v.Pool)
			if e != nil {
				var issue api.Error
				if !errors.As(e, &issue) {
					return e
				}
				_, e = tx.Exec(q, `INSERT INTO role_sync_failures(source,pool_id,target,reason) VALUES($1,$2,$3,$4)
 ON CONFLICT(source,pool_id) DO UPDATE SET target=excluded.target,reason=excluded.reason`, v.Job, v.Pool, version, issue.Code)
				return e
			}
			_, e = stageRoute(q, tx, b)
			return e
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
