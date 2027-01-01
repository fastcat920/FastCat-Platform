package control

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed assistance.sql
var assistanceSchema string

// All transitions use the same locked conversation, including AI and the
// device worker. A grant never migrates to a fresh login or a new seat.
func (s *Server) expireAssistance(q *request, tx pgx.Tx, t api.Thread, now int64) error {
	_, err := tx.Exec(q, `UPDATE assist_grants g SET state=CASE WHEN expires<=$2 THEN 'expired' ELSE 'cancelled' END,changed_by='system'
 WHERE thread_id=$1 AND state IN ('pending','later','granted') AND (
 expires<=$2 OR round_no<>$3 OR NOT EXISTS(
  SELECT FROM assist_endpoints e JOIN sessions l ON l.digest=e.login JOIN devices d ON d.id=l.device_id
  JOIN accounts a ON a.id=d.account_id JOIN support_threads t ON t.account_id=a.id
  WHERE e.target=g.target AND t.id=g.thread_id AND NOT t.closed AND NOT l.revoked AND l.expires>$2
  AND NOT d.revoked AND NOT a.suspended AND a.closed_at=0
  AND ((g.actor='ai' AND t.ai_active AND t.assigned IS NULL
    AND EXISTS(SELECT FROM support_ai_agents a JOIN desk_policy p ON p.singleton AND p.revision=g.policy_revision
      WHERE a.id=g.agent_id AND a.enabled AND a.revision=g.agent_revision)) OR
   (g.actor='staff' AND t.assigned=g.principal AND EXISTS(SELECT FROM assist_allowed_staff s WHERE s.id=t.assigned)))))`, t.ID, now, t.Round)
	if err == nil {
		err = settleAssistance(q, tx, t.ID, now)
	}
	return err
}

type assistExecer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func registerAssistance(q *request, tx assistExecer, now int64) error {
	if q.device == "" || q.staff.ID != "" {
		return forbidden
	}
	_, err := tx.Exec(q, `INSERT INTO assist_endpoints(target,login,seen)
 SELECT $1,digest,$3 FROM sessions WHERE digest=$2 AND NOT revoked AND expires>$3 AND device_id=$4
 ON CONFLICT(login) DO UPDATE SET seen=excluded.seen WHERE assist_endpoints.seen<excluded.seen-15`, id(), q.token, now, q.device)
	return err
}

func assistanceDevices(q *request, tx pgx.Tx, t api.Thread, now int64) ([]api.AssistDevice, error) {
	rows, err := tx.Query(q, `SELECT e.target,coalesce(nullif(p.platform,''),nullif(d.platform,''),'App'),e.seen
 FROM assist_endpoints e JOIN sessions l ON e.login=l.digest JOIN devices d ON d.id=l.device_id
 JOIN support_threads t ON t.account_id=d.account_id JOIN accounts a ON a.id=t.account_id
 LEFT JOIN device_profiles p ON p.device_id=d.id AND p.session_digest=l.digest
 WHERE t.id=$1 AND NOT l.revoked AND NOT d.revoked AND NOT a.suspended AND a.closed_at=0 AND l.expires>$2
 ORDER BY seen DESC,e.target LIMIT 50`, t.ID, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.AssistDevice])
}

// Callers may choose only a supported operation. Neither the operator nor
// generated text can provide a URL, command, custom probe, path or payload.
func assistPurpose(scope, op string) string {
	switch scope {
	case "basic":
		if op == "" {
			return "核对套餐、应用和连接状态"
		}
	case "deep":
		if op == "" {
			return "检查连接链路，分享最近的脱敏诊断事件"
		}
	case "repair":
		if op == "reset_selection" {
			return "将本机失效的手动选择恢复为自动选线，下次连接生效"
		}
		if op == "refresh_routes" {
			return "刷新一次线路列表，不会主动断开现有连接"
		}
	}
	return ""
}

func requestAssistance(q *request, tx pgx.Tx, t api.Thread, in api.AssistCommand, now int64) error {
	purpose := assistPurpose(in.Scope, in.Operation)
	if purpose == "" || len(in.Target) != 48 || in.Request != "" || !shortName.MatchString(in.Key) {
		return bad
	}
	actor, principal, name := "staff", q.staff.ID, q.staff.Name
	if principal == "" {
		if t.State != "ai" {
			return forbidden
		}
		actor, principal, name = "ai", "desk/ai", "智能客服"
	} else if !t.Mine || t.Closed || !q.seatCan("diagnose") || q.seatDisabled {
		return forbidden
	}
	policy, err := getAssistPolicy(q, tx)
	if err != nil {
		return err
	}
	if !policy.permits(actor, in.Scope) {
		return forbidden
	}
	var same bool
	err = tx.QueryRow(q, `SELECT target=$5 AND scope=$6 AND operation=$7 FROM assist_grants
 WHERE thread_id=$1 AND round_no=$2 AND principal=$3 AND op_key=$4`, t.ID, t.Round, principal, in.Key, in.Target, in.Scope, in.Operation).Scan(&same)
	if err == nil {
		if !same {
			return conflict
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	devices, err := assistanceDevices(q, tx, t, now)
	if err != nil {
		return err
	}
	valid := false
	for _, d := range devices {
		if d.Target == in.Target {
			valid = true
		}
	}
	if !valid {
		return forbidden
	}
	// No repeated prompt after refusal, no stack of dialogs per device.
	var blocked bool
	if err = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM assist_grants WHERE thread_id=$1 AND target=$2 AND round_no=$3 AND
 (state IN ('pending','later') OR scope=$4 AND (state='granted' OR state='declined' AND created>$5)))`, t.ID, in.Target, t.Round, in.Scope, now-300).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return conflict
	}
	key := id()
	_, err = tx.Exec(q, `INSERT INTO assist_grants(id,thread_id,round_no,target,principal,actor,name,scope,operation,op_key,created,expires,state,changed_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'pending',$5)`, key, t.ID, t.Round, in.Target, principal, actor, name, in.Scope, in.Operation, in.Key, now, now+300)
	if err != nil {
		return err
	}
	if err = deskSystemText(q, tx, t, "assist-"+key, name+" 请求协助排查问题。请在目标设备（"+in.Target[:6]+"）上确认是否允许"+purpose+"。可拒绝或随时停止。", now); err != nil {
		return err
	}
	return queueAssistReminder(q, tx, key, now)
}

func decideAssistance(q *request, tx pgx.Tx, t api.Thread, in api.AssistCommand, now int64) error {
	if in.Request == "" || in.Key != "" || in.Scope != "" || in.Operation != "" || in.Target != "" {
		return bad
	}
	var state, actor, scope string
	var created, loginEnd int64
	var current bool
	err := tx.QueryRow(q, `SELECT g.state,g.actor,g.scope,g.created,e.login=$4 AND l.device_id=$5,l.expires
 FROM assist_grants g JOIN assist_endpoints e ON e.target=g.target JOIN sessions l ON l.digest=e.login
 WHERE g.thread_id=$1 AND g.round_no=$2 AND g.id=$3 AND NOT l.revoked AND l.expires>$6 FOR UPDATE OF g`,
		t.ID, t.Round, in.Request, q.token, q.device, now).Scan(&state, &actor, &scope, &created, &current, &loginEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return conflict
	}
	if err != nil {
		return err
	}
	var next string
	var end int64
	by := q.account
	if q.staff.ID != "" {
		if in.Action != "cancel" || !t.Mine {
			return forbidden
		}
		next, by = "cancelled", q.staff.ID
	} else {
		if !current && in.Action != "revoke" {
			return forbidden
		}
		switch in.Action {
		case "allow":
			if now < created+3 {
				return conflict
			}
			next, end = "granted", min(loginEnd, now+900)
			if actor == "ai" && scope == "basic" {
				end = min(loginEnd, now+1800)
			}
			if scope == "repair" {
				end = min(loginEnd, now+120)
			}
		case "decline":
			next = "declined"
		case "later":
			next = "later"
		case "revoke":
			next = "revoked"
		default:
			return bad
		}
	}
	if state == next {
		return nil
	}
	if state != "pending" && state != "later" && !(state == "granted" && (next == "revoked" || next == "cancelled")) {
		return conflict
	}
	_, err = tx.Exec(q, `UPDATE assist_grants SET state=$2,changed_by=$3,expires=CASE WHEN $4::bigint>0 THEN $4 ELSE expires END WHERE id=$1`, in.Request, next, by, end)
	if err == nil && next == "granted" {
		err = queueAssistance(q, tx, t, in.Request, "initial", now)
	}
	return err
}

func canInspectAssistance(q *request, tx pgx.Tx) (bool, error) {
	if q.staff.ID == "" || q.staff.ID == "bootstrap" || q.seatDisabled || !q.seatCan("diagnose") {
		return false, nil
	}
	var ok bool
	err := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM assist_allowed_staff WHERE id=$1)", q.staff.ID).Scan(&ok)
	return ok, err
}

// A live message page only needs local scheduling and consent metadata.
// Reports, historic events and other logins belong to an explicit inspection.
func assistanceState(q *request, tx pgx.Tx, t api.Thread, now int64, live bool) (api.AssistState, error) {
	out := api.AssistState{Now: now}
	if q.staff.ID != "" {
		p, e := getAssistPolicy(q, tx)
		if e != nil {
			return out, e
		}
		for _, scope := range []string{"basic", "deep", "repair"} {
			if p.permits("staff", scope) {
				out.Scopes = append(out.Scopes, scope)
			}
		}
		var err error
		if out.Devices, err = assistanceDevices(q, tx, t, now); err != nil {
			return out, err
		}
	}
	rows, err := tx.Query(q, `SELECT coalesce((SELECT seq FROM support_messages m WHERE m.thread_id=g.thread_id AND m.actor='desk/system'
 AND m.op_key='assist-'||g.id||'-'||g.round_no::text),0),g.id,g.target,g.actor,g.name,g.scope,g.operation,g.state,g.created,g.expires,coalesce(e.login=$3,false)
 FROM assist_grants g LEFT JOIN assist_endpoints e ON e.target=g.target CROSS JOIN assist_policy p
 WHERE thread_id=$1 AND round_no=$2 AND (NOT $4 OR e.login=$3) AND g.created>=greatest($5-p.audit_days*86400,p.audit_visible_from)
 ORDER BY state IN ('pending','later','granted') DESC,created DESC,id LIMIT (CASE WHEN $4 THEN 12 ELSE 60 END)`, t.ID, t.Round, q.token, live, now)
	if err != nil {
		return out, err
	}
	out.Grants, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.AssistGrant])
	if err != nil {
		return out, err
	}
	if len(out.Grants) == 0 {
		return out, nil
	}
	if !live {
		rows, err = tx.Query(q, `SELECT g.id,e.happened,CASE WHEN e.actor IN ('system','device') THEN e.actor WHEN e.actor=g.principal THEN g.actor ELSE 'member' END,e.event,g.scope,g.operation
 FROM assist_events e JOIN assist_grants g ON g.id=e.request_id CROSS JOIN assist_policy p
 WHERE thread_id=$1 AND round_no=$2 AND g.created>=greatest($3-p.audit_days*86400,p.audit_visible_from) ORDER BY e.seq DESC LIMIT 100`, t.ID, t.Round, now)
		if err != nil {
			return out, err
		}
		out.Events, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.AssistEvent])
		if err != nil {
			return out, err
		}
	}
	out.Tasks, err = assistTasks(q, tx, t, now, live)
	out.Describe()
	if live {
		for i := range out.Tasks {
			out.Tasks[i].Detail = ""
			out.Tasks[i].DetailEN = ""
		}
	}
	return out, err
}

func (s *Server) remoteAssist(q *request) (any, error) {
	var in api.AssistCommand
	if q.decode(&in) != nil || in.Round < 1 || in.Action == "" || in.Version != 0 && (in.Version != 1 || in.Action != "state") {
		return nil, bad
	}
	if q.staff.ID != "" {
		if in.Thread != "" || q.staff.ID == "bootstrap" || q.seatDisabled || !q.seatCan("diagnose") {
			return nil, forbidden
		}
		in.Thread = q.r.PathValue("id")
	}
	var out api.AssistState
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, err := threadFor(q, tx, in.Thread)
		if err != nil {
			return err
		}
		if q.staff.ID != "" {
			mayAssist, err := canInspectAssistance(q, tx)
			if err != nil {
				return err
			}
			if !mayAssist {
				return forbidden
			}
		}
		if !t.Member || t.Round != in.Round || t.Closed && in.Action != "state" {
			return conflict
		}
		now := time.Now().Unix()
		if in.Version == 1 {
			if err = registerAssistance(q, tx, now); err != nil {
				return err
			}
		}
		if err = s.expireAssistance(q, tx, t, now); err != nil {
			return err
		}
		switch in.Action {
		case "state":
		case "run":
			if q.staff.ID == "" || in.Request == "" || !shortName.MatchString(in.Key) || in.Key == "initial" || in.Scope != "" || in.Operation != "" || in.Target != "" {
				return forbidden
			}
			err = queueAssistance(q, tx, t, in.Request, in.Key, now)
		case "request":
			if q.staff.ID == "" {
				return forbidden
			}
			if !s.throttle(q.r, "assist-"+q.staff.ID, 30) {
				return api.Error{Code: "retry_later"}
			}
			err = requestAssistance(q, tx, t, in, now)
		default:
			err = decideAssistance(q, tx, t, in, now)
		}
		if err != nil {
			return err
		}
		out, err = assistanceState(q, tx, t, now, false)
		return err
	})
	return out, err
}
