package control

import (
	"context"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
	"time"
)

type accessGroup struct {
	ID       string   `json:"id"`
	Number   int64    `json:"number"`
	Name     string   `json:"name"`
	Revision int64    `json:"revision"`
	Plans    []string `json:"plans"`
	Users    int64    `json:"users"`
	Lines    []string `json:"lines"`
}

func (s *Server) accessGroups(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT g.id,g.number,g.name,g.revision,
 ARRAY(SELECT plan_id FROM access_plans WHERE group_id=g.id ORDER BY plan_id),
 (SELECT count(*) FROM account_access WHERE group_id=g.id),ARRAY(SELECT line_id FROM access_lines WHERE group_id=g.id ORDER BY line_id)
 FROM access_groups g ORDER BY g.number`)
	if e != nil {
		return nil, e
	}
	groups, e := pgx.CollectRows(rows, pgx.RowToStructByPos[accessGroup])
	if e != nil {
		return nil, e
	}
	rows, e = s.DB.Query(q, `SELECT id,name FROM lines WHERE retired_at IS NULL AND NOT EXISTS(SELECT FROM route_jobs WHERE line_id=lines.id AND reason='archived') ORDER BY name,id`)
	if e != nil {
		return nil, e
	}
	lines, e := pgx.CollectRows(rows, pgx.RowToStructByPos[api.PlanName])
	if e != nil {
		return nil, e
	}
	type oldLine struct {
		Group  string `json:"group"`
		Source string `json:"source"`
		ID     int64  `json:"id"`
		Name   string `json:"name"`
	}
	rows, e = s.DB.Query(q, `SELECT g.group_id,n.source,n.legacy_id,n.definition->>'name'
 FROM fcboard_nodes n JOIN fcboard_node_groups g USING(source,legacy_id)
 WHERE n.retired_at=0 ORDER BY n.source,(n.definition->>'rank')::int,n.legacy_id`)
	if e != nil {
		return nil, e
	}
	old, e := pgx.CollectRows(rows, pgx.RowToStructByPos[oldLine])
	return map[string]any{"groups": groups, "lines": lines, "legacy": old}, e
}

func (s *Server) saveAccess(q *request) (any, error) {
	var v struct {
		accessGroup
		Remove bool `json:"remove"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 160 || len(v.Plans)+len(v.Lines) > 2000 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var oldPlans, oldLines []string
		if v.ID == "" {
			if v.Remove || v.Revision != 0 {
				return bad
			}
			if e := tx.QueryRow(q, "INSERT INTO access_groups(name) VALUES($1) RETURNING id", v.Name).Scan(&v.ID); e != nil {
				return e
			}
		} else {
			if e := tx.QueryRow(q, `SELECT ARRAY(SELECT plan_id FROM access_plans WHERE group_id=$1),ARRAY(SELECT line_id FROM access_lines WHERE group_id=$1) FROM access_groups WHERE id=$1 AND revision=$2 FOR UPDATE`, v.ID, v.Revision).Scan(&oldPlans, &oldLines); e != nil {
				return conflict
			}
			if v.Remove {
				var assigned bool
				if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM account_access WHERE group_id=$1) OR EXISTS(SELECT FROM accounts WHERE $1=ANY(held_groups)) OR EXISTS(SELECT FROM fcboard_node_groups WHERE group_id=$1)", v.ID).Scan(&assigned); e != nil {
					return e
				}
				if assigned || len(oldPlans)+len(oldLines) > 0 {
					return conflict
				}
				_, e := tx.Exec(q, "DELETE FROM access_groups WHERE id=$1", v.ID)
				return e
			}
			if _, e := tx.Exec(q, "UPDATE access_groups SET name=$2,revision=revision+1 WHERE id=$1", v.ID, v.Name); e != nil {
				return e
			}
			if v.Plans == nil && v.Lines == nil {
				return nil
			}
			for _, table := range []string{"access_plans", "access_lines"} {
				if _, e := tx.Exec(q, "DELETE FROM "+table+" WHERE group_id=$1", v.ID); e != nil {
					return e
				}
			}
		}
		p, e := tx.Exec(q, "INSERT INTO access_plans SELECT $1,id FROM plans WHERE id=ANY($2::text[]) AND id<>'未开通'", v.ID, v.Plans)
		if e != nil {
			return e
		}
		if p.RowsAffected() != int64(len(v.Plans)) {
			return bad
		}
		l, e := tx.Exec(q, `INSERT INTO access_lines SELECT $1,id FROM lines WHERE id=ANY($2::text[]) AND retired_at IS NULL AND NOT EXISTS(SELECT FROM route_jobs WHERE line_id=lines.id AND reason='archived')`, v.ID, v.Lines)
		if e != nil {
			return e
		}
		if l.RowsAffected() != int64(len(v.Lines)) {
			return bad
		}
		affected := append(oldLines, v.Lines...)
		if _, e = tx.Exec(q, "UPDATE lines SET revision=revision+1 WHERE id=ANY($1::text[])", affected); e != nil {
			return e
		}
		// An imported group with no nodes cannot lose a working binding
		// when its name, plans or first set of nodes is saved.
		if len(oldLines) == 0 {
			return nil
		}
		if e := checkOverrideCoverage(q, tx, v.ID, ""); e != nil {
			return e
		}
		if e = checkUncovered(q, tx, `p.id=ANY($1::text[]) AND `+protectedPlan+` AND NOT EXISTS(SELECT 1`+enabledBinding+`)`, oldPlans); e != nil {
			return e
		}
		_, e = tx.Exec(q, `UPDATE grants g SET expires=$3 FROM sessions s JOIN devices d ON d.id=s.device_id JOIN accounts a ON a.id=d.account_id WHERE g.session_digest=s.digest AND (a.plan_id=ANY($1::text[]) OR $4=ANY(a.held_groups) OR EXISTS(SELECT FROM account_access u WHERE u.account_id=a.id AND u.group_id=$4)) AND g.line_id=ANY($2::text[]) AND g.expires>$3 AND NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=a.id AND b.line_id=g.line_id)`, oldPlans, oldLines, time.Now().Unix(), v.ID)
		return e
	})
	return map[string]string{"id": v.ID}, e
}

func (s *Server) editPlan(q *request) (any, error) {
	var v struct{ Before, After api.Plan }
	if q.decode(&v) != nil {
		return nil, bad
	}
	p := v.After
	b := v.Before
	p.Name = strings.TrimSpace(p.Name)
	if p.ID != b.ID || !shortName.MatchString(p.ID) || p.ID == "未开通" || p.Name == "" || len(p.Name) > 160 || p.Quota <= 0 || p.Devices < 1 || p.Devices > 200 || p.Bandwidth < 0 || p.Bandwidth > 100000 {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `UPDATE plans SET name=$2,device_limit=$3,quota=$4,bandwidth_mbps=$8 WHERE id=$1 AND name=$5 AND device_limit=$6 AND quota=$7 AND bandwidth_mbps=$9`, p.ID, p.Name, p.Devices, p.Quota, b.Name, b.Devices, b.Quota, p.Bandwidth, b.Bandwidth)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return p, e
}

// Use the customer's checkout pipeline, including quote expiry and idempotency.
func (s *Server) assignOrder(q *request) (any, error) {
	var v struct {
		Email    string
		Cart     api.Cart
		Expected string
		Expires  int64
		Key      string
	}
	if q.decode(&v) != nil || email(v.Email) == "" || v.Cart.Action != "purchase" {
		return nil, bad
	}
	copy := *q
	if e := s.DB.QueryRow(q, "SELECT id FROM accounts WHERE email=$1 AND closed_at=0 AND NOT suspended", email(v.Email)).Scan(&copy.account); e != nil {
		return nil, e
	}
	if v.Expected == "" {
		copy.raw, _ = json.Marshal(v.Cart)
		return s.quote(&copy)
	}
	copy.raw, _ = json.Marshal(api.Checkout{Cart: v.Cart, Expected: v.Expected, Expires: v.Expires, Key: v.Key})
	return s.checkout(&copy)
}

func (s *Server) sortRecords(q *request) (any, error) {
	var v struct{ Before, After []string }
	if q.decode(&v) != nil || len(v.After) < 2 || len(v.After) != len(v.Before) {
		return nil, bad
	}
	table, where, order := "plans", "id<>'未开通'", "display_rank,quota,id"
	if q.r.Pattern == "POST /v1/admin/front-pools/sort" {
		table, where, order = "front_pools", "true", "display_rank,name,id"
	} else if q.r.Pattern == "POST /v1/admin/lines/sort" {
		table, where, order = "lines", "retired_at IS NULL AND NOT EXISTS(SELECT FROM route_jobs WHERE line_id=lines.id AND reason='archived')", "display_rank,name,id"
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var ok bool
		if e := tx.QueryRow(q, "SELECT ARRAY(SELECT id FROM "+table+" WHERE "+where+" ORDER BY "+order+")=$1::text[] AND (SELECT count(DISTINCT x) FROM unnest($2::text[]) x) = cardinality($1) AND $2 <@ $1", v.Before, v.After).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		_, e := tx.Exec(q, "UPDATE "+table+" SET display_rank=r.pos::integer FROM unnest($1::text[]) WITH ORDINALITY AS r(key,pos) WHERE id=r.key", v.After)
		return e
	})
	return api.Result{OK: true}, e
}

func (s *Server) batchMembers(q *request) (any, error) {
	var v struct {
		Action, Reason, Group, Subject, Body, BatchKey string
		Limits                                         *memberLimits
		Days                                           int
		Members                                        []struct {
			ID       string
			Revision int64
		}
	}
	if q.decode(&v) != nil || len(v.Members) == 0 || len(v.Members) > 100 || strings.TrimSpace(v.Reason) == "" || len(v.Reason) > 300 || strings.ContainsAny(v.Reason, "\r\n\t") {
		return nil, bad
	}
	// The count shown at confirmation is a count of accounts. In particular,
	// enqueueing a message does not bump the member revision.
	seen := make(map[string]bool, len(v.Members))
	for _, m := range v.Members {
		if m.ID == "" || seen[m.ID] {
			return nil, bad
		}
		seen[m.ID] = true
	}
	if v.Action == "mail" {
		if !s.mailEnabled(q, s.DB) {
			return nil, api.Error{Code: "mail_disabled"}
		}
		if strings.TrimSpace(v.Subject) == "" || strings.ContainsAny(v.Subject, "\r\n") || len(v.Subject) > 180 || strings.TrimSpace(v.Body) == "" || len(v.Body) > 12000 {
			return nil, bad
		}
	}
	switch v.Action {
	case "broadcast":
		if !q.staff.HasRole("manager") {
			return nil, forbidden
		}
		if !shortName.MatchString(v.BatchKey) || len(v.BatchKey) < 16 || strings.TrimSpace(v.Subject) == "" || strings.ContainsAny(v.Subject, "\r\n") || len(v.Subject) > 180 || strings.TrimSpace(v.Body) == "" || len([]rune(v.Body)) > 300 {
			return nil, bad
		}
	case "mail":
	case "limits", "extend":
		if !q.staff.HasRole("manager") {
			return nil, forbidden
		}
		if v.Action == "extend" && (v.Days < 1 || v.Days > 3650) || v.Action == "limits" && !v.Limits.valid() {
			return nil, bad
		}
	case "suspend", "restore", "signout", "group":
	default:
		return nil, bad
	}
	if v.Action == "group" && !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		ids := []string{}
		for _, m := range v.Members {
			var suspended bool
			if e := tx.QueryRow(q, "SELECT suspended FROM accounts WHERE id=$1 AND management_revision=$2 AND closed_at=0 AND ($3 OR NOT EXISTS(SELECT FROM staff WHERE account_id=$1 AND enabled)) FOR UPDATE", m.ID, m.Revision, v.Action == "mail").Scan(&suspended); e != nil {
				return conflict
			}
			ids = append(ids, m.ID)
			if v.Action == "extend" {
				tag, e := tx.Exec(q, "UPDATE accounts SET expires=expires+$2,management_revision=management_revision+1 WHERE id=$1 AND plan_id<>'未开通' AND expires>$3", m.ID, v.Days*86400, time.Now().Unix())
				if e != nil {
					return e
				}
				if tag.RowsAffected() != 1 {
					return conflict
				}
				continue
			}
			if v.Action == "limits" || v.Action == "group" && v.Limits != nil {
				if !v.Limits.valid() {
					return bad
				}
				if e := v.Limits.apply(q, tx, m.ID); e != nil {
					return e
				}
				if v.Action == "limits" {
					continue
				}
			}
			if v.Action == "broadcast" {
				if suspended {
					return conflict
				}
				if _, e := tx.Exec(q, `SELECT notify_enqueue('account.broadcast',$1,$2,jsonb_build_object('subject',$3::text,'detail',$4::text))`, q.staff.ID+"/"+v.BatchKey, m.ID, v.Subject, v.Body); e != nil {
					return e
				}
				continue
			}
			if v.Action == "mail" {
				if _, e := tx.Exec(q, "INSERT INTO member_messages(id,account_id,subject,body) VALUES($1,$2,$3,$4)", id(), m.ID, v.Subject, v.Body); e != nil {
					return e
				}
				continue
			}
			if v.Action == "group" {
				if v.Group == "" {
					var covered bool
					if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM accounts a JOIN effective_plan_lines b ON b.plan_id=a.plan_id JOIN lines l ON l.id=b.line_id WHERE a.id=$1 AND l.enabled AND l.retired_at IS NULL)", m.ID).Scan(&covered); e != nil {
						return e
					}
					if !covered {
						return conflict
					}
					if _, e := tx.Exec(q, "DELETE FROM account_access WHERE account_id=$1", m.ID); e != nil {
						return e
					}
				} else {
					var enabled bool
					if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM access_lines b JOIN lines l ON l.id=b.line_id WHERE b.group_id=$1 AND l.enabled AND l.retired_at IS NULL)", v.Group).Scan(&enabled); e != nil {
						return e
					}
					if !enabled {
						return bad
					}
					if _, e := tx.Exec(q, "INSERT INTO account_access VALUES($1,$2) ON CONFLICT(account_id) DO UPDATE SET group_id=excluded.group_id", m.ID, v.Group); e != nil {
						return e
					}
				}
				if _, e := tx.Exec(q, "UPDATE accounts SET held_groups=NULL, management_revision=management_revision+1 WHERE id=$1", m.ID); e != nil {
					return e
				}
				if _, e := tx.Exec(q, `UPDATE grants g SET expires=$2 FROM sessions s JOIN devices d ON d.id=s.device_id WHERE g.session_digest=s.digest AND d.account_id=$1 AND g.expires>$2 AND NOT EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=$1 AND b.line_id=g.line_id)`, m.ID, time.Now().Unix()); e != nil {
					return e
				}
				continue
			}
			if suspended != (v.Action == "restore") {
				return conflict
			}
			if _, e := tx.Exec(q, "UPDATE accounts SET suspended=$2,management_revision=management_revision+1 WHERE id=$1", m.ID, v.Action == "suspend"); e != nil {
				return e
			}
			if v.Action != "restore" {
				if e := invalidateIdentity(q, tx, m.ID); e != nil {
					return e
				}
			}
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET reason=$1 WHERE id=$2", v.Action+" · "+v.Reason+" · "+strings.Join(ids, ","), q.auditID)
		return e
	})
	return api.Result{OK: true}, e
}

func checkOverrideCoverage(ctx context.Context, tx pgx.Tx, group, line string) error {
	if err := checkUncovered(ctx, tx, `EXISTS(SELECT FROM accounts a WHERE a.plan_id=p.id AND a.held_groups IS NOT NULL
 AND ($1='' OR $1=ANY(a.held_groups))
 AND ($2='' OR EXISTS(SELECT FROM authorized_account_lines b WHERE b.account_id=a.id AND b.line_id=$2))
 AND NOT EXISTS(SELECT FROM authorized_account_lines b JOIN lines l ON l.id=b.line_id
 WHERE b.account_id=a.id AND l.id<>$2 AND l.enabled AND l.retired_at IS NULL))`, group, line); err != nil {
		return err
	}
	return checkUncovered(ctx, tx, `EXISTS(SELECT FROM account_access u JOIN accounts a ON a.id=u.account_id
 WHERE a.plan_id=p.id AND ($1='' OR u.group_id=$1)
 AND ($2='' OR EXISTS(SELECT FROM access_lines x WHERE x.group_id=u.group_id AND x.line_id=$2))
 AND NOT EXISTS(SELECT FROM access_lines x JOIN lines l ON l.id=x.line_id WHERE x.group_id=u.group_id AND x.line_id<>$2 AND l.enabled AND l.retired_at IS NULL))`, group, line)
}

// Notification deliveries have their own queue so a broadcast cannot delay a login code.
// A pre-upgrade job retains its original channel and idempotency key.
// Preferences are read at claim time so an opt-out can still stop an old job.
func (s *Server) dispatchMemberMessage(ctx context.Context) error {
	if !s.mailEnabled(ctx, s.DB) {
		return nil
	}
	var key, to, subject, body string
	now := time.Now().Unix()
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var uid, kind string
		err := tx.QueryRow(ctx, `SELECT n.id,u.id,n.kind,u.email,n.subject,n.body
   FROM member_messages n JOIN accounts u ON u.id=n.account_id JOIN account_plans p ON p.account_id=u.id
   JOIN notification_legacy h ON h.fingerprint=notice_fingerprint(n.id) AND h.source='mail' CROSS JOIN mail_channel mc
   WHERE h.state='queued'
   AND u.closed_at=0 AND (n.kind='manual' OR (mc.enabled AND mc.settings->>n.kind='true' AND NOT u.suspended AND
    CASE n.kind WHEN 'expire' THEN u.expires>extract(epoch from now()) AND n.id='expire-'||u.id||'-'||u.expires
    WHEN 'traffic' THEN u.expires>extract(epoch from now()) AND u.used::numeric*100>=(p.quota+u.bonus_bytes)::numeric*95 AND u.used<(p.quota+u.bonus_bytes) AND n.id='traffic-'||u.id||'-'||u.period
    WHEN 'coupon' THEN EXISTS(SELECT FROM coupons c WHERE 'coupon-'||c.id=n.id AND c.account_id=u.id AND c.used IS NULL AND c.reserved IS NULL AND c.voided_at=0 AND (c.data->>'until' IS NULL OR (c.data->>'until')::bigint>$1))
    ELSE true END)) AND n.attempts<4 AND n.due<=now() AND n.created>now()-interval '1 day'
    ORDER BY n.due LIMIT 1 FOR UPDATE OF n,h SKIP LOCKED`, now).Scan(&key, &uid, &kind, &to, &subject, &body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		pref, _, err := noticePrefs(ctx, tx, uid)
		if err != nil {
			return err
		}
		event := map[string]string{"expire": "plan.expiring", "traffic": "traffic.low", "coupon": "marketing.coupon"}[kind]
		if slices.Contains(pref.Disabled, "mail") || slices.Contains(pref.Muted, event) {
			_, err = tx.Exec(ctx, "UPDATE notification_legacy SET state='skipped',updated=$2 WHERE source='mail' AND fingerprint=notice_fingerprint($1)", key, now)
			key = ""
			return err
		}
		if due := quietUntil(now, pref.QuietStart, pref.QuietEnd, pref.Offset); due > now {
			_, err = tx.Exec(ctx, "UPDATE member_messages SET due=to_timestamp($2) WHERE id=$1", key, due)
			key = ""
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE member_messages SET attempts=attempts+1,due=now()+interval '1 minute' WHERE id=$1", key); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE notification_legacy SET state='sending',updated=$2 WHERE source='mail' AND fingerprint=notice_fingerprint($1)", key, now)
		return err
	})
	if err != nil || key == "" {
		return err
	}
	sendErr := s.sendMail(ctx, key, map[string]string{"purpose": "notification", "recipient": to, "subject": subject, "text": body})
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if sendErr != nil {
		_, err = s.DB.Exec(finish, `UPDATE notification_legacy SET state=CASE WHEN $2 THEN 'unknown' WHEN attempts>=4 THEN 'failed' ELSE 'queued' END,
   updated=extract(epoch FROM now())::bigint WHERE source='mail' AND fingerprint=notice_fingerprint($1) AND state='sending'`, key, ctx.Err() != nil || errors.Is(sendErr, errMailUnconfirmed))
		return errors.Join(err, sendErr)
	}
	return pgx.BeginFunc(finish, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(finish, "DELETE FROM member_messages WHERE id=$1", key); err != nil {
			return err
		}
		_, err := tx.Exec(finish, `UPDATE notification_legacy SET state='accepted',updated=extract(epoch FROM now())::bigint
  WHERE source='mail' AND fingerprint=notice_fingerprint($1)`, key)
		return err
	})
}

func (s *Server) removePlan(q *request) (any, error) {
	var v api.Plan
	if q.decode(&v) != nil || !shortName.MatchString(v.ID) || v.ID == "未开通" {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		var ok bool
		if e := tx.QueryRow(q, `SELECT NOT EXISTS(SELECT FROM products WHERE plan_id=$1 AND ((config->>'visible')::boolean OR (config->>'renewable')::boolean))
 AND NOT EXISTS(SELECT FROM accounts WHERE plan_id=$1)
 AND NOT EXISTS(SELECT FROM orders WHERE quote->>'plan'=$1)
 AND NOT EXISTS(SELECT FROM coupons WHERE data->>'plan'=$1 OR data->'plans' ? $1)
 AND NOT EXISTS(SELECT FROM coupon_templates WHERE config->'offer'->'plans' ? $1)
 AND NOT EXISTS(SELECT FROM promotions WHERE config->'scope'->'plans' ? $1)
 AND NOT EXISTS(SELECT FROM gift_batches WHERE offer->>'plan'=$1)
 AND NOT EXISTS(SELECT FROM registration_settings WHERE plan=$1)
 AND NOT EXISTS(SELECT FROM plan_lines WHERE plan_id=$1)
 AND NOT EXISTS(SELECT FROM access_plans WHERE plan_id=$1)
 AND NOT EXISTS(SELECT FROM route_jobs WHERE state='pending' AND (plan->'input'->'plans') ? $1)
 FROM plans WHERE id=$1 AND name=$2 AND quota=$3 AND device_limit=$4 FOR UPDATE`, v.ID, v.Name, v.Quota, v.Devices).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		if _, e := tx.Exec(q, "DELETE FROM products WHERE plan_id=$1", v.ID); e != nil {
			return e
		}
		_, e := tx.Exec(q, "DELETE FROM plans WHERE id=$1", v.ID)
		return e
	})
	return api.Result{OK: true}, e
}
