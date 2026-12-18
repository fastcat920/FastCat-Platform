package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
)

// Serialize multi-host reservations with single-route previews. No network
// request or probe runs under this lock. Ports are shared in memory for a
// preview and reserved by a single transaction on confirmation.
func lockPlan(q *request, tx pgx.Tx) error {
	_, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(7210,4422)")
	return e
}
func buildBatch(q *request, tx pgx.Tx, input api.BatchRoutes) (api.BatchRoutesPlan, []*routeBuild, error) {
	result := api.BatchRoutesPlan{Input: input}
	if len(input.Lines) == 0 || len(input.Lines) > 25 || !shortName.MatchString(input.Key) || len(input.Key) < 16 ||
		(input.Kind != "policy" && input.Kind != "pool" && input.Kind != "refresh") || input.Kind == "pool" && input.Target == "" || input.Kind == "refresh" && input.Target != "" {
		return result, nil, bad
	}
	if e := lockPlan(q, tx); e != nil {
		return result, nil, e
	}
	slices.SortFunc(input.Lines, func(a, b api.RouteRef) int { return strings.Compare(a.ID, b.ID) })
	var batch []*routeBuild
	hosts := map[string]*routeHost{}
	for i, ref := range input.Lines {
		if !shortName.MatchString(ref.ID) || ref.Revision < 1 || i > 0 && ref.ID == input.Lines[i-1].ID {
			return result, nil, bad
		}
		var previous api.RouteInput
		var name string
		var plans []string
		var rate int64
		e := tx.QueryRow(q, `SELECT j.plan->'input',l.name,l.rate_bp,ARRAY(SELECT plan_id FROM plan_lines pl WHERE pl.line_id=l.id ORDER BY plan_id)
 FROM lines l JOIN route_jobs j ON j.line_id=l.id AND j.state='active'
 WHERE l.id=$1 AND l.revision=$2 AND l.enabled AND NOT EXISTS(SELECT 1 FROM route_jobs t WHERE t.line_id=l.id AND t.state='pending') FOR SHARE OF l`, ref.ID, ref.Revision).Scan(&previous, &name, &rate, &plans)
		if errors.Is(e, pgx.ErrNoRows) {
			return result, nil, conflict
		}
		if e != nil {
			return result, nil, e
		}
		previous.Name, previous.Rate, previous.Plans = name, rate, plans
		previous.Line, previous.Revision, previous.Port = ref.ID, ref.Revision, 0
		previous.Key = "batch-" + api.Hash([]byte(input.Key + "\x00" + ref.ID))[:32]
		if input.Kind == "policy" {
			previous.Policy = input.Target
		}
		if input.Kind == "pool" {
			if previous.Mode == "direct" {
				return result, nil, bad
			}
			previous.Front, previous.Pool = "", input.Target
		}
		b, e := planRouteWith(q, tx, previous, hosts)
		if e != nil {
			return result, nil, e
		}
		result.Plans = append(result.Plans, b.plan)
		batch = append(batch, b)
	}
	b, e := json.Marshal(result)
	if e != nil {
		return result, nil, e
	}
	result.Digest = api.Hash(b)
	return result, batch, nil
}
func (s *Server) previewRouteBatch(q *request) (any, error) {
	var in api.BatchRoutes
	if s.CA == nil || q.decode(&in) != nil {
		return nil, bad
	}
	var plan api.BatchRoutesPlan
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var err error
		plan, _, err = buildBatch(q, tx, in)
		return err
	})
	return plan, e
}
func (s *Server) applyRouteBatch(q *request) (any, error) {
	var a api.BatchRoutesApproval
	if s.CA == nil || q.decode(&a) != nil || len(a.Digest) != 64 || !shortName.MatchString(a.Input.Key) {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var match bool
		e := tx.QueryRow(q, `SELECT digest=$2 AND input=$3::jsonb FROM route_batches WHERE id=$1`, a.Input.Key, a.Digest, a.Input).Scan(&match)
		if e == nil {
			if !match {
				return conflict
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		result, batch, e := buildBatch(q, tx, a.Input)
		if e != nil {
			return e
		}
		if result.Digest != a.Digest {
			return api.Error{Code: "replan"}
		}
		for _, b := range batch {
			if _, e = stageRoute(q, tx, b); e != nil {
				return e
			}
		}
		_, e = tx.Exec(q, "INSERT INTO route_batches(id,digest,input) VALUES($1,$2,$3)", a.Input.Key, a.Digest, result.Input)
		return e
	})
	return api.Result{OK: err == nil}, err
}
