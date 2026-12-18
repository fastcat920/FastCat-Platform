package control

import (
	"context"
	"errors"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/maintenance"
	"github.com/jackc/pgx/v5"
)

func (s *Server) issueTask(q *request, tx pgx.Tx, info api.MachineInfo, out *api.MachineLease) error {
	var target api.MaintenanceTarget
	var state, batch string
	var prevDone bool
	c := api.AgentCommand{Host: q.agent}
	e := tx.QueryRow(q, `SELECT t.id,t.seq,b.action,t.target,t.state,t.batch,coalesce(floor(extract(epoch FROM t.started))::bigint,0),
 NOT EXISTS(SELECT 1 FROM maintenance_tasks x WHERE x.batch=t.batch AND x.seq<t.seq AND x.state!='succeeded')
 FROM maintenance_tasks t JOIN maintenance_batches b ON b.id=t.batch
 WHERE t.host_id=$1 AND t.state IN ('queued','running') FOR UPDATE OF t`, q.agent).Scan(&c.ID, &c.Seq, &c.Action, &target, &state, &batch, &c.Issued, &prevDone)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if !prevDone {
		return nil
	}
	finish := func(next, reason string) error {
		if _, e := tx.Exec(q, "UPDATE maintenance_tasks SET state=$2,reason=$3,finished=now() WHERE id=$1", c.ID, next, reason); e != nil {
			return e
		}
		if next == "failed" {
			_, e := tx.Exec(q, `UPDATE maintenance_tasks SET state='cancelled',reason='previous_failed',finished=now() WHERE batch=$1 AND state='queued'`, batch)
			return e
		}
		return nil
	}
	receipt := info.Receipt
	if receipt == nil {
		return nil
	}
	if receipt.Seq == c.Seq && receipt.ID == c.ID && state == "running" {
		if receipt.State == "failed" {
			return finish("failed", receipt.Reason)
		}
		if receipt.State != "succeeded" {
			return nil
		}
		if receipt.Current != target.To || info.Build != target.To {
			return finish("failed", "version_changed")
		}
		// A restart can leave a healthy sample from the old process between
		// dispatch and shutdown. Wait for each child to report after the
		// first successful receipt, using only the database clock.
		if c.Action != "check" {
			var ok bool
			if e = tx.QueryRow(q, `WITH receipt AS (
  UPDATE maintenance_tasks SET acknowledged=coalesce(acknowledged,clock_timestamp())
  WHERE id=$2 RETURNING acknowledged
 )
 SELECT NOT EXISTS(SELECT 1 FROM machine_services m JOIN agents a ON m.agent_id=a.id LEFT JOIN agent_status s ON s.agent_id=a.id
   WHERE m.host_id=$1 AND m.enabled AND (NOT a.enabled OR s.seen IS NULL OR s.seen<=r.acknowledged
   OR s.seen<now()-interval '30 seconds' OR NOT s.healthy OR s.desired<1 OR s.desired<>s.applied)) FROM receipt r`, q.agent, c.ID).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				if time.Now().Unix() > c.Issued+300 {
					return finish("failed", "health")
				}
				return nil
			}
		}
		return finish("succeeded", "")
	}
	if c.Seq <= receipt.Seq {
		return finish("failed", "sequence")
	}
	if target.From != info.Build || receipt.Current != info.Build {
		if state == "running" {
			return nil
		}
		return finish("failed", "version_changed")
	}
	if state == "queued" {
		if e = tx.QueryRow(q, `UPDATE maintenance_tasks SET state='running',started=now() WHERE id=$1 RETURNING floor(extract(epoch from started))::bigint`, c.ID).Scan(&c.Issued); e != nil {
			return e
		}
	}
	c.From, c.To, c.SHA = target.From, target.To, target.SHA
	c.Expires = c.Issued + 120
	if c.Expires <= time.Now().Unix() {
		return finish("failed", "expired")
	}
	signed := maintenance.Sign(s.Key, c)
	out.Command = &signed
	return nil
}

func (s *Server) expireTasks(ctx context.Context) error {
	_, e := s.DB.Exec(ctx, `WITH expired AS (
 UPDATE maintenance_tasks t SET state='failed',reason='timeout',finished=now()
 WHERE ((t.state='running' AND t.started<now()-interval '6 minutes')
 OR (t.state='queued' AND t.created<now()-interval '60 minutes'
 AND NOT EXISTS(SELECT 1 FROM maintenance_tasks x WHERE x.batch=t.batch AND x.seq<t.seq AND x.state!='succeeded')))
 RETURNING batch)
 UPDATE maintenance_tasks m SET state='cancelled',reason='previous_failed',finished=now() FROM expired
 WHERE m.batch=expired.batch AND m.state='queued' AND EXISTS(SELECT 1 FROM maintenance_tasks p WHERE p.batch=m.batch AND p.seq<m.seq AND p.state!='succeeded')`)
	return e
}
