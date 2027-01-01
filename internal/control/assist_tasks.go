package control

import (
	"context"
	"errors"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// Queue once when a user consents. Further requests are read-only, rate
// limited, and only available to the same human in the same active grant.
func queueAssistance(q *request, tx pgx.Tx, t api.Thread, grant, key string, now int64) error {
	var scope, principal string
	var existing, busy bool
	err := tx.QueryRow(q, `SELECT scope,principal,
 EXISTS(SELECT FROM assist_tasks WHERE request_id=g.id AND op_key=$4),
 EXISTS(SELECT FROM assist_tasks WHERE request_id=g.id AND (state IN ('queued','running') OR created>$5-15))
 FROM assist_grants g WHERE id=$1 AND thread_id=$2 AND round_no=$3 AND state='granted' AND expires>$5 FOR UPDATE OF g`,
		grant, t.ID, t.Round, key, now).Scan(&scope, &principal, &existing, &busy)
	if errors.Is(err, pgx.ErrNoRows) {
		return forbidden
	}
	if err != nil {
		return err
	}
	if key != "initial" && (scope == "repair" || principal != q.staff.ID || !t.Mine) {
		return forbidden
	}
	if existing {
		return nil
	}
	if busy {
		return conflict
	}
	_, err = tx.Exec(q, `INSERT INTO assist_tasks(id,thread_id,request_id,op_key,created,state) VALUES($1,$2,$3,$4,$5,'queued')`, id(), t.ID, grant, key, now)
	return err
}

func settleAssistance(ctx context.Context, tx pgx.Tx, thread string, now int64) error {
	// A disconnected writer may already have committed locally. Do not infer
	// success or re-issue it, even when the completion receipt never arrived.
	_, err := tx.Exec(ctx, `UPDATE assist_tasks j SET
 state=CASE WHEN g.scope='repair' AND j.state='running' THEN 'unconfirmed'
 WHEN j.state='running' AND j.attempts<2 AND j.created>$2-100 THEN 'queued' ELSE 'timeout' END,
 ticket='',finished=CASE WHEN j.state='running' AND j.attempts<2 AND j.created>$2-100 AND g.scope<>'repair' THEN 0 ELSE $2 END
 FROM assist_grants g WHERE g.id=j.request_id AND ($1='' OR j.thread_id=$1)
 AND ((j.state='running' AND j.lease_end<=$2) OR (j.state='queued' AND j.created<=$2-120))`, thread, now)
	return err
}

func (s *Server) maintainAssistance(ctx context.Context, now int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		p, err := getAssistPolicy(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE assist_grants g SET state=CASE WHEN expires<=$1 THEN 'expired' ELSE 'cancelled' END,changed_by='system'
   WHERE state IN ('pending','later','granted') AND (expires<=$1 OR NOT EXISTS(
    SELECT FROM assist_endpoints e JOIN sessions l ON e.login=l.digest JOIN devices d ON d.id=l.device_id
    WHERE e.target=g.target AND NOT d.revoked AND NOT l.revoked AND l.expires>$1))`, now)
		if err != nil {
			return err
		}
		if err = settleAssistance(ctx, tx, "", now); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE assist_tasks SET related_line=CASE WHEN finished<$1 THEN '' ELSE related_line END, finding=CASE WHEN finished<$1 THEN NULL ELSE finding END, report=CASE WHEN finished<$1 THEN NULL ELSE report-'events' END WHERE report IS NOT NULL AND (finished<$1 OR (finished<$2 AND report ? 'events'))`, now-p.ReportDays*86400, now-p.LogDays*86400); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM assist_grants WHERE created<$1 AND state NOT IN ('pending','later','granted')`, now-p.AuditDays*86400)
		return err
	})
}

func assistTasks(q *request, tx pgx.Tx, t api.Thread, now int64, live bool) ([]api.AssistTask, error) {
	rows, err := tx.Query(q, `SELECT CASE WHEN NOT $5 AND j.finished>=greatest($4-policy.report_days*86400,policy.report_visible_from) THEN j.finding END, CASE WHEN NOT $5 AND j.finished>=greatest($4-policy.report_days*86400,policy.report_visible_from) THEN CASE WHEN j.finished<greatest($4-policy.log_days*86400,policy.log_visible_from) THEN j.report-'events' ELSE j.report END END,j.id,g.id,g.scope,g.operation,j.state,j.created,j.finished,coalesce(e.login=$3,false)
 FROM assist_tasks j JOIN assist_grants g ON g.id=j.request_id LEFT JOIN assist_endpoints e ON e.target=g.target
 CROSS JOIN assist_policy policy WHERE j.thread_id=$1 AND g.round_no=$2 AND (NOT $5 OR e.login=$3) AND g.created>=greatest($4-policy.audit_days*86400,policy.audit_visible_from)
 ORDER BY j.state IN ('queued','running') DESC,j.created DESC,j.id LIMIT (CASE WHEN $5 THEN 12 ELSE 60 END)`, t.ID, t.Round, q.token, now, live)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.AssistTask])
}

func (s *Server) assistTask(q *request) (any, error) {
	var in api.AssistTaskCommand
	if q.decode(&in) != nil || in.Action != "finish" && (in.Report != nil || in.Probe != nil) || in.Round < 1 || len(in.Task) != 48 || q.device == "" {
		return nil, bad
	}
	var out any = api.Result{OK: true}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, err := threadFor(q, tx, in.Thread)
		if err != nil {
			return err
		}
		if !t.Member || t.Round != in.Round || t.Closed {
			return conflict
		}
		now := time.Now().Unix()
		if err = s.expireAssistance(q, tx, t, now); err != nil {
			return err
		}
		var grant, scope, op, state, ticket string
		var expires, end int64
		err = tx.QueryRow(q, `SELECT g.id,g.scope,g.operation,j.state,j.ticket,g.expires,j.lease_end
  FROM assist_grants g JOIN assist_tasks j ON j.request_id=g.id JOIN assist_endpoints e ON e.target=g.target
  JOIN sessions l ON l.digest=e.login JOIN devices d ON d.id=l.device_id
  WHERE j.id=$1 AND g.thread_id=$2 AND g.round_no=$3 AND e.login=$4 AND d.id=$5 AND d.account_id=$6
  AND NOT l.revoked AND l.expires>$7 AND NOT d.revoked AND g.expires>$7 AND g.state='granted'
  FOR UPDATE OF g,j`, in.Task, t.ID, t.Round, q.token, q.device, q.account, now).Scan(&grant, &scope, &op, &state, &ticket, &expires, &end)
		if errors.Is(err, pgx.ErrNoRows) {
			return forbidden
		}
		if err != nil {
			return err
		}
		switch in.Action {
		case "claim":
			if state != "queued" || in.Ticket != "" || in.Result != "" {
				return conflict
			}
			ticket = id()
			end = min(now+45, expires)
			_, err = tx.Exec(q, `UPDATE assist_tasks SET state='running',ticket=$2,lease_end=$3,started=$4,attempts=attempts+1 WHERE id=$1`, in.Task, api.Hash([]byte(ticket)), end, now)
			out = api.AssistTicket{Ticket: ticket, Until: end, Scope: scope, Operation: op}
			return err
		case "check", "finish":
			if state != "running" || end <= now || ticket != api.Hash([]byte(in.Ticket)) {
				return conflict
			}
			if in.Action == "check" {
				if in.Result != "" {
					return bad
				}
				return nil
			}
			if scope == "repair" {
				if assistPurpose(scope, op) == "" || in.Report != nil || (in.Result != "done" && in.Result != "failed" && in.Result != "rolled_back") {
					return bad
				}
			} else if in.Result == "done" {
				if in.Report == nil || !in.Report.Valid(scope) {
					return bad
				}
			} else if in.Result != "failed" || in.Report != nil {
				return bad
			}
			if in.Probe != nil && (scope != "deep" || in.Report == nil || !validAssistProbe(in.Probe) || in.Report.Checks[7].State == "unknown") {
				return bad
			}
			var finding *api.AssistFinding
			var related string
			if in.Report != nil {
				finding, related, err = s.analyzeAssistance(q, tx, t, grant, in.Report, in.Probe, now)
				if err != nil {
					return err
				}
			}
			if _, err = tx.Exec(q, `UPDATE assist_tasks SET state=$2,finished=$3,ticket='',report=$4,finding=$5,related_line=$6 WHERE id=$1`, in.Task, in.Result, now, in.Report, finding, related); err != nil {
				return err
			}
			if scope == "repair" {
				_, err = tx.Exec(q, `UPDATE assist_grants SET state='used',changed_by='device' WHERE id=$1`, grant)
			} else if finding != nil && t.State == "ai" {
				err = nextAIAssistance(q, tx, t, grant, in.Task, scope, in.Report, finding, now)
			}
			return err
		}
		return bad
	})
	return out, err
}
