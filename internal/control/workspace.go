package control

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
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
	add("publisher", "library", "documents", "versions", "config")
	add("manager", "legacyNodes", "migration", "deviceStats", "payments", "seats", "reception", "serviceStats", "assistance", "assistant", "models", "audit", "settings", "backups", "systemJobs", "push", "mail", "noticeRules", "noticeTemplates", "noticeBroadcast", "noticeHistory")
	return pages
}

func (s *Server) workspaceRoutes(m *http.ServeMux) {
	s.historyRoutes(m)
	m.HandleFunc("POST /v1/admin/device-stats", s.wrap(s.deviceStats, "admin"))
	m.HandleFunc("POST /v1/admin/device-trends", s.wrap(s.deviceTrends, "admin"))
	m.HandleFunc("GET /v1/admin/navigation", s.wrap(func(q *request) (any, error) {
		pages := workspacePages(q.staff)
		if s.FCBoard.dataOnly() {
			pages = slices.DeleteFunc(pages, func(p string) bool { return p == "legacyNodes" })
		}
		if q.seatOnly {
			pages = []string{"overview", "desk"}
		}
		if q.seatDisabled && !q.staff.HasRole("manager") {
			pages = slices.DeleteFunc(pages, func(p string) bool { return p == "desk" || p == "knowledge" || p == "replies" })
		}
		return map[string]any{"pages": pages, "staff": q.staff, "supervisor": q.supervisor || q.staff.HasRole("manager")}, nil
	}, "admin"))
	m.HandleFunc("POST /v1/admin/workbench", s.wrap(s.workbench, "admin"))
	m.HandleFunc("GET /v1/admin/alerts", s.wrap(s.alerts, "admin"))
	m.HandleFunc("GET /v1/admin/alerts/{id}", s.wrap(s.alertDetail, "admin"))
	m.HandleFunc("GET /v1/admin/tasks/{id}", s.wrap(s.taskDetail, "admin"))
	m.HandleFunc("POST /v1/admin/tasks/search", s.wrap(s.searchTasks, "admin"))
	m.HandleFunc("POST /v1/admin/alerts/search", s.wrap(s.searchAlerts, "admin"))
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
	var filter struct {
		From, Until int64
		TaskPreview bool `json:"task_preview"`
	}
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
			if err := query("support", `SELECT count(*) FILTER(WHERE t.assigned IS NULL AND NOT t.ai_active) waiting, count(*) FILTER(WHERE t.assigned=$2) active,
      count(*) FILTER(WHERE t.assigned=$2 AND EXISTS(SELECT FROM support_messages m WHERE m.thread_id=t.id AND m.round_no=t.round_no AND NOT m.from_staff AND m.seq>t.staff_seen)) unread
      FROM support_threads t WHERE t.latest>0 AND (t.assigned IS NULL OR t.assigned=$2) AND `+reachableDeskThread, time.Now().Unix(), q.staff.ID); err != nil {
				return err
			}
		}
		ops, publisher := q.staff.HasRole("ops"), q.staff.HasRole("publisher")
		if ops || publisher {
			if err := query("issues", `SELECT kind,object,level,opened,id,label,count(*) OVER() total FROM (`+issueSource+`) a WHERE active AND ($1 OR ($2 AND kind='configuration')) ORDER BY opened DESC LIMIT 50`, ops, publisher); err != nil {
				return err
			}
			// Keep the chronological feed for existing callers. Only the dashboard
			// requests a short, priority-ordered preview. Both count the full range.
			taskOrder := " ORDER BY sort_key DESC,id DESC LIMIT 200"
			if filter.TaskPreview {
				taskOrder = " ORDER BY CASE WHEN result IN ('failed','partial','verify') THEN 0 WHEN result='running' THEN 1 ELSE 2 END,sort_key DESC,id DESC LIMIT 5"
			}
			if err := query("tasks", `SELECT t.*,count(*) OVER() total FROM (`+taskSource(q)+`) t WHERE sort_key>=to_timestamp($1) AND sort_key<to_timestamp($2)`+taskOrder, filter.From, filter.Until); err != nil {
				return err
			}
		}
		return nil
	})
	return data, err
}

func (s *Server) seats(q *request) (any, error) {
	now := time.Now().Unix()
	rows, err := projection(q, s.DB, `SELECT s.id,s.name,s.enabled,s.desk_seen,s.email,s.role,s.employee,
s.id=$3 AS self,coalesce(a.member_no,0) AS member_no,(s.seat_only AND s.role<>'manager') AS seat_only,
coalesce(d.seat_enabled,true) AS seat_enabled,coalesce(d.supervisor,false) AS supervisor,
coalesce(d.max_capacity,50) AS max_capacity,coalesce(d.revision,0) AS revision,coalesce(d.capabilities,$5::text[]) AS capabilities,
notification_foreground(s.id,$1) AS foreground,notification_pushable(s.id,$1) AS pushable,
coalesce((p.config->>'autoAssign')::boolean,false) AS dispatch_enabled,
notification_available(s.id,$1) AND coalesce((p.config->>'autoAssign')::boolean,false) AS available,notification_on_duty(s.id,$1) AS duty,coalesce(d.auto_assign,false) AS automatic,
coalesce(d.mode,'auto') mode,coalesce(d.capacity,5) capacity,coalesce(d.start_min,540) start_min,coalesce(d.end_min,1080) end_min,
notification_desk_eligible(s.id) AS eligible,
coalesce($4::boolean AND s.enabled AND NOT a.suspended AND a.closed_at=0
 AND (s.employee OR s.role IN ('manager','support')),false) AS editable,
CASE WHEN d.mode='schedule' THEN $1::bigint-($1::bigint+28800)%86400+d.start_min*60+CASE WHEN (($1::bigint+28800)%86400)/60>=d.start_min THEN 86400 ELSE 0 END ELSE 0 END next_shift,
  coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'latest',latest,'round',round_no)) FROM support_threads t WHERE t.assigned=s.id AND `+liveDeskThread+`),'[]') chats,
  (SELECT count(DISTINCT thread_id) FROM support_messages WHERE from_staff AND actor=s.id AND created>=$2) handled
  FROM staff s LEFT JOIN notification_duty d ON d.staff_id=s.id JOIN desk_policy p ON p.singleton LEFT JOIN accounts a ON a.id=s.account_id WHERE s.role IN ('manager','support') OR s.employee OR 'support'=ANY(s.extra_roles) ORDER BY s.name,s.id`, now, now-86400, q.staff.ID, q.staff.Role == "manager", defaultSeatCapabilities)
	if err != nil {
		return nil, err
	}
	var waiting, oldest int64
	err = s.DB.QueryRow(q, `SELECT count(*),coalesce(min(coalesce(w.waiting_since,t.latest)),0) FROM support_threads t LEFT JOIN notification_waiting w ON w.thread_id=t.id WHERE t.latest>0 AND t.assigned IS NULL AND `+liveDeskThread, now).Scan(&waiting, &oldest)
	return map[string]any{"seats": rows, "waiting": waiting, "oldest": oldest}, err
}
func (s *Server) returnThread(q *request) (any, error) {
	var in struct {
		Owner string `json:"owner"`
		Round int64  `json:"round"`
	}
	if q.decode(&in) != nil || in.Owner == "" || in.Round < 0 {
		return nil, bad
	}
	key := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, "UPDATE support_threads SET assigned=NULL WHERE id=$1 AND assigned=$2 AND NOT closed AND ($3::bigint=0 OR round_no=$3)", key, in.Owner, in.Round)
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
	var f struct {
		browseFilter
		Member    int64
		Reference string
		Source    string
	}
	if q.decode(&f) != nil || !f.valid() || f.Member < 0 || len(f.Reference) > 128 || (f.Source != "" && f.Source != "order" && f.Source != "withdrawal") || (f.Source != "" && f.Reference == "") {
		return nil, bad
	}
	// Aggregate filtered rows before pagination, and link the other half of
	// a transfer by account as well as reference (keys are user supplied).
	const statement = `WITH hits AS (
 SELECT t.seq,t.pocket,t.delta,t.after_value,t.event,t.created,a.email,o.id order_id,rf.reference refund_id,w.number withdrawal_no,
 CASE WHEN t.event='gift' THEN '••••'||coalesce(g.suffix,'') ELSE coalesce(o.order_no,t.reference) END reference,
 CASE WHEN t.event='transfer' THEN (SELECT jsonb_build_object('pocket',p.pocket,'delta',p.delta,'balance',p.after_value)
   FROM money_ledger p WHERE p.event=t.event AND p.account_id=t.account_id AND p.reference=t.reference AND p.pocket<>t.pocket) END peer
 FROM money_ledger t JOIN accounts a ON a.id=t.account_id
 LEFT JOIN refunds rf ON rf.reference=t.reference AND t.event IN ('refund','referral_refund')
 LEFT JOIN orders o ON o.id=coalesce(rf.order_id,t.reference) AND t.event IN ('order','referral','change_return','purchase','refund','referral_refund','deposit','release')
 LEFT JOIN gifts g ON t.event='gift' AND g.hash=t.reference
 LEFT JOIN withdrawals w ON t.event IN ('withdraw','withdrawal_return') AND w.id=t.reference AND w.account_id=t.account_id
 WHERE ($1='' OR strpos(lower(a.email),lower($1))>0 OR strpos(coalesce(o.order_no,''),$1)>0 OR w.number::text=$1 OR (t.event NOT IN ('gift') AND t.reference=$1))
 AND ($7::bigint=0 OR a.member_no=$7) AND ($8::text='' OR CASE $9::text WHEN 'order' THEN o.id=$8 WHEN 'withdrawal' THEN t.event IN ('withdraw','withdrawal_return') AND t.reference=$8 ELSE t.event<>'gift' AND (t.reference=$8 OR o.id=$8) END) AND ($2='' OR t.pocket=$2) AND ($3='' OR t.event=$3) AND t.created>=$4 AND ($5::bigint=0 OR t.created<$5)
 ) SELECT jsonb_build_object('total',count(*),
 'summary',coalesce((SELECT jsonb_agg(d) FROM (SELECT pocket,sum(greatest(0,delta)) income,-sum(least(0,delta)) expense,sum(delta) net FROM hits GROUP BY pocket)d),'[]'),
 'rows',coalesce((SELECT jsonb_agg(d) FROM (SELECT * FROM hits ORDER BY seq DESC LIMIT 50 OFFSET $6)d),'[]')) FROM hits`
	var result json.RawMessage
	err := s.DB.QueryRow(q, statement, f.Search, f.State, f.Kind, f.From, f.Until, f.Offset, f.Member, f.Reference, f.Source).Scan(&result)
	return result, err
}
func (s *Server) marketing(q *request) (any, error) {
	var f struct {
		browseFilter
		Member  int64
		OrderID string
	}
	if q.decode(&f) != nil || !f.valid() || f.Member < 0 || len(f.OrderID) > 128 || (f.View != "coupons" && (f.Member != 0 || f.OrderID != "")) {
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
		view = `SELECT a.email,a.member_no,o.id order_id,c.data->>'title' title,c.template_id,c.source,coalesce(nullif(c.awarded_at,0),(c.data->>'from')::bigint) created,(c.data->>'until')::bigint expires,
    CASE WHEN c.voided_at>0 THEN 'void' WHEN c.used IS NOT NULL THEN 'used' WHEN c.reserved IS NOT NULL THEN 'reserved' WHEN (c.data->>'until')::bigint<=$6 THEN 'expired'
     WHEN (c.data->>'from')::bigint>$6 THEN 'future' ELSE 'ready' END state,
    coalesce(o.order_no,o.id,'') reference,a.email||' '||coalesce(c.data->>'title','')||' '||coalesce(o.order_no,'') haystack,c.id sort_id
    FROM coupons c JOIN accounts a ON a.id=c.account_id LEFT JOIN orders o ON o.id=coalesce(c.used,c.reserved) WHERE ($7::text='' OR c.template_id::text=$7) AND ($8::bigint=0 OR a.member_no=$8) AND ($9::text='' OR o.id=$9)`
	default:
		return nil, bad
	}
	args := []any{f.Search, f.State, f.From, f.Until, f.Offset, time.Now().Unix()}
	if f.View == "coupons" {
		args = append(args, f.Kind, f.Member, f.OrderID)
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
	var f struct {
		browseFilter
		Owner string
	}
	if q.decode(&f) != nil || !f.valid() {
		return nil, bad
	}
	return projection(q, s.DB, `SELECT w.id,w.number,a.email,w.created,w.amount,w.method,w.status state,
  CASE WHEN char_length(w.destination)>4 THEN right(w.destination,4) ELSE '' END suffix,
  w.decision_at,w.reason,coalesce(r.name,w.reviewer) reviewer,count(*) OVER() total,
  CASE WHEN w.status='approved' THEN coalesce(p.stage,'verify') ELSE '' END payment,
  coalesce(p.revision,0) revision, coalesce((SELECT jsonb_agg(jsonb_build_object('stage',e.stage,'recorded',e.recorded,'note',e.note,'receipt',e.receipt,'operator',coalesce(u.name,'历史记录')) ORDER BY e.revision DESC) FROM payout_events e LEFT JOIN staff u ON u.id=e.actor WHERE e.withdrawal=w.id),'[]'::jsonb) payments
  FROM withdrawals w JOIN accounts a ON a.id=w.account_id LEFT JOIN staff r ON r.id=w.reviewer
  LEFT JOIN LATERAL (SELECT stage,revision FROM payout_events WHERE withdrawal=w.id ORDER BY revision DESC LIMIT 1) p ON true
  WHERE ($7::text='' OR a.email=$7) AND ($1='' OR CASE WHEN $1 ~ '^[0-9]+$' THEN w.number::text=$1 ELSE strpos(lower(a.email),lower($1))>0 OR w.id=$1 END)
    AND ($2='' OR w.status=$2 OR (w.status='approved' AND coalesce(p.stage,'verify')=$2)) AND ($3='' OR w.method=$3)
    AND w.created>=$4 AND ($5::bigint=0 OR w.created<$5)
  ORDER BY (w.status='requested') DESC,CASE WHEN w.status='requested' THEN w.created ELSE -w.created END,w.id
  LIMIT 50 OFFSET $6`, strings.TrimSpace(f.Search), f.State, f.Kind, f.From, f.Until, f.Offset, f.Owner)
}
