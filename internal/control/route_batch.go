package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fmt"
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
	if input.Kind == "create" {
		return createBatch(q, tx, input)
	}
	if input.Template != nil || len(input.Exits) > 0 || len(input.Lines) == 0 || len(input.Lines) > 25 || !shortName.MatchString(input.Key) || len(input.Key) < 16 ||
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
		previous.AccessGroups = nil
		previous.Name, previous.Rate, previous.Plans = name, rate, plans
		previous.Line, previous.Revision, previous.Folder = ref.ID, ref.Revision, ""
		previous.Port, previous.RelayPort, previous.ExitPort = 0, 0, 0
		for j := range previous.ExtraRelays {
			previous.ExtraRelays[j].Port = 0
		}
		previous.Key = "batch-" + api.Hash([]byte(input.Key + "\x00" + ref.ID))[:32]
		if input.Kind == "policy" {
			if previous.Landing == "shared" {
				previous.Landing, previous.SharedExit = "auto", ""
			}
			previous.Policy, previous.Outlet, previous.OutletPool = input.Target, "", ""
		}
		if input.Kind == "pool" {
			if previous.Mode == "direct" {
				return result, nil, bad
			}
			previous.EntryPools = nil
			previous.Front, previous.Pool, previous.Fronts, previous.FrontStrategy = "", input.Target, nil, ""
		}
		b, e := planRouteWith(q, tx, previous, hosts)
		if e != nil {
			return result, nil, e
		}
		result.Plans = append(result.Plans, b.plan)
		batch = append(batch, b)
	}
	return signBatch(result, batch)
}
func signBatch(result api.BatchRoutesPlan, batch []*routeBuild) (api.BatchRoutesPlan, []*routeBuild, error) {
	total := 0
	for _, p := range result.Plans {
		total += len(allRouteNodes(p))
	}
	if total > 256 {
		return result, nil, api.Error{Code: "batch_capacity"}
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
		q.task = &taskContext{Reference: a.Input.Key}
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
			q.task.Jobs = append(q.task.Jobs, b.plan.Input.Key)
			if _, e = stageRoute(q, tx, b); e != nil {
				return e
			}
		}
		_, e = tx.Exec(q, "INSERT INTO route_batches(id,digest,input) VALUES($1,$2,$3)", a.Input.Key, a.Digest, result.Input)
		return e
	})
	return api.Result{OK: err == nil}, err
}

// buildBatch reserves in memory first. applyRouteBatch replays this under
// the same lock and commits every reservation or none of them.
func createBatch(q *request, tx pgx.Tx, input api.BatchRoutes) (api.BatchRoutesPlan, []*routeBuild, error) {
	result := api.BatchRoutesPlan{Input: input}
	if !shortName.MatchString(input.Key) || len(input.Key) < 16 || len(input.Lines) > 0 || input.Template == nil || (len(input.Exits) > 0) == (input.Target != "") {
		return result, nil, bad
	}
	template := *input.Template
	if template.Line != "" || template.Revision != 0 || template.Exit != "" || template.Key != "" || strings.TrimSpace(template.Name) == "" {
		return result, nil, bad
	}
	if err := lockPlan(q, tx); err != nil {
		return result, nil, err
	}
	exits := input.Exits
	if input.Target != "" {
		p, err := readServerPool(q, tx, input.Target)
		if err != nil {
			return result, nil, err
		}
		result.SourceVersion = p.Version
		for _, m := range p.Members {
			exits = append(exits, m.Machine)
		}
	}
	if len(exits) < 1 || len(exits) > 25 {
		return result, nil, api.Error{Code: "batch_size"}
	}
	shared := map[string]*routeHost{}
	var builds []*routeBuild
	for i, id := range exits {
		if !hostID.MatchString(id) || slices.Contains(exits[:i], id) {
			return result, nil, bad
		}
		in := template
		in.Key = "create-" + api.Hash([]byte(input.Key + "\x00" + id))[:32]
		in.Name = fmt.Sprintf("%s %02d", strings.TrimSpace(in.Name), i+1)
		in.Exit = id
		b, err := planRouteWith(q, tx, in, shared)
		if err != nil {
			return result, nil, err
		}
		result.Plans = append(result.Plans, b.plan)
		builds = append(builds, b)
	}
	return signBatch(result, builds)
}
