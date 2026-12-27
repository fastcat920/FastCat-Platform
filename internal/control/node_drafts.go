package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func nodeNumber(q *request, tx pgx.Tx, line string) (int64, error) {
	var n int64
	err := tx.QueryRow(q, `SELECT node_no FROM node_numbers WHERE line_id=$1`, line).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(q, `INSERT INTO node_numbers(line_id) VALUES($1) RETURNING node_no`, line).Scan(&n)
	}
	return n, err
}

type nodeDraft struct {
	NodeNo  int64    `json:"node_no"`
	Host    string   `json:"host"`
	Name    string   `json:"name"`
	Address string   `json:"address"`
	Port    int      `json:"port"`
	Rate    int      `json:"rate_bp"`
	Plans   []string `json:"plans"`
	Groups  []string `json:"groups"`
	Policy  string   `json:"policy"`
	Line    string   `json:"line"`
}

func (s *Server) saveNodeDraft(q *request) (any, error) {
	var d nodeDraft
	if q.decode(&d) != nil || d.Port < 30000 || d.Port > 49999 || d.Rate < 100 || d.Rate > 100000 || len(d.Groups) > 1000 || len(d.Plans) > 1000 || d.Groups == nil || d.Plans == nil {
		return nil, bad
	}
	job := id()
	d.Host = "h-" + id()[:12]
	d.Line = "ln-" + api.Hash([]byte(job))[:16]
	m := api.MachineInput{ID: d.Host, Name: d.Name, Address: d.Address}
	if !normalizeMachine(&m) {
		return nil, bad
	}
	d.Name, d.Address = m.Name, m.Address
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var err error
		d.NodeNo, err = nodeNumber(q, tx, d.Line)
		if err != nil {
			return err
		}
		tag, e := tx.Exec(q, `INSERT INTO node_drafts(host,job,actor,config)
 SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM plans WHERE id=ANY($5::text[]) AND id<>'未开通')=cardinality($5::text[])
 AND (SELECT count(*) FROM access_groups WHERE id=ANY($6::text[]))=cardinality($6::text[])
 AND ($7='' OR EXISTS(SELECT FROM egress_policies WHERE id=$7 AND coalesce(board->>'unsupported','')=''))
 AND NOT EXISTS(SELECT FROM machines WHERE address=$8 AND archived_at IS NULL)
 AND NOT EXISTS(SELECT FROM host_enrollments WHERE scope='host' AND quick->>'prepared'='true' AND quick->>'address'=$8)
 AND NOT EXISTS(SELECT FROM node_drafts WHERE config->>'address'=$8)`, d.Host, job, q.staff.ID, d, d.Plans, d.Groups, d.Policy, d.Address)
		if e == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		return e
	})
	return d, err
}
func (s *Server) nodeDrafts(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT d.config || jsonb_build_object('node_no',n.node_no), m.id IS NOT NULL, coalesce(j.reason,d.failure) FROM node_drafts d JOIN node_numbers n ON n.line_id=(d.config->>'line') LEFT JOIN machines m ON m.id=d.host LEFT JOIN route_jobs j ON j.id=d.job WHERE j.state IS DISTINCT FROM 'pending' ORDER BY d.host`)
	if e != nil {
		return nil, e
	}
	type entry struct {
		Draft   nodeDraft `json:"draft"`
		Bound   bool      `json:"bound"`
		Failure string    `json:"failure"`
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
}
func (s *Server) removeNodeDraft(q *request) (any, error) {
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		host := q.r.PathValue("id")
		tag, e := tx.Exec(q, "DELETE FROM node_drafts d WHERE host=$1 AND NOT EXISTS(SELECT FROM route_jobs WHERE id=d.job AND state='pending')", host)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		_, e = tx.Exec(q, "DELETE FROM host_enrollments WHERE id=$1 AND scope='host'", host)
		return e
	})
	return api.Result{OK: err == nil}, err
}
func (s *Server) stageNodeDrafts(ctx context.Context) error {
	rows, e := s.DB.Query(ctx, `SELECT d.host FROM node_drafts d JOIN machines m ON m.id=d.host WHERE m.enabled AND m.seen>=now()-interval '30 seconds' AND d.failure='' AND NOT EXISTS(SELECT FROM route_jobs WHERE id=d.job) ORDER BY d.host`)
	if e != nil {
		return e
	}
	hosts, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return e
	}
	for _, host := range hosts {
		e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			q := &request{Context: ctx, installDraft: true}
			if e := lockPlan(q, tx); e != nil {
				return e
			}
			var d nodeDraft
			var job string
			e := tx.QueryRow(ctx, `SELECT d.config,d.job,d.actor FROM node_drafts d JOIN machines m ON m.id=d.host AND m.address=d.config->>'address' WHERE d.host=$1 AND d.failure='' AND NOT EXISTS(SELECT FROM route_jobs WHERE id=d.job) FOR UPDATE OF d`, host).Scan(&d, &job, &q.staff.ID)
			if errors.Is(e, pgx.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
			b, e := planRoute(q, tx, api.RouteInput{Key: job, Mode: "direct", Name: d.Name, Exit: host, Port: d.Port, Rate: int64(d.Rate), Plans: d.Plans, Policy: d.Policy})
			if e != nil {
				var x api.Error
				if !errors.As(e, &x) {
					return e
				}
				if x.Code == "machine_offline" || x.Code == "machine_busy" {
					return nil
				}
				_, e = tx.Exec(ctx, "UPDATE node_drafts SET failure=$2 WHERE host=$1", host, x.Code)
				return e
			}
			_, e = stageRoute(q, tx, b)
			return e
		})
		if e != nil {
			return e
		}
	}
	return nil
}
