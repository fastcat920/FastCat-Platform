package control

import (
	"errors"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

func consentLog(q *request, tx pgx.Tx, action, thread string) error {
	_, e := tx.Exec(q, "INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES($1,$2,'member',$3,$4,'ok')", id(), q.account, action, thread)
	return e
}

// Recognize the final line of the existing web and native desk templates.
// Free-form messages, quotes and model output cannot approve an action.
func assistanceTemplate(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	switch lines[len(lines)-1] {
	case "为排查问题，请在会话中授权客服诊断。授权 5 分钟，可随时撤销。",
		"为排查问题，请在会话中授权客服查看诊断。授权 5 分钟，可随时撤销。",
		"To help us troubleshoot, please allow diagnostics in this chat. Access lasts five minutes and you can revoke it at any time.":
		return "diagnose"
	case "为排查问题，请在会话中授权客服刷新线路。授权 5 分钟，可随时撤销。",
		"Please allow one server list refresh on this device within five minutes. You can revoke access at any time.":
		return "refresh"
	}
	return ""
}

// One explicit, read-only self-check. Do not put reports in the model context,
// conversation history, or the human seat's reusable permissions.
func (s *Server) selfCheck(q *request) (any, error) {
	var in struct {
		Thread string `json:"thread"`
		Round  int64  `json:"round"`
	}
	if q.decode(&in) != nil || in.Thread == "" {
		return nil, bad
	}
	if !s.throttle(q.r, "self-check-"+q.account, 10) {
		return nil, api.Error{Code: "retry_later"}
	}
	var result map[string]string
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		t, err := threadFor(q, tx, in.Thread)
		if err != nil {
			return err
		}
		if t.Round != in.Round || !t.Member || (t.State != "ai" && t.State != "new") {
			return conflict
		}
		now := time.Now().Unix()
		report, err := s.serviceReport(q, tx, q.account, now, now+30)
		if err != nil {
			return err
		}
		reply := report.Reply
		switch report.Issue {
		case "no_authorized_line", "disabled_lines", "temporarily_unavailable":
			reply = "请转人工客服核实节点授权和服务状态，无需重新安装客户端。"
		}
		result = map[string]string{"finding": report.Finding, "reply": reply}
		return consentLog(q, tx, "self-check", t.ID)
	})
	return result, err
}

func (s *Server) consent(q *request) (any, error) {
	var in api.Consent
	if q.decode(&in) != nil || (in.Scope != "diagnose" && in.Scope != "refresh") || in.Seconds != 0 && (in.Seconds < 60 || in.Seconds > 300) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if in.Seconds > 0 {
			// Seat changes lock staff before modifying duty. Serialize the grant
			// with those edits and logout before acquiring the thread lock.
			session := "SELECT 1 FROM web_sessions WHERE digest=$1 AND expires>$2 FOR SHARE"
			if q.device != "" {
				session = "SELECT 1 FROM sessions WHERE digest=$1 AND NOT revoked AND expires>$2 FOR SHARE"
			}
			tag, err := tx.Exec(q, session, q.token, time.Now().Unix())
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return forbidden
			}
			if _, err := tx.Exec(q, "SELECT 1 FROM staff WHERE id=$1 FOR SHARE", in.Owner); err != nil {
				return err
			}
		}
		t, e := threadFor(q, tx, in.Thread)
		if e != nil {
			return e
		}
		if in.Round != 0 && t.Round != in.Round {
			return conflict
		}
		if in.Seconds == 0 {
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE thread_id=$1 AND scope=$2", t.ID, in.Scope); e != nil {
				return e
			}
			return consentLog(q, tx, "revoke "+in.Scope, t.ID)
		}
		policy, err := getAssistPolicy(q, tx)
		if err != nil {
			return err
		}
		if !policy.legacyPermitted(in.Scope) || !t.Assigned || t.Closed || t.OwnerID != in.Owner || in.Scope == "refresh" && q.device == "" {
			return forbidden
		}
		var enabled bool
		if e = tx.QueryRow(q, `SELECT EXISTS(SELECT FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id
 WHERE s.id=$1 AND s.enabled AND coalesce(d.seat_enabled,true)
 AND ($2 OR coalesce('diagnose'=ANY(d.capabilities),true)))`, t.OwnerID, s.BootstrapManagerOnly).Scan(&enabled); e != nil {
			return e
		}
		if !enabled {
			return forbidden
		}
		// A retried consent must not replace a pending device command or
		// extend its lifetime. A different device needs explicit revocation.
		now := time.Now().Unix()
		tag, e := tx.Exec(q, `INSERT INTO support_permissions AS p(thread_id,staff_id,scope,expires,session_digest)
   VALUES($1,$2,$3,$4,$5) ON CONFLICT(thread_id,scope) DO UPDATE SET staff_id=excluded.staff_id,
   expires=excluded.expires,session_digest=excluded.session_digest,request_id=NULL,refresh_ack=0
   WHERE p.expires<=$6 OR p.staff_id<>excluded.staff_id`, t.ID, t.OwnerID, in.Scope, now+in.Seconds, q.token, now)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			var same bool
			if e = tx.QueryRow(q, "SELECT session_digest=$3 FROM support_permissions WHERE thread_id=$1 AND scope=$2", t.ID, in.Scope, q.token).Scan(&same); e != nil {
				return e
			}
			if !same {
				return conflict
			}
			return nil
		}
		if in.Scope == "refresh" {
			if _, e = tx.Exec(q, "UPDATE support_permissions SET refresh_ack=0 WHERE thread_id=$1 AND scope='diagnose'", t.ID); e != nil {
				return e
			}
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
    AND p.scope='refresh' AND p.expires>$3 AND p.session_digest=$4 AND NOT t.closed
    AND EXISTS(SELECT FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id
       WHERE s.id=p.staff_id AND s.enabled AND coalesce(d.seat_enabled,true)
         AND ($5 OR coalesce('diagnose'=ANY(d.capabilities),true))) RETURNING t.id`, q.account, v.Code, time.Now().Unix(), q.token, s.BootstrapManagerOnly).Scan(&thread)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		if _, e = tx.Exec(q, "UPDATE support_permissions SET refresh_ack=$3 WHERE thread_id=$1 AND session_digest=$2 AND scope='diagnose' AND expires>$3", thread, q.token, time.Now().Unix()); e != nil {
			return e
		}
		return consentLog(q, tx, "refresh applied", thread)
	})
	return api.Result{OK: true}, e
}

// Consent is live only while the authorizing login remains valid. Hold the
// thread lock while checking the seat and doing the scoped work.
const validPermission = `SELECT p.expires FROM support_permissions p
 WHERE p.thread_id=$1 AND p.staff_id=$2 AND p.scope=$3 AND p.expires>$4 AND (
 EXISTS (SELECT 1 FROM sessions s JOIN devices d ON s.device_id=d.id WHERE s.digest=p.session_digest
 AND d.account_id=$5 AND NOT s.revoked AND NOT d.revoked AND s.expires>$4) OR
 (p.scope='diagnose' AND EXISTS (SELECT 1 FROM web_sessions w WHERE w.digest=p.session_digest AND w.account_id=$5 AND w.expires>$4)))
 FOR UPDATE OF p`

// Older clients send an empty body. New clients bind mutations to the
// round they opened, even if the same seat owns a later round.
func deskActionRound(q *request) (int64, error) {
	var in struct {
		Round int64 `json:"round"`
	}
	if len(q.raw) > 0 && (q.decode(&in) != nil || in.Round < 0) {
		return 0, bad
	}
	return in.Round, nil
}

func (s *Server) operateChat(q *request, op string) (any, error) {
	if q.staff.ID == "bootstrap" {
		return nil, forbidden
	}
	thread := q.r.PathValue("id")
	var round int64
	if op == "claim" || op == "release" || op == "close" {
		var err error
		round, err = deskActionRound(q)
		if err != nil {
			return nil, err
		}
	}
	var result any = api.Result{OK: true}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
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
			// Serialize manual claims with capacity updates and automatic dispatch.
			if _, err := tx.Exec(q, "INSERT INTO notification_duty(staff_id) VALUES($1) ON CONFLICT DO NOTHING", q.staff.ID); err != nil {
				return err
			}
			var capacity int
			if err := tx.QueryRow(q, "SELECT seat_enabled,least(capacity,max_capacity) FROM notification_duty WHERE staff_id=$1 FOR UPDATE", q.staff.ID).Scan(&allowed, &capacity); err != nil {
				return err
			}
			if !allowed {
				return forbidden
			}
			now := time.Now().Unix()
			tag, e := tx.Exec(q, `UPDATE support_threads t SET assigned=$2 WHERE t.id=$3 AND t.latest>0
      AND ($5::bigint=0 OR t.round_no=$5) AND (t.assigned IS NULL OR t.assigned=$2)
      AND `+reachableDeskThread+`
      AND EXISTS (SELECT 1 FROM staff WHERE id=$2 AND enabled)
      AND (t.assigned=$2 OR (SELECT count(*) FROM support_threads t WHERE t.assigned=$2 AND `+liveDeskThread+`)<$4)`, now, q.staff.ID, thread, capacity, round)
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
		if round != 0 && t.Round != round {
			return conflict
		}
		if op == "release" || op == "close" {
			if _, e = tx.Exec(q, "DELETE FROM support_permissions WHERE thread_id=$1", thread); e != nil {
				return e
			}
			_, e = tx.Exec(q, "UPDATE support_threads SET assigned=NULL,closed=$1 WHERE id=$2", op == "close", thread)
			return e
		}
		if !t.Member || !q.seatCan("diagnose") || q.seatDisabled {
			return forbidden
		}
		if len(q.raw) > 0 && q.decode(&struct{}{}) != nil {
			return bad
		}
		var account string
		var until int64
		e = tx.QueryRow(q, "SELECT account_id FROM support_threads t JOIN accounts a ON a.id=t.account_id WHERE t.id=$1 AND NOT a.suspended AND a.closed_at=0", thread).Scan(&account)
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		e = tx.QueryRow(q, validPermission, thread, q.staff.ID, op, now, account).Scan(&until)
		if errors.Is(e, pgx.ErrNoRows) {
			return forbidden
		}
		if e != nil {
			return e
		}
		switch op {
		case "diagnose":
			r, err := s.serviceReport(q, tx, account, now, until)
			if err != nil {
				return err
			}
			e = tx.QueryRow(q, `SELECT CASE WHEN p.refresh_ack>0 THEN '设备已确认刷新' WHEN a.expires<=$2 THEN '刷新授权已过期' WHEN a.request_id IS NOT NULL THEN '等待设备确认' WHEN a.expires IS NOT NULL THEN '已授权刷新' ELSE '当前设备未授权刷新' END FROM support_permissions p LEFT JOIN support_permissions a ON a.thread_id=p.thread_id AND a.staff_id=p.staff_id AND a.session_digest=p.session_digest AND a.scope='refresh' WHERE p.thread_id=$1 AND p.scope='diagnose'`, thread, now).Scan(&r.RefreshState)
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

// Use the same effective entitlement and health checks as the VPN client.
// The network snapshot stays on the server. No addresses, credentials,
// device identifiers or per-node information enter the report.
func (s *Server) serviceReport(q *request, tx pgx.Tx, account string, now, until int64) (api.ServiceReport, error) {
	r := api.ServiceReport{CheckedAt: now, AuthorizedUntil: until}
	var noPlan bool
	err := tx.QueryRow(q, `SELECT a.plan_id='未开通',p.name,a.expires,p.quota+a.bonus_bytes,a.used,
 CASE WHEN a.reset_at>$2 AND a.reset_at<a.expires THEN a.reset_at ELSE 0 END,
 (SELECT count(*) FROM active_devices WHERE account_id=a.id),
 p.device_limit,lines.total,lines.enabled
 FROM accounts a JOIN account_plans p ON p.account_id=a.id
 CROSS JOIN LATERAL (SELECT count(*) AS total,count(*) FILTER (WHERE l.enabled) AS enabled
 FROM authorized_account_lines u JOIN lines l ON l.id=u.line_id WHERE u.account_id=a.id AND l.retired_at IS NULL) lines
 WHERE a.id=$1 AND NOT a.suspended AND a.closed_at=0`, account, now).Scan(&noPlan, &r.Plan, &r.Expires, &r.Quota, &r.Used, &r.ResetAt, &r.Devices, &r.Limit, &r.Lines, &r.Enabled)
	if err != nil {
		return r, err
	}
	if q.seatCan("orders") {
		err = tx.QueryRow(q, `SELECT coalesce((SELECT CASE WHEN status='pending' AND expires<=$2 THEN 'expired' ELSE status END
 FROM orders WHERE account_id=$1 ORDER BY created DESC,id DESC LIMIT 1),'none')`, account, now).Scan(&r.LastOrder)
		if err != nil {
			return r, err
		}
	}
	if noPlan {
		r.Quota, r.Used, r.ResetAt, r.Limit = 0, 0, 0, 0
		r.Issue = "no_plan"
	} else {
		r.Remaining = max(0, r.Quota-r.Used)
		network, err := s.networkSnapshot(q, tx, account, "", now)
		if err != nil {
			return r, err
		}
		r.Issue = network.Unavailable
		r.Available = len(network.Lines)
		// DisplayGroups assigns each individual line to at most one primary group.
		manual := 0
		for _, group := range network.Groups {
			if group.ManualOnly {
				manual += len(group.Primary)
			}
		}
		r.ManualOnly = r.Available > 0 && manual == r.Available
		switch {
		case r.Issue == "no_authorized_line" && r.Lines > 0 && r.Enabled == 0:
			r.Issue = "disabled_lines"
		case r.Issue != "":
		case r.ManualOnly:
			r.Issue = "manual_only"
		case r.Available < r.Enabled:
			r.Issue = "partial"
		case r.Limit > 0 && r.Devices >= r.Limit:
			r.Issue = "device_limit"
		default:
			r.Issue = "ok"
		}
	}
	adviseService(&r)
	if time.Now().Unix() >= until {
		return api.ServiceReport{}, forbidden
	}
	return r, nil
}

// Only reviewed templates may be inserted into a draft. Never paste a raw
// report, model output, internal escalation notes or account data here.
func adviseService(r *api.ServiceReport) {
	switch r.Issue {
	case "no_plan":
		r.Finding = "未开通套餐"
		r.Advice = "核对登录账号与套餐开通情况，已付款但未生效时转管理员核实。"
		r.Reply = "当前账号尚未开通套餐。请先确认登录的是购买套餐时使用的账号。如已付款，请勿重复购买，我会协助核实。"
	case "expired":
		r.Finding = "套餐已到期"
		r.Advice = "核对套餐到期时间，如近期已续费，请先核实生效情况。"
		r.Reply = "当前套餐已到期。请在会员中心查看续费状态，已续费但仍提示到期时请勿重复付款。"
	case "quota_exhausted":
		r.Finding = "本期流量已用完"
		r.Advice = "检查下次重置时间及可用的流量补充方式。"
		r.Reply = "本期流量已用完，请在会员中心查看可用的流量补充方式。"
		if r.ResetAt > 0 {
			r.Reply = "本期流量已用完，请在会员中心查看下次重置时间，或按需补充流量。"
		}
	case "no_authorized_line":
		r.Finding = "没有已授权的节点"
		r.Advice = "请管理员检查会员的独立权限组或套餐权限组与节点的关联。"
		r.Reply = "当前账号暂时没有可使用的节点。我会请管理员核对访问权限，请先保留现有设置。"
	case "disabled_lines":
		r.Finding = "已授权节点均未启用"
		r.Advice = "请管理员核对节点的启用状态及部署情况。"
		r.Reply = "当前套餐下的节点暂时无法使用。我会请管理员核实，您无需重新安装客户端。"
	case "temporarily_unavailable":
		r.Finding = "已启用节点均不可用"
		r.Advice = "请管理员核对入口、落地服务器和节点部署状态。"
		r.Reply = "当前节点暂时不可用。我会请管理员检查服务状态，请稍后刷新节点列表再试。"
	case "manual_only":
		r.Finding = "需要手动选择节点"
		r.Advice = "引导用户从节点分组中选择具体节点后连接。"
		r.Reply = "当前节点需要手动选择。请打开节点列表，展开分组，选中一个具体节点后再连接。"
	case "partial":
		r.Finding = "部分启用节点不可用"
		r.Advice = "先引导用户刷新并切换节点。持续异常时请管理员检查节点。"
		r.Reply = "目前有部分节点暂时不可用，请刷新节点列表后切换到其他节点再试。"
	case "device_limit":
		r.Finding = "设备名额已满，仍有可用节点"
		r.Advice = "设备上限仅影响新增设备。先确认用户是在新设备登录还是在已登录设备连接。"
		r.Reply = "当前设备名额已满。如需登录新设备，请在设备管理中移除不再使用的设备。已登录的设备可尝试刷新节点列表后重新连接。"
	default:
		r.Finding = "套餐有效，有可用节点"
		r.Advice = "面板无法验证用户本地网络。请引导用户刷新节点列表，再分别尝试切换节点和网络。"
		r.Reply = "当前套餐有效，面板显示有可用节点。请先刷新节点列表并重新连接。如仍失败，请告诉我设备系统和错误提示，不要发送密码或验证码。"
	}
}
