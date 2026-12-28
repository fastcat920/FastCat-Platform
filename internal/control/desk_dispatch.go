package control

import (
	"context"
	"errors"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func (s *Server) deskDispatchRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/support/targets", s.wrap(s.deskTargets, "admin"))
	m.HandleFunc("POST /v1/admin/support/{id}/transfer", s.wrap(s.deskTransfer, "admin"))
}

// All dispatch queries use $1 as the server timestamp. An expired subscription
// may still contact support, but closed accounts and expired guests cannot.
const reachableDeskThread = `NOT t.closed AND (
 (t.account_id IS NULL AND t.guest_until>$1) OR EXISTS (
 SELECT FROM accounts a WHERE a.id=t.account_id AND NOT a.suspended AND a.closed_at=0))`

// Manual claims may take over AI. Automatic routing must leave it alone.
const liveDeskThread = `NOT t.ai_active AND ` + reachableDeskThread

func (s *Server) deskTargets(q *request) (any, error) {
	if !q.seatCan("transfer") {
		return nil, forbidden
	}
	// A direct handoff can go to someone who handles chats manually.
	return projection(q, s.DB, `SELECT s.id,s.name,c.active,
 least(coalesce(d.capacity,5),coalesce(d.max_capacity,50)) AS capacity,notification_foreground(s.id,$1) AS foreground
 FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id
 CROSS JOIN LATERAL (SELECT count(*) AS active FROM support_threads t
 WHERE t.assigned=s.id AND `+liveDeskThread+`) c
 WHERE notification_on_duty(s.id,$1) AND c.active<least(coalesce(d.capacity,5),coalesce(d.max_capacity,50))
 ORDER BY foreground DESC,c.active,s.name,s.id`, time.Now().Unix())
}

func (s *Server) deskTransfer(q *request) (any, error) {
	var v struct {
		Target string `json:"target"`
		Owner  string `json:"owner"`
		Round  int64  `json:"round"`
	}
	thread := q.r.PathValue("id")
	if q.decode(&v) != nil || v.Round < 0 || !shortName.MatchString(thread) || !shortName.MatchString(v.Target) || !shortName.MatchString(v.Owner) || v.Owner == v.Target {
		return nil, bad
	}
	if !q.seatCan("transfer") || (v.Owner != q.staff.ID && !q.supervisor && !q.staff.HasRole("manager")) {
		return nil, forbidden
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Match the lock order for manual claims. A new seat can be on duty
		// via heartbeat before its first explicit shift configuration.
		var enabled bool
		err := tx.QueryRow(q, "SELECT enabled FROM staff WHERE id=$1 FOR SHARE", v.Target).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !enabled) {
			return conflict
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(q, "INSERT INTO notification_duty(staff_id) VALUES($1) ON CONFLICT DO NOTHING", v.Target); err != nil {
			return err
		}
		if _, err = tx.Exec(q, "SELECT 1 FROM notification_duty WHERE staff_id=$1 FOR UPDATE", v.Target); err != nil {
			return err
		}
		ok, err := moveDeskThread(q, tx, thread, v.Owner, v.Target, time.Now().Unix(), v.Round)
		if err != nil {
			return err
		}
		if !ok {
			return conflict
		}
		return auditChanges(q, tx, thread, "转交会话", auditChange{"接待坐席", v.Owner, v.Target})
	})
	return api.Result{OK: true}, err
}

// The target duty row is already locked. Recount in a separate statement
// after obtaining that lock, including any claim committed while we waited.
func moveDeskThread(ctx context.Context, tx pgx.Tx, thread, owner, target string, now, round int64) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE support_threads t SET assigned=$4
 WHERE t.id=$2 AND coalesce(t.assigned,'')=$3 AND ($5::bigint=0 OR t.round_no=$5) AND `+liveDeskThread+`
 AND notification_on_duty($4,$1)
 AND (SELECT count(*) FROM support_threads t WHERE t.assigned=$4 AND `+liveDeskThread+`)
     <(SELECT least(d.capacity,d.max_capacity) FROM notification_duty d WHERE d.staff_id=$4)`, now, thread, owner, target, round)
	if err != nil || tag.RowsAffected() != 1 {
		return false, err
	}
	// The assignment trigger invalidates old grants and emits the new seat's
	// notification atomically. No chat transcript enters the audit.
	_, err = tx.Exec(ctx, "UPDATE notification_duty SET last_assigned=$2 WHERE staff_id=$1", target, time.Now().UnixMicro())
	return true, err
}

func dispatchDeskThread(ctx context.Context, tx pgx.Tx, thread, owner, reason string, now int64) (string, error) {
	// During the interval before the next queue scan, a new arrival must not
	// take the last slot from an older chat eligible for the same agent.
	var seat string
	err := tx.QueryRow(ctx, `SELECT d.staff_id FROM notification_duty d
 JOIN support_threads t ON t.id=$2 JOIN notification_waiting w ON w.thread_id=t.id
 CROSS JOIN LATERAL (SELECT count(*) AS n FROM support_threads t WHERE t.assigned=d.staff_id AND `+liveDeskThread+`) c
 WHERE w.waiting_since<=$1 AND `+liveDeskThread+` AND coalesce(t.assigned,'')=$3
 AND d.staff_id<>$3 AND (d.staff_id<>t.last_seat OR t.moved_at<=$1::bigint-60)
 AND d.auto_assign AND notification_on_duty(d.staff_id,$1) AND c.n<least(d.capacity,d.max_capacity)
 AND ($3<>'' OR NOT EXISTS (
 SELECT FROM notification_waiting older JOIN support_threads t ON t.id=older.thread_id
 WHERE t.assigned IS NULL AND (older.waiting_since,older.first_seq)<(w.waiting_since,w.first_seq)
 AND `+liveDeskThread+` AND (t.last_seat<>d.staff_id OR t.moved_at<=$1::bigint-60)))
 ORDER BY CASE WHEN $3='' AND d.staff_id=(SELECT r.seat FROM support_rounds r
 WHERE r.thread_id=t.id AND r.round_no<t.round_no AND r.seat<>'' ORDER BY r.round_no DESC LIMIT 1) THEN 0 ELSE 1 END,
 c.n,d.last_assigned,d.staff_id LIMIT 1 FOR UPDATE OF d SKIP LOCKED`, now, thread, owner).Scan(&seat)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	ok, err := moveDeskThread(ctx, tx, thread, owner, seat, now, 0)
	if err != nil || !ok {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events(id,actor,role,action,target,outcome,reason,changes)
 VALUES($1,'system','system','desk.dispatch',$2,'ok',$3,$4)`, id(), thread, reason, []auditChange{{"接待坐席", owner, seat}})
	return seat, err
}

func (s *Server) dispatchDeskQueue(ctx context.Context, now int64, policy deskPolicy) error {
	if !policy.AutoAssign {
		return nil
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// The original first message is the escalation clock. A replacement
		// agent gets a fresh response window. Never release the current owner
		// unless a replacement is available, even if the deadline was missed.
		rows, err := tx.Query(ctx, `WITH free AS MATERIALIZED (
 SELECT d.staff_id FROM notification_duty d WHERE notification_available(d.staff_id,$1))
 SELECT t.id,coalesce(t.assigned,''),CASE WHEN t.assigned IS NULL THEN '排队补派'
 WHEN NOT notification_servicing(t.assigned,$1) THEN '离线转派' ELSE '超时转派' END
 FROM notification_waiting w JOIN support_threads t ON t.id=w.thread_id
 WHERE w.waiting_since<=$1 AND `+liveDeskThread+`
 AND (t.assigned IS NULL OR greatest(w.waiting_since,t.moved_at)<=$1::bigint-
 CASE WHEN notification_servicing(t.assigned,$1) THEN $2::bigint ELSE $3::bigint END)
 AND EXISTS(SELECT FROM free f WHERE f.staff_id IS DISTINCT FROM t.assigned
 AND (f.staff_id<>t.last_seat OR t.moved_at<=$1::bigint-60))
 ORDER BY w.waiting_since,w.first_seq LIMIT 100 FOR UPDATE OF t SKIP LOCKED`, now, policy.FirstResponseSeconds, policy.OfflineSeconds)
		if err != nil {
			return err
		}
		type task struct{ thread, owner, reason string }
		batch, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (task, error) {
			var t task
			err := r.Scan(&t.thread, &t.owner, &t.reason)
			return t, err
		})
		if err != nil {
			return err
		}
		for _, item := range batch {
			if _, err = dispatchDeskThread(ctx, tx, item.thread, item.owner, item.reason, now); err != nil {
				return err
			}
		}
		return nil
	})
}
