package control

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
)

// Keys are stable navigation identifiers. Avoid deriving grants from translated
// labels or from a persisted browser selection.
func workspacePages(employee api.Staff) []string {
	if employee.Role == "support" && len(employee.Roles) == 1 {
		return []string{"overview", "members", "plans", "desk", "replies", "knowledge", "library"}
	}
	pages := []string{"overview"}
	add := func(role string, ids ...string) {
		if employee.HasRole(role) {
			pages = append(pages, ids...)
		}
	}
	if employee.HasRole("ops") || employee.HasRole("publisher") {
		pages = append(pages, "alerts", "tasks")
	}
	add("operator", "members", "plans", "permissions", "coupons", "referrals", "gifts", "campaigns")
	add("finance", "orders", "ledger", "reconcile", "withdrawals")
	add("ops", "servers", "lines", "egress", "cloud", "cloudHosts", "storage", "dns", "gtm", "cf", "certificates", "cloudConfig", "tgbot")
	add("support", "desk", "replies", "knowledge")
	add("publisher", "site", "library", "documents", "versions", "config")
	add("manager", "payments", "seats", "assistant", "models", "audit", "settings", "push", "mail", "noticeRules", "noticeTemplates", "noticeHistory")
	return pages
}

func (s *Server) workspaceRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/navigation", s.wrap(func(q *request) (any, error) {
		return map[string]any{"pages": workspacePages(q.staff), "staff": q.staff}, nil
	}, "admin"))
	m.HandleFunc("POST /v1/admin/workbench", s.wrap(s.workbench, "admin"))
	m.HandleFunc("GET /v1/admin/alerts", s.wrap(s.alerts, "admin"))
	m.HandleFunc("GET /v1/admin/seats", s.wrap(s.seats, "admin"))
	m.HandleFunc("POST /v1/admin/seats/{id}/return", s.wrap(s.returnThread, "admin"))
	m.HandleFunc("POST /v1/admin/ledger", s.wrap(s.staffLedger, "admin"))
	m.HandleFunc("POST /v1/admin/campaigns/price", s.wrap(s.previewOffer, "admin"))
	m.HandleFunc("POST /v1/admin/marketing", s.wrap(s.marketing, "admin"))
	m.HandleFunc("POST /v1/admin/referral-policy", s.wrap(s.referralPolicy, "admin"))
	m.HandleFunc("GET /v1/admin/referral-policy", s.wrap(s.referralPolicy, "admin"))
}

type rowsReader interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// JSON records below contain only explicitly projected columns. Do not
// serialize a table row directly: future columns may contain credentials.
func projection(q *request, db rowsReader, stmt string, args ...any) (json.RawMessage, error) {
	var b json.RawMessage
	err := db.QueryRow(q, "SELECT coalesce(jsonb_agg(d),'[]') FROM ("+stmt+") d", args...).Scan(&b)
	return b, err
}

func (s *Server) workbench(q *request) (any, error) {
	var filter struct{ From, Until int64 }
	if q.decode(&filter) != nil || filter.From < 0 || filter.Until <= filter.From || filter.Until-filter.From > 366*86400 {
		return nil, bad
	}
	data := make(map[string]any)
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		query := func(key, sql string, args ...any) error {
			rows, err := projection(q, tx, sql, args...)
			data[key] = rows
			return err
		}
		if q.staff.HasRole("finance") {
			if err := query("finance", `SELECT count(*) FILTER(WHERE status='paid' AND paid >=$1 AND paid<$2) paid,
        coalesce(sum((quote->>'payable')::bigint) FILTER(WHERE status='paid' AND paid >=$1 AND paid<$2),0) receipts,
        count(*) FILTER(WHERE status='pending' AND expires>$3) pending,
        (SELECT count(*) FROM withdrawals WHERE status='requested') withdrawals,
        (SELECT count(*) FROM refunds WHERE state='review') refunds FROM orders`, filter.From, filter.Until, time.Now().Unix()); err != nil {
				return err
			}
		}
		if q.staff.HasRole("operator") {
			if err := query("operator", `SELECT count(*) accounts, count(*) FILTER(WHERE registered_at>=$1 AND registered_at<$2) registered,
     (SELECT count(*) FROM products p WHERE (config->>'visible')::boolean AND NOT EXISTS(SELECT FROM effective_plan_lines b JOIN lines l ON l.id=b.line_id WHERE b.plan_id=p.plan_id AND l.enabled AND l.retired_at IS NULL)) missing FROM accounts WHERE closed_at=0`, filter.From, filter.Until); err != nil {
				return err
			}
		}
		if q.staff.HasRole("support") {
			if err := query("support", `SELECT count(*) FILTER(WHERE assigned IS NULL) waiting, count(*) FILTER(WHERE assigned=$1) active,
      count(*) FILTER(WHERE EXISTS(SELECT FROM support_messages m WHERE m.thread_id=t.id AND NOT m.from_staff AND m.seq>t.staff_seen)) unread
      FROM support_threads t WHERE latest>0 AND NOT closed AND (account_id IS NOT NULL OR guest_until>$2) AND (assigned IS NULL OR assigned=$1)`, q.staff.ID, time.Now().Unix()); err != nil {
				return err
			}
		}
		ops, publisher := q.staff.HasRole("ops"), q.staff.HasRole("publisher")
		if ops || publisher {
			if err := query("issues", `SELECT kind,object,level,opened,id FROM operation_alerts WHERE resolved=0 AND ($1 OR ($2 AND kind='configuration')) ORDER BY opened DESC LIMIT 50`, ops, publisher); err != nil {
				return err
			}
			if err := query("tasks", `SELECT id,actor,action,target,outcome,floor(extract(epoch FROM occurred))::bigint created FROM audit_events
       WHERE occurred>=to_timestamp($1) AND occurred<to_timestamp($2) AND
        (($3 AND action IN ('POST /v1/admin/maintenance/apply','POST /v1/admin/routes/apply','POST /v1/admin/cloud/confirm'))
        OR ($4 AND action IN ('POST /v1/admin/releases','POST /v1/admin/releases/apply','POST /v1/admin/content','POST /v1/admin/site')))
        ORDER BY occurred DESC LIMIT 200`, filter.From, filter.Until, ops, publisher); err != nil {
				return err
			}
		}
		return nil
	})
	return data, err
}

func (s *Server) alerts(q *request) (any, error) {
	return projection(q, s.DB, `SELECT a.id,a.kind,a.object,a.level,a.opened,a.acknowledged,a.resolved,coalesce(s.name,a.staff_id,'') actor,
  coalesce(l.name,m.name,j.spec->>'name',a.object) label,
  coalesce((SELECT jsonb_agg(jsonb_build_object('id',n.id,'created',n.created,'state',n.state,'attempts',n.attempts)) FROM notices n WHERE n.topic='alert' AND n.ref IN (a.id,a.id||'-critical',a.id||'-warning')),'[]') notices
  FROM operation_alerts a LEFT JOIN staff s ON s.id=a.staff_id LEFT JOIN lines l ON a.kind='line' AND l.id=a.object LEFT JOIN machines m ON a.kind='agent' AND m.id=a.object LEFT JOIN resource_jobs j ON j.id=a.object
  WHERE $1 OR a.kind='configuration' ORDER BY (a.resolved=0) DESC,a.opened DESC LIMIT 500`, q.staff.HasRole("ops"))
}
func (s *Server) seats(q *request) (any, error) {
	now := time.Now().Unix()
	rows, err := projection(q, s.DB, `SELECT s.id,s.name,s.enabled,s.desk_seen,notification_on_duty(s.id,extract(epoch FROM now())::bigint) AS duty,coalesce((SELECT auto_assign FROM notification_duty d WHERE d.staff_id=s.id),false) AS automatic,
  coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'latest',latest)) FROM support_threads WHERE assigned=s.id AND NOT closed),'[]') chats,
  (SELECT count(DISTINCT thread_id) FROM support_messages WHERE from_staff AND actor=s.id AND created>=$1) handled
  FROM staff s WHERE role IN ('manager','support') OR 'support'=ANY(extra_roles) ORDER BY s.name,s.id`, now-86400)
	if err != nil {
		return nil, err
	}
	var waiting, oldest int64
	err = s.DB.QueryRow(q, `SELECT count(*),coalesce(min(t.latest),0) FROM support_threads t WHERE t.latest>0 AND t.assigned IS NULL AND NOT t.closed AND (t.account_id IS NOT NULL OR t.guest_until>$1)`, now).Scan(&waiting, &oldest)
	return map[string]any{"seats": rows, "waiting": waiting, "oldest": oldest}, err
}
func (s *Server) returnThread(q *request) (any, error) {
	var in struct {
		Owner string `json:"owner"`
	}
	if q.decode(&in) != nil || in.Owner == "" {
		return nil, bad
	}
	key := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, "UPDATE support_threads SET assigned=NULL WHERE id=$1 AND assigned=$2 AND NOT closed", key, in.Owner)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		_, e = tx.Exec(q, "DELETE FROM support_permissions WHERE thread_id=$1", key)
		return e
	})
	return api.Result{OK: true}, err
}

type browseFilter struct {
	View   string `json:"view"`
	Search string `json:"search"`
	State  string `json:"state"`
	Kind   string `json:"kind"`
	From   int64  `json:"from"`
	Until  int64  `json:"until"`
	Offset int    `json:"offset"`
}

func (f browseFilter) valid() bool {
	return len(f.Search) <= 255 && len(f.State) <= 32 && len(f.Kind) <= 48 && f.From >= 0 && f.Until >= 0 && (f.Until == 0 || f.Until > f.From) && f.Offset >= 0 && f.Offset <= 10000000
}

func (s *Server) staffLedger(q *request) (any, error) {
	var f browseFilter
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	// Aggregate filtered rows before pagination, and link the other half of
	// a transfer by account as well as reference (keys are user supplied).
	const statement = `WITH hits AS (
 SELECT t.seq,t.pocket,t.delta,t.after_value,t.event,t.created,a.email,
 CASE WHEN t.event='gift' THEN '••••'||coalesce(g.suffix,'') ELSE coalesce(o.order_no,t.reference) END reference,
 CASE WHEN t.event='transfer' THEN (SELECT jsonb_build_object('pocket',p.pocket,'delta',p.delta,'balance',p.after_value)
   FROM money_ledger p WHERE p.event=t.event AND p.account_id=t.account_id AND p.reference=t.reference AND p.pocket<>t.pocket) END peer
 FROM money_ledger t JOIN accounts a ON a.id=t.account_id
 LEFT JOIN orders o ON o.id=t.reference AND t.event IN ('order','referral','change_return','purchase','refund','deposit','release')
 LEFT JOIN gifts g ON t.event='gift' AND g.hash=t.reference
 WHERE ($1='' OR strpos(lower(a.email),lower($1))>0 OR strpos(coalesce(o.order_no,''),$1)>0 OR (t.event NOT IN ('gift') AND t.reference=$1))
 AND ($2='' OR t.pocket=$2) AND ($3='' OR t.event=$3) AND t.created>=$4 AND ($5::bigint=0 OR t.created<$5)
 ) SELECT jsonb_build_object('total',count(*),
 'summary',coalesce((SELECT jsonb_agg(d) FROM (SELECT pocket,sum(greatest(0,delta)) income,-sum(least(0,delta)) expense,sum(delta) net FROM hits GROUP BY pocket)d),'[]'),
 'rows',coalesce((SELECT jsonb_agg(d) FROM (SELECT * FROM hits ORDER BY seq DESC LIMIT 50 OFFSET $6)d),'[]')) FROM hits`
	var result json.RawMessage
	err := s.DB.QueryRow(q, statement, f.Search, f.State, f.Kind, f.From, f.Until, f.Offset).Scan(&result)
	return result, err
}
func (s *Server) marketing(q *request) (any, error) {
	var f browseFilter
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	var view string
	switch f.View {
	case "gifts":
		view = `SELECT g.suffix,g.amount,g.created_at created,g.expires,g.redeemed_at,coalesce(a.email,'') email,
   coalesce(s.name,g.created_by) actor,CASE WHEN g.owner IS NOT NULL THEN 'redeemed' WHEN g.expires<=$6 THEN 'expired' ELSE 'ready' END state,
   g.suffix||' '||coalesce(a.email,'') haystack,g.hash sort_id
   FROM gifts g LEFT JOIN accounts a ON a.id=g.owner LEFT JOIN staff s ON s.id=g.created_by WHERE NOT EXISTS(SELECT FROM gift_batch_cards c WHERE c.hash=g.hash)`
	case "referrals":
		view = `SELECT a.email,c.email invited,c.registered_at created,
    CASE WHEN ` + validInvitation + ` THEN 'valid' ELSE 'pending' END state,
    CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END bp,NOT a.referral_override use_default,
    a.email||' '||c.email haystack,c.id sort_id FROM accounts c JOIN accounts a ON c.inviter=a.id CROSS JOIN referral_policy r WHERE $6::bigint>0`
	case "commissions":
		view = `SELECT a.email,c.email invited,t.created,t.delta amount,coalesce(o.order_no,t.reference) reference,o.commission_bp bp,o.commission_base base,
    'credited' state,a.email||' '||coalesce(c.email,'')||' '||coalesce(o.order_no,t.reference) haystack,t.seq sort_id
    FROM money_ledger t JOIN accounts a ON a.id=t.account_id LEFT JOIN orders o ON o.id=t.reference
    LEFT JOIN accounts c ON c.id=o.account_id WHERE t.event='referral' AND t.pocket='commission' AND $6::bigint>0`
	case "coupons":
		view = `SELECT a.email,c.data->>'title' title,c.template_id,c.source,coalesce(nullif(c.awarded_at,0),(c.data->>'from')::bigint) created,(c.data->>'until')::bigint expires,
    CASE WHEN c.voided_at>0 THEN 'void' WHEN c.used IS NOT NULL THEN 'used' WHEN c.reserved IS NOT NULL THEN 'reserved' WHEN (c.data->>'until')::bigint<=$6 THEN 'expired'
     WHEN (c.data->>'from')::bigint>$6 THEN 'future' ELSE 'ready' END state,
    coalesce(o.order_no,'') reference,a.email||' '||coalesce(c.data->>'title','')||' '||coalesce(o.order_no,'') haystack,c.id sort_id
    FROM coupons c JOIN accounts a ON a.id=c.account_id LEFT JOIN orders o ON o.id=coalesce(c.used,c.reserved) WHERE ($7::text='' OR c.template_id::text=$7)`
	default:
		return nil, bad
	}
	args := []any{f.Search, f.State, f.From, f.Until, f.Offset, time.Now().Unix()}
	if f.View == "coupons" {
		args = append(args, f.Kind)
	}
	return projection(q, s.DB, `SELECT to_jsonb(item)-'sort_id'-'haystack' data,count(*) OVER() total FROM (`+view+`) item
  WHERE ($1='' OR strpos(lower(haystack),lower($1))>0) AND ($2='' OR state=$2) AND created>=$3 AND ($4::bigint=0 OR created<$4)
  ORDER BY created DESC,sort_id LIMIT 50 OFFSET $5`, args...)
}

// Preview runs the checkout pricing algorithm without reserving a coupon or
// reading a member's wallet. The operator chooses illustrative discount rates.
func (s *Server) previewOffer(q *request) (any, error) {
	var f struct {
		Price  api.Price `json:"price"`
		Member int64     `json:"member"`
		Coupon int64     `json:"coupon"`
		Stack  bool      `json:"stack"`
	}
	if q.decode(&f) != nil || f.Price.Campaign == nil || f.Member < 0 || f.Member > 10000 || f.Coupon < 0 || f.Coupon > pricing.MaxAmount {
		return nil, bad
	}
	p := api.CatalogItem{Product: api.Product{Plan: "preview", Visible: true, Prices: []api.Price{f.Price}}}
	now := f.Price.Campaign.From
	if !pricing.ProductValid(p.Product) || now < 1 {
		return nil, bad
	}
	cart := api.Cart{Action: "purchase", Plan: p.Plan, Months: f.Price.Months}
	user := pricing.Status{}
	if cart.Months == 0 {
		cart.Action = "reset"
		user.Plan = p.Plan
		user.Expires = f.Price.Campaign.Until
	}
	result := []api.Quote{}
	for idx := 0; idx < 4; idx++ {
		trial := user
		if idx&1 != 0 {
			trial.MemberBP = f.Member
		}
		if idx&2 != 0 && f.Coupon > 0 {
			trial.Coupons = []api.Coupon{{ID: "sample", From: now, Until: f.Price.Campaign.Until, Stackable: f.Stack, Discount: api.Discount{Type: "amount", Value: f.Coupon}}}
		}
		quote, err := pricing.Build(trial, p, cart, now)
		if err != nil {
			return nil, err
		}
		result = append(result, quote)
	}
	return result, nil
}

func (s *Server) staffWithdrawals(q *request) (any, error) {
	var f browseFilter
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	return projection(q, s.DB, `SELECT w.id,a.email,w.created,w.amount,w.method,w.status state,
  CASE WHEN char_length(w.destination)>4 THEN right(w.destination,4) ELSE '' END suffix,
  w.decision_at,w.reason,coalesce(r.name,w.reviewer) reviewer,count(*) OVER() total
  FROM withdrawals w JOIN accounts a ON a.id=w.account_id LEFT JOIN staff r ON r.id=w.reviewer
  WHERE ($1='' OR strpos(lower(a.email),lower($1))>0 OR w.id=$1) AND ($2='' OR w.status=$2) AND ($3='' OR w.method=$3)
    AND w.created>=$4 AND ($5::bigint=0 OR w.created<$5)
  ORDER BY (w.status='requested') DESC,CASE WHEN w.status='requested' THEN w.created ELSE -w.created END,w.id
  LIMIT 50 OFFSET $6`, strings.TrimSpace(f.Search), f.State, f.Kind, f.From, f.Until, f.Offset)
}
