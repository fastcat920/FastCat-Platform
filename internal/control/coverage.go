package control

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// A configured line counts even during temporary downtime. Actual reachability
// is still enforced by available_lines when listing lines or issuing grants.
const enabledBinding = ` FROM effective_plan_lines b JOIN lines l ON l.id=b.line_id
 WHERE b.plan_id=p.id AND l.enabled AND l.retired_at IS NULL
 AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived')`

const protectedPlan = ` (EXISTS(SELECT FROM products s WHERE s.plan_id=p.id AND (s.config->>'visible')::boolean)
 OR EXISTS(SELECT FROM accounts a WHERE a.plan_id=p.id AND a.closed_at=0 AND NOT a.suspended AND a.expires>extract(epoch FROM statement_timestamp()))
 OR EXISTS(SELECT FROM gift_batches b JOIN gift_batch_cards c ON c.batch_id=b.id
 WHERE b.offer->>'plan'=p.id AND c.voided_at=0 AND c.activated_at=0
 AND (c.owner IS NOT NULL OR b.enabled AND b.expires>extract(epoch FROM statement_timestamp())))
 OR EXISTS(SELECT FROM registration_settings r WHERE r.enabled AND r.plan=p.id AND r.days>0))`

type missingCoverage struct {
	Plans []api.PlanName `json:"plans"`
}

func (*missingCoverage) Error() string { return "plan_requires_line" }

func checkUncovered(ctx context.Context, tx pgx.Tx, predicate string, args ...any) error {
	rows, err := tx.Query(ctx, "SELECT p.id,p.name FROM plans p WHERE "+predicate+" ORDER BY p.id", args...)
	if err != nil {
		return err
	}
	plans, err := pgx.CollectRows(rows, pgx.RowToStructByPos[api.PlanName])
	if err != nil {
		return err
	}
	if len(plans) > 0 {
		return &missingCoverage{Plans: plans}
	}
	return nil
}

// All writers of the coverage invariant take lockPlan before any row locks.
// Keep the lock and the check in separate statements for READ COMMITTED.
func requireCoverage(ctx context.Context, tx pgx.Tx, plan string) error {
	return checkUncovered(ctx, tx, `p.id=$1 AND NOT EXISTS(SELECT 1`+enabledBinding+`)`, plan)
}

func checkReplacement(ctx context.Context, tx pgx.Tx, line string, retain []string) error {
	keepGroup := retain != nil
	if !keepGroup {
		if e := checkOverrideCoverage(ctx, tx, "", line); e != nil {
			return e
		}
	}
	if retain == nil {
		retain = []string{}
	}
	return checkUncovered(ctx, tx, `p.id IN (SELECT plan_id FROM effective_plan_lines WHERE line_id=$1)
 AND NOT ($3 AND EXISTS(SELECT FROM inherited_plan_lines i WHERE i.plan_id=p.id AND i.line_id=$1)) AND NOT (p.id=ANY($2::text[])) AND `+protectedPlan+` AND NOT EXISTS(SELECT 1`+enabledBinding+` AND l.id<>$1)`, line, retain, keepGroup)
}

func planCoverage(q *request, tx pgx.Tx, id string) (api.PlanCoverage, error) {
	result := api.PlanCoverage{Plan: id, Lines: []api.PlanLine{}}
	var found bool
	if err := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM plans WHERE id=$1)", id).Scan(&found); err != nil {
		return result, err
	}
	if !found {
		return result, api.Error{Code: "not_found"}
	}
	rows, err := tx.Query(q, `SELECT l.id,l.name,b.line_id IS NOT NULL,l.enabled,
 l.enabled AND EXISTS(SELECT FROM available_lines v JOIN agents a ON a.id=v.agent_id AND a.enabled WHERE v.id=l.id),
 EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.state='pending'),l.revision,
 ARRAY(SELECT g.name FROM access_groups g JOIN access_lines al ON al.group_id=g.id JOIN access_plans ap ON ap.group_id=g.id WHERE ap.plan_id=$1 AND al.line_id=l.id ORDER BY g.name)
 FROM lines l LEFT JOIN plan_lines b ON b.line_id=l.id AND b.plan_id=$1
 WHERE l.retired_at IS NULL AND NOT EXISTS(SELECT FROM route_jobs j WHERE j.line_id=l.id AND j.reason='archived') ORDER BY l.id`, id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	// Do not invalidate a user's edits just because a heartbeat changed.
	type stamp struct {
		ID                string
		Revision          int64
		Assigned, Pending bool
		Sources           []string
	}
	var versions []stamp
	for rows.Next() {
		var l api.PlanLine
		var rev int64
		if err = rows.Scan(&l.ID, &l.Name, &l.Assigned, &l.Enabled, &l.Available, &l.Pending, &rev, &l.Sources); err != nil {
			return result, err
		}
		result.Lines = append(result.Lines, l)
		versions = append(versions, stamp{l.ID, rev, l.Assigned, l.Pending, l.Sources})
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	raw, err := json.Marshal([]any{id, versions})
	if err != nil {
		return result, err
	}
	result.Revision = api.Hash(raw)
	return result, nil
}
func (s *Server) planLines(q *request) (any, error) {
	id := q.r.PathValue("id")
	if !shortName.MatchString(id) {
		return nil, bad
	}
	change := q.r.Method == http.MethodPost
	var v api.PlanLinesChange
	if change && (q.decode(&v) != nil || len(v.Revision) != 64 || len(v.Add)+len(v.Remove) == 0 || len(v.Add)+len(v.Remove) > 1000) {
		return nil, bad
	}
	var out api.PlanCoverage
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if change {
			if e := lockPlan(q, tx); e != nil {
				return e
			}
		}
		current, e := planCoverage(q, tx, id)
		if e != nil {
			return e
		}
		if !change {
			out = current
			return nil
		}
		if current.Revision != v.Revision {
			return conflict
		}
		index := make(map[string]api.PlanLine, len(current.Lines))
		for _, l := range current.Lines {
			index[l.ID] = l
		}
		for _, delta := range []struct {
			lines []string
			add   bool
		}{{v.Add, true}, {v.Remove, false}} {
			for _, key := range delta.lines {
				l, ok := index[key]
				if !ok || l.Assigned == delta.add {
					return bad
				}
				if l.Pending {
					return conflict
				}
				delete(index, key)
			}
		}
		// Revision changes fence stale line editors and in-flight grant issuance.
		tag, e := tx.Exec(q, `UPDATE lines SET revision=revision+1 WHERE id=ANY($1::text[]) AND retired_at IS NULL`, append(v.Add, v.Remove...))
		if e != nil {
			return e
		}
		if tag.RowsAffected() != int64(len(v.Add)+len(v.Remove)) {
			return conflict
		}
		if _, e = tx.Exec(q, "INSERT INTO plan_lines(plan_id,line_id) SELECT $1,unnest($2::text[])", id, v.Add); e != nil {
			return e
		}
		if len(v.Remove) > 0 {
			if _, e = tx.Exec(q, "DELETE FROM plan_lines WHERE plan_id=$1 AND line_id=ANY($2::text[])", id, v.Remove); e != nil {
				return e
			}
			if e = checkUncovered(q, tx, `p.id=$1 AND `+protectedPlan+` AND NOT EXISTS(SELECT 1`+enabledBinding+`)`, id); e != nil {
				return e
			}
			if _, e = tx.Exec(q, `UPDATE grants g SET expires=$3 FROM sessions s JOIN devices d ON d.id=s.device_id JOIN accounts a ON a.id=d.account_id
 WHERE g.session_digest=s.digest AND a.plan_id=$1 AND g.line_id=ANY($2::text[]) AND g.expires>$3 AND NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=a.id AND b.line_id=g.line_id)`, id, v.Remove, time.Now().Unix()); e != nil {
				return e
			}
		}
		out, e = planCoverage(q, tx, id)
		return e
	})
	return out, err
}
