package control

import (
	"errors"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func consentLog(q *request, tx pgx.Tx, action, thread string) error {
	_, e := tx.Exec(q, "INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES($1,$2,'member',$3,$4,'ok')", id(), q.account, action, thread)
	return e
}

func (s *Server) consent(q *request) (any, error) {
	var in api.Consent
	if q.decode(&in) != nil || (in.Scope != "diagnose" && in.Scope != "refresh") || in.Seconds != 0 && (in.Seconds < 60 || in.Seconds > 900) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, e := threadFor(q, tx, in.Thread)
		if e != nil {
			return e
		}
		if in.Seconds == 0 {
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE thread_id=$1 AND scope=$2", t.ID, in.Scope); e != nil {
				return e
			}
			return consentLog(q, tx, "revoke "+in.Scope, t.ID)
		}
		if !t.Assigned || t.Closed || t.OwnerID != in.Owner || in.Scope == "refresh" && q.device == "" {
			return forbidden
		}
		if _, e = tx.Exec(q, `INSERT INTO support_permissions(thread_id,staff_id,scope,expires,session_digest)
   VALUES($1,$2,$3,$4,$5) ON CONFLICT(thread_id,scope) DO UPDATE SET staff_id=excluded.staff_id,
   expires=excluded.expires,session_digest=excluded.session_digest,request_id=NULL`, t.ID, t.OwnerID, in.Scope, time.Now().Unix()+in.Seconds, q.token); e != nil {
			return e
		}
		return consentLog(q, tx, "allow "+in.Scope, t.ID)
	})
	return api.Result{OK: true}, e
}

func (s *Server) refreshed(q *request) (any, error) {
	var v api.Code
	if q.decode(&v) != nil || len(v.Code) != 48 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var thread string
		e := tx.QueryRow(q, `DELETE FROM support_permissions p USING support_threads t
    WHERE p.thread_id=t.id AND t.account_id=$1 AND t.assigned=p.staff_id AND p.request_id=$2
    AND p.scope='refresh' AND p.expires>$3 AND p.session_digest=$4 RETURNING t.id`, q.account, v.Code, time.Now().Unix(), q.token).Scan(&thread)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		return consentLog(q, tx, "refresh applied", thread)
	})
	return api.Result{OK: true}, e
}

// Consent is live only while the authorizing login remains valid. Hold the
// thread lock while checking the seat and doing the scoped work.
const validPermission = `SELECT p.session_digest FROM support_permissions p
 WHERE p.thread_id=$1 AND p.staff_id=$2 AND p.scope=$3 AND p.expires>$4 AND (
 EXISTS (SELECT 1 FROM sessions s JOIN devices d ON s.device_id=d.id WHERE s.digest=p.session_digest
 AND d.account_id=$5 AND NOT s.revoked AND NOT d.revoked AND s.expires>$4) OR
 EXISTS (SELECT 1 FROM web_sessions w WHERE w.digest=p.session_digest AND w.account_id=$5 AND w.expires>$4))
 FOR UPDATE OF p`

func (s *Server) operateChat(q *request, op string) (any, error) {
	if q.staff.ID == "bootstrap" {
		return nil, forbidden
	}
	thread := q.r.PathValue("id")
	var result any = api.Result{OK: true}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		now := time.Now().Unix()
		if op == "claim" {
			// Use the same lock order as role changes. A stale claim cannot
			// put a conversation back on an employee who just lost access.
			var allowed bool
			if e := tx.QueryRow(q, `SELECT enabled AND (role IN ('manager','support') OR 'support'=ANY(extra_roles))
                  FROM staff WHERE id=$1 FOR SHARE`, q.staff.ID).Scan(&allowed); e != nil {
				return e
			}
			if !allowed {
				return forbidden
			}
			tag, e := tx.Exec(q, `UPDATE support_threads SET assigned=$1 WHERE id=$2 AND NOT closed AND latest>0
      AND (assigned IS NULL OR assigned=$1) AND (account_id IS NOT NULL OR guest_until>$3)
      AND EXISTS (SELECT 1 FROM staff WHERE id=$1 AND enabled)`, q.staff.ID, thread, now)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
			return nil
		}
		t, e := threadFor(q, tx, thread)
		if e != nil {
			return e
		}
		if op == "release" || op == "close" {
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE thread_id=$1", thread); e != nil {
				return e
			}
			_, e = tx.Exec(q, "UPDATE support_threads SET assigned=NULL,closed=$1 WHERE id=$2", op == "close", thread)
			return e
		}
		if !t.Member {
			return forbidden
		}
		var account, digest string
		e = tx.QueryRow(q, "SELECT account_id FROM support_threads t JOIN accounts a ON a.id=t.account_id WHERE t.id=$1 AND NOT a.suspended", thread).Scan(&account)
		if e != nil {
			return e
		}
		e = tx.QueryRow(q, validPermission, thread, q.staff.ID, op, now, account).Scan(&digest)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		switch op {
		case "diagnose":
			var r api.ServiceReport
			e = tx.QueryRow(q, `SELECT p.name,a.expires,(p.quota+a.bonus_bytes),a.used,(SELECT count(*) FROM devices WHERE account_id=a.id AND NOT revoked),
    p.device_limit,(SELECT count(*) FROM authorized_account_lines WHERE account_id=a.id),
    (SELECT count(*) FROM authorized_account_lines u JOIN available_lines l ON l.id=u.line_id WHERE u.account_id=a.id),
    coalesce((SELECT status FROM orders WHERE account_id=a.id ORDER BY created DESC,id LIMIT 1),'none')
    FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1`, account).Scan(&r.Plan, &r.Expires, &r.Quota, &r.Used, &r.Devices, &r.Limit, &r.Lines, &r.Available, &r.LastOrder)
			result = r
			return e
		case "refresh":
			// Fixed command with no caller-controlled destination or script. Retries
			// keep the same request ID until the authorizing device acknowledges it.
			_, e = tx.Exec(q, `UPDATE support_permissions SET request_id=COALESCE(request_id,$1) WHERE thread_id=$2 AND scope='refresh'`, id(), thread)
			return e
		}
		return bad
	})
	return result, e
}
