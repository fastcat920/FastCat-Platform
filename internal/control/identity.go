package control

import (
	"context"
	_ "embed"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/media"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"time"
)

//go:embed identity.sql
var identitySchema string

func (s *Server) identityRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/members/{id}/adjust", s.wrap(s.adjustAccount, "admin"))
	m.HandleFunc("GET /v1/admin/members/{id}/traffic", s.wrap(s.memberTraffic, "admin"))
	m.HandleFunc("POST /v1/admin/members/{id}/rights", s.wrap(s.memberRights, "admin"))
	m.HandleFunc("POST /v1/admin/cloud-references", s.wrap(s.cloudReferences, "admin"))
	m.HandleFunc("GET /v1/admin/cloud-hosts", s.wrap(s.listCloudHosts, "admin"))
	m.HandleFunc("POST /v1/admin/cloud-hosts/{id}", s.wrap(s.linkCloudHost, "admin"))
	m.HandleFunc("POST /v1/admin/network/preview", s.wrap(s.previewDelivery, "admin"))
	m.HandleFunc("GET /v1/admin/members/{id}/entitlements", s.wrap(s.entitlements, "admin"))
	m.HandleFunc("GET /v1/admin/orders/{id}/history", s.wrap(s.orderHistory, "admin"))
	m.HandleFunc("GET /v1/admin/members/{id}/activity", s.wrap(s.memberActivity, "admin"))
	m.HandleFunc("GET /v1/admin/operational-counts", s.wrap(s.operationalCounts, "admin"))
	m.HandleFunc("POST /v1/admin/members/search", s.wrap(s.members, "admin"))
	m.HandleFunc("POST /v1/admin/members/{id}/manage", s.wrap(s.manageMember, "admin"))
	m.HandleFunc("POST /v1/auth/recover/code", s.wrap(s.requestChallenge, "login"))
	m.HandleFunc("POST /v1/auth/recover", s.wrap(s.completeChallenge, "login"))
	m.HandleFunc("POST /v1/account/email/code", s.wrap(s.requestChallenge, "user"))
	m.HandleFunc("POST /v1/account/email", s.wrap(s.completeChallenge, "user"))
	m.HandleFunc("POST /v1/account/avatar", s.wrap(s.changeAvatar, "user"))
	m.HandleFunc("POST /v1/account/close", s.wrap(s.closeAccount, "user"))
}

func (s *Server) members(q *request) (any, error) {
	var v struct {
		api.MemberFilter
		Conditions []filterCondition
	}
	if q.decode(&v) != nil || len(v.Query) > 254 || len(v.Plan) > 128 || v.Since < 0 || v.Before < 0 || v.Before > 0 && v.Since >= v.Before || v.From < 0 || v.Until < 0 || v.Until > 0 && v.From >= v.Until || (v.After != "" && !shortName.MatchString(v.After)) {
		return nil, bad
	}
	switch v.Identity {
	case "", "admin", "staff", "user":
	default:
		return nil, bad
	}
	switch v.State {
	case "", "active", "no_plan", "expired", "quota_exhausted", "suspended", "closed":
	default:
		return nil, bad
	}
	clause, args, err := filterSQL(memberFilterFields, v.Conditions, []any{v.After, strings.ToLower(strings.TrimSpace(v.Query)), v.State, time.Now().Unix(), v.Plan, v.From, v.Until, v.Since, v.Before, v.Open, v.Identity})
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(q, `SELECT EXISTS(SELECT FROM staff WHERE account_id=a.id AND enabled AND pending_review),a.member_no,EXISTS(SELECT FROM staff WHERE account_id=a.id AND enabled AND role='manager'),EXISTS(SELECT FROM staff WHERE account_id=a.id AND enabled AND employee),coalesce((SELECT g.name FROM access_groups g JOIN account_access u ON u.group_id=g.id WHERE u.account_id=a.id),''),a.used,(p.quota+a.bonus_bytes),p.device_limit,p.name,a.id,a.email,a.plan_id,a.expires,a.suspended,a.closed_at>0,a.management_revision,
 (SELECT count(*) FROM devices d WHERE d.account_id=a.id AND NOT d.revoked)
 FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE ($11::text='' OR ($11='user' AND NOT EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled)) OR EXISTS(SELECT FROM staff s WHERE s.account_id=a.id AND s.enabled AND (($11='admin' AND s.role='manager') OR ($11='staff' AND s.employee)))) AND (NOT $10::boolean OR a.closed_at=0) AND a.registered_at >= $8 AND ($9::bigint=0 OR a.registered_at<$9) AND ($5='' OR a.plan_id=$5) AND a.expires>=$6 AND ($7::bigint=0 OR a.expires<$7) AND ($1::text='' OR a.member_no < (SELECT member_no FROM accounts WHERE id=$1)) AND (strpos(a.email,$2)>0 OR a.id=$2 OR a.member_no::text=$2) AND
 ($3='' OR `+memberStateSQL+`=$3)
`+clause+` ORDER BY a.member_no DESC LIMIT 31`, args...)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[api.MemberInfo])
	if err != nil {
		return nil, err
	}
	page := api.MemberPage{Members: items}
	if len(items) > 30 {
		page.Members = items[:30]
		page.Next = items[29].ID
	}
	return page, nil
}

// The account row must be locked before revoking credentials. A release of
// device slots is separate from invalidating a password or changing email.
func invalidateIdentity(ctx context.Context, tx pgx.Tx, uid string, release bool) error {
	for _, sql := range []string{
		"DELETE FROM web_sessions WHERE account_id=$1",
		"DELETE FROM identity_challenges WHERE account_id=$1",
		"DELETE FROM support_permissions WHERE thread_id IN (SELECT id FROM support_threads WHERE account_id=$1)",
		"DELETE FROM qr_sessions WHERE approver IN (SELECT s.digest FROM sessions s JOIN devices d ON d.id=s.device_id WHERE d.account_id=$1)",
		"UPDATE sessions SET revoked=true WHERE NOT revoked AND device_id IN (SELECT id FROM devices WHERE account_id=$1)",
	} {
		if _, e := tx.Exec(ctx, sql, uid); e != nil {
			return e
		}
	}
	if release {
		_, e := tx.Exec(ctx, "UPDATE devices SET revoked=true WHERE account_id=$1 AND NOT revoked", uid)
		return e
	}
	return nil
}
func (s *Server) manageMember(q *request) (any, error) {
	var v api.MemberAction
	uid := q.r.PathValue("id")
	if q.decode(&v) != nil || v.Revision < 1 || !shortName.MatchString(uid) {
		return nil, bad
	}
	v.Reason = strings.TrimSpace(v.Reason)
	if v.Reason == "" || len(v.Reason) > 360 || strings.ContainsAny(v.Reason, "\r\n\t") || (v.Action != "suspend" && v.Action != "restore" && v.Action != "signout" && v.Action != "revoke") || (v.Action == "revoke" && !shortName.MatchString(v.Device)) || (v.Action != "revoke" && v.Device != "") {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, `UPDATE accounts SET suspended=($2='suspend'),management_revision=management_revision+1
 WHERE id=$1 AND closed_at=0 AND NOT EXISTS(SELECT FROM staff WHERE account_id=$1 AND enabled) AND management_revision=$3 AND suspended=($2='restore')`, uid, v.Action, v.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		if v.Action == "revoke" {
			if e = revokeRegistration(q, tx, uid, v.Device); e != nil {
				return e
			}
			v.Action += " " + v.Device
		} else if v.Action != "restore" {
			if e = invalidateIdentity(q, tx, uid, true); e != nil {
				return e
			}
		}
		tag, e = tx.Exec(q, "UPDATE audit_events SET reason=$1 WHERE id=$2 AND outcome='started'", v.Action+" · "+v.Reason, q.auditID)
		if e == nil && tag.RowsAffected() != 1 {
			return conflict
		}
		return e
	})
	return api.Result{OK: true}, err
}
func (s *Server) changeAvatar(q *request) (any, error) {
	var v api.Avatar
	if q.decode(&v) != nil || v.Image == nil {
		return nil, bad
	}
	var data []byte
	if len(v.Image) > 0 {
		var err error
		data, err = media.Avatar(v.Image)
		if err != nil {
			return nil, err
		}
	}
	tag, err := s.DB.Exec(q, "UPDATE accounts SET avatar=$1 WHERE id=$2 AND NOT suspended", data, q.account)
	if err == nil && tag.RowsAffected() != 1 {
		return nil, forbidden
	}
	return api.Result{OK: true}, err
}
func (s *Server) closeAccount(q *request) (any, error) {
	var v api.CloseAccount
	if q.decode(&v) != nil || !v.Confirm || len(v.Password) > 72 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var hash []byte
		var money bool
		if e := tx.QueryRow(q, "SELECT secret,balance>0 OR commission>0 FROM accounts WHERE id=$1 AND NOT suspended FOR UPDATE", q.account).Scan(&hash, &money); e != nil {
			return e
		}
		if bcrypt.CompareHashAndPassword(hash, []byte(v.Password)) != nil {
			return api.Error{Code: "wrong_password"}
		}
		return closeLockedAccount(q, tx, money)

	})
	return api.Result{OK: true}, err
}

// These endpoints intentionally omit session digests, keys, message content,
// contact details, payment links and delivery addresses.
func (s *Server) memberActivity(q *request) (any, error) {
	uid := q.r.PathValue("id")
	now := time.Now().Unix()
	var v api.MemberActivity
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if e := tx.QueryRow(q, `SELECT p.device_limit,(SELECT count(*) FROM web_sessions w WHERE w.account_id=a.id AND w.expires>$2),a.used,(p.quota+a.bonus_bytes)
 FROM accounts a JOIN plans p ON p.id=a.plan_id WHERE a.id=$1 AND a.closed_at=0`, uid, now).Scan(&v.Limit, &v.Web, &v.Usage, &v.Quota); e != nil {
			return e
		}
		rows, e := tx.Query(q, `SELECT d.id,d.name,coalesce(max(s.expires) filter(where not s.revoked AND s.expires>$2),0) AS until,d.revoked,d.platform,d.last_seen
 FROM devices d LEFT JOIN sessions s ON s.device_id=d.id WHERE d.account_id=$1
 GROUP BY d.id ORDER BY d.revoked,until DESC,d.id LIMIT 220`, uid, now)
		if e != nil {
			return e
		}
		if v.Devices, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Registration]); e != nil {
			return e
		}
		rows, e = tx.Query(q, `SELECT coalesce(quote->>'kind',CASE WHEN quote->>'action'='purchase' THEN 'legacy' ELSE quote->>'action' END),
 (quote->>'final')::bigint,coalesce(order_no,id),id,created,(quote->>'payable')::bigint,status FROM orders
 WHERE account_id=$1 ORDER BY created DESC,id LIMIT 12`, uid)
		if e != nil {
			return e
		}
		v.Orders, e = pgx.CollectRows(rows, pgx.RowToStructByPos[api.RecentOrder])
		return e
	})
	return v, err
}
func (s *Server) operationalCounts(q *request) (any, error) {
	var v api.OperationalCounts
	e := s.DB.QueryRow(q, `SELECT
 (SELECT count(distinct t.device_id) FROM sessions t JOIN devices d ON d.id=t.device_id JOIN accounts a ON a.id=d.account_id
  WHERE NOT t.revoked AND t.expires>$1 AND NOT d.revoked AND NOT a.suspended),
 (SELECT count(*) FROM grants g JOIN sessions t ON t.digest=g.session_digest JOIN devices d ON d.id=t.device_id
  JOIN accounts a ON a.id=d.account_id JOIN lines l ON l.id=g.line_id JOIN plans p ON a.plan_id=p.id JOIN authorized_account_lines pl ON pl.line_id=l.id AND pl.account_id=a.id
  WHERE g.expires>$1 AND g.period=a.period AND t.expires>$1 AND NOT t.revoked AND NOT d.revoked AND l.enabled AND NOT a.suspended AND a.expires>$1 AND a.used<(p.quota+a.bonus_bytes)),
 (SELECT count(*) FROM available_lines),(SELECT count(*) FROM lines WHERE enabled),
 coalesce(sum(up+down),0),coalesce(sum(coalesce(billed,up+down)),0),
 (SELECT count(*) FROM operational_hosts),
 (SELECT count(*) FROM operational_hosts WHERE seen IS NULL OR seen<now()-interval '30 seconds' OR NOT healthy)
 FROM usage_batches WHERE received_at>=now()-interval '24 hours'`, time.Now().Unix()).Scan(&v.ActiveSessions, &v.ActiveGrants, &v.Available, &v.Enabled, &v.Traffic, &v.Metered, &v.Hosts, &v.Unhealthy)
	return v, e
}

func closeLockedAccount(q *request, tx pgx.Tx, money bool) error {
	var privileged bool
	if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM staff WHERE account_id=$1 AND enabled)", q.account).Scan(&privileged); e != nil {
		return e
	}
	if privileged {
		return forbidden
	}
	var pending bool
	if e := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND status='pending') OR
 EXISTS(SELECT 1 FROM withdrawals WHERE account_id=$1 AND status='requested') OR
 EXISTS(SELECT FROM referral_rewards WHERE (buyer=$1 OR payee=$1) AND settled=0 AND NOT cancelled) OR
 EXISTS(SELECT FROM accounts WHERE id=$1 AND commission_debt>0) OR
 EXISTS(SELECT FROM gift_batch_cards WHERE owner=$1 AND activated_at=0) OR
 EXISTS(SELECT 1 FROM refunds r JOIN orders o ON o.id=r.order_id WHERE o.account_id=$1 AND r.state='review')`, q.account).Scan(&pending); e != nil {
		return e
	}
	if money || pending {
		return api.Error{Code: "unsettled"}
	}
	if e := invalidateIdentity(q, tx, q.account, true); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "DELETE FROM member_messages WHERE account_id=$1", q.account); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "DELETE FROM account_access WHERE account_id=$1", q.account); e != nil {
		return e
	}
	if _, e := tx.Exec(q, `UPDATE accounts SET email=$2,secret=$3,invite_code=DEFAULT,closed_at=$4,suspended=true,avatar=NULL,
 referral_bp=0,management_revision=management_revision+1 WHERE id=$1`, q.account, "closed-"+id()+"@account.invalid", []byte(id()), time.Now().Unix()); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "UPDATE devices SET name='-',platform='',last_seen=0,public_key=''::bytea WHERE account_id=$1", q.account); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "SELECT id FROM support_threads WHERE account_id=$1 FOR UPDATE", q.account); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "UPDATE support_tickets SET resolved=$1 WHERE resolved IS NULL AND thread_id IN (SELECT id FROM support_threads WHERE account_id=$2)", time.Now().Unix(), q.account); e != nil {
		return e
	}
	_, e := tx.Exec(q, "UPDATE support_threads SET closed=true,assigned=NULL WHERE account_id=$1", q.account)
	return e
}
