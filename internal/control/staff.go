package control

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

//go:embed staff.sql
var staffSchema string

func (s *Server) staffRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/initialization", s.wrap(s.initialization, "admin"))
	m.HandleFunc("POST /v1/staff/login", s.wrap(s.staffLogin, "login"))
	m.HandleFunc("POST /v1/admin/session/renew", s.wrap(s.renewStaff, "admin"))
	m.HandleFunc("GET /v1/admin/me", s.wrap(func(q *request) (any, error) {
		profile := q.staff
		if profile.ID != "bootstrap" {
			err := s.DB.QueryRow(q, `SELECT a.avatar FROM staff s
				LEFT JOIN accounts a ON a.id=s.account_id AND a.closed_at=0
				WHERE s.id=$1`, profile.ID).Scan(&profile.Avatar)
			if err != nil {
				return nil, err
			}
		}
		return profile, nil
	}, "admin"))
	m.HandleFunc("POST /v1/admin/logout", s.wrap(s.staffLogout, "admin"))
	m.HandleFunc("POST /v1/admin/staff", s.wrap(s.addStaff, "admin"))
	m.HandleFunc("GET /v1/admin/staff", s.wrap(s.listStaff, "admin"))
	m.HandleFunc("POST /v1/admin/staff/{id}/disable", s.wrap(s.disableStaff, "admin"))
	m.HandleFunc("POST /v1/admin/staff/{id}/roles", s.wrap(s.changeRoles, "admin"))
	m.HandleFunc("POST /v1/admin/staff/{id}/enable", s.wrap(s.enableStaff, "admin"))
	m.HandleFunc("GET /v1/admin/audit", s.wrap(s.auditLog, "admin"))
}

// Match the handler's registered pattern, never a path component or a role
// supplied by a caller. A new administrative route defaults to manager only.
func permitted(role, pattern string) bool {
	if role == "manager" {
		return true
	}
	if pattern == "POST /v1/admin/announcements/distribution" || pattern == "GET /v1/admin/announcements/{article}/stats" || pattern == "GET /v1/admin/announcements/options" || pattern == "POST /v1/admin/announcements/preview" || pattern == "GET /v1/admin/announcements" || pattern == "POST /v1/admin/announcements" {
		return role == "publisher" || role == "support"
	}
	if pattern == "POST /v1/admin/support/check-links" {
		return role == "support" || role == "publisher"
	}
	if role == "support" {
		switch pattern {
		case "GET /v1/admin/members/{id}/traffic", "GET /v1/admin/catalog", "GET /v1/admin/content/notice", "GET /v1/admin/content", "POST /v1/admin/content", "POST /v1/admin/members/search", "POST /v1/admin/members/{id}/manage", "GET /v1/admin/members/{id}/activity", "GET /v1/admin/members/{id}/entitlements", "POST /v1/admin/lookup", "POST /v1/admin/members/batch":
			return true
		}
	}
	switch pattern {
	case "GET /v1/admin/alerts/{id}", "POST /v1/admin/alerts/search", "POST /v1/admin/tasks/search", "GET /v1/admin/tasks/{id}", "GET /v1/admin/alerts", "POST /v1/admin/alerts/{id}/ack":
		return role == "ops" || role == "publisher"
	case "POST /v1/admin/session/renew", "GET /v1/admin/navigation", "POST /v1/admin/workbench", "GET /v1/admin/me", "POST /v1/admin/logout":
		return true
	case "GET /v1/admin/orders/{id}/history", "POST /v1/admin/orders/assign", "POST /v1/admin/orders/{id}/cancel", "POST /v1/admin/orders/{id}/complete", "POST /v1/admin/orders/search", "GET /v1/admin/refunds", "POST /v1/admin/refunds/search", "GET /v1/admin/reconcile/channels", "POST /v1/admin/reconcile", "GET /v1/admin/summary", "POST /v1/admin/withdrawals/search", "POST /v1/admin/withdrawals/{id}", "POST /v1/admin/withdrawals/{id}/payment", "GET /v1/admin/withdrawals", "GET /v1/admin/withdrawals/{id}", "POST /v1/admin/ledger":
		return role == "finance"
	case "POST /v1/admin/invitation-links", "GET /v1/admin/referral-overview", "POST /v1/admin/promoters", "POST /v1/admin/promoters/update", "POST /v1/admin/referral-rewards", "GET /v1/admin/gift-batches", "POST /v1/admin/gift-batches", "POST /v1/admin/gift-batches/export", "POST /v1/admin/gift-batches/history", "POST /v1/admin/gift-batches/cards", "GET /v1/admin/promotions", "POST /v1/admin/promotions", "GET /v1/admin/coupon-templates", "POST /v1/admin/coupon-templates", "POST /v1/admin/coupon-templates/revoke", "POST /v1/admin/coupon-templates/impact", "POST /v1/admin/marketing/trial", "POST /v1/admin/marketing/quote", "POST /v1/admin/plans/remove", "POST /v1/admin/plans/sort", "POST /v1/admin/members/batch", "GET /v1/admin/access-groups", "POST /v1/admin/access-groups", "POST /v1/admin/plans/switch", "POST /v1/admin/plans/save", "POST /v1/admin/plans/edit", "POST /v1/admin/members/search", "GET /v1/admin/members/{id}/activity", "GET /v1/admin/members/{id}/entitlements", "POST /v1/admin/members/{id}/manage", "POST /v1/admin/accounts", "POST /v1/admin/lookup", "POST /v1/admin/benefits", "POST /v1/admin/coupons", "POST /v1/admin/gifts", "POST /v1/admin/campaigns/preview", "POST /v1/admin/campaigns/issue", "POST /v1/admin/campaigns/search", "GET /v1/admin/campaigns", "POST /v1/admin/plans", "POST /v1/admin/products", "POST /v1/admin/campaigns/price", "GET /v1/admin/plans/{id}/lines", "POST /v1/admin/plans/{id}/lines", "POST /v1/admin/marketing", "GET /v1/admin/referral-policy", "POST /v1/admin/referral-policy":
		return role == "operator"
	case "GET /v1/admin/catalog":
		return role == "operator" || role == "finance"
	case "POST /v1/admin/front-pools/sort", "POST /v1/admin/lines/sort", "GET /v1/admin/lines/{id}/removal", "POST /v1/admin/lines/{id}/remove", "GET /v1/admin/agents/{id}/removal", "POST /v1/admin/agents/{id}/remove",
		"GET /v1/admin/maintenance", "GET /v1/admin/maintenance/batch/{batch}", "POST /v1/admin/maintenance/preview", "POST /v1/admin/maintenance/apply", "POST /v1/admin/maintenance/{id}/cancel", "GET /v1/admin/routes/gtm", "GET /v1/admin/routes/paths", "POST /v1/admin/routes/{id}/switch", "GET /v1/admin/routes/traffic", "GET /v1/admin/machines/{id}/samples", "GET /v1/admin/machines/{id}/samples/{span}", "GET /v1/admin/machines/{id}/onboarding", "POST /v1/admin/routes/{id}/diagnose", "POST /v1/admin/egress/import", "GET /v1/admin/proxies", "POST /v1/admin/proxies/save", "POST /v1/admin/proxies/{id}/remove", "POST /v1/admin/proxies/{id}/probe", "GET /v1/admin/egress", "POST /v1/admin/egress/{id}/simulate", "POST /v1/admin/egress/save", "POST /v1/admin/egress/{id}/remove", "POST /v1/admin/routes/batch/preview", "POST /v1/admin/routes/batch/apply", "GET /v1/admin/front-pools/sync", "POST /v1/admin/front-pools/{id}/sync", "POST /v1/admin/line-groups/layout", "POST /v1/admin/line-groups/batch/preview", "POST /v1/admin/line-groups/batch/publish", "GET /v1/admin/line-groups", "POST /v1/admin/line-groups/save", "POST /v1/admin/line-groups/{id}/preview", "POST /v1/admin/line-groups/{id}/publish", "POST /v1/admin/line-groups/{id}/remove", "GET /v1/admin/front-pools", "POST /v1/admin/front-pools/save", "POST /v1/admin/front-pools/{id}/remove", "POST /v1/admin/routes/preview", "POST /v1/admin/routes/apply", "POST /v1/admin/routes/{id}/archive", "POST /v1/admin/routes/{id}/cancel", "GET /v1/admin/routes", "GET /v1/admin/forwards", "POST /v1/admin/forwards", "POST /v1/admin/forwards/remove", "GET /v1/admin/machines", "POST /v1/admin/machines/prepare", "POST /v1/admin/machines/{id}/discard", "POST /v1/admin/machines/invite", "GET /v1/admin/enrollment-origin", "POST /v1/admin/machines/{id}/change", "POST /v1/admin/machines/{id}/archive", "GET /v1/admin/operational-counts", "GET /v1/admin/network", "POST /v1/admin/lines/{id}/settings", "GET /v1/admin/deployments/{id}",
		"POST /v1/admin/deployments/preview", "POST /v1/admin/deployments/apply", "POST /v1/admin/enrollments/{id}/cancel",
		"POST /v1/admin/quick-fronts", "POST /v1/admin/quick-exits", "POST /v1/admin/enrollments", "POST /v1/admin/deployments", "GET /v1/admin/paths", "POST /v1/admin/paths", "GET /v1/admin/fleet", "POST /v1/admin/lines",
		deskPattern, "POST /v1/admin/cloud-references", "GET /v1/admin/cloud-hosts", "POST /v1/admin/cloud-hosts/{id}", "GET /v1/admin/cloud/inventory", "POST /v1/admin/cloud/accounts", "POST /v1/admin/cloud/expenses", "GET /v1/admin/cloud/costs/{month}", "POST /v1/admin/cloud/change/preview", "POST /v1/admin/cloud/change/apply", "POST /v1/admin/cloud/{id}/mirror",
		"POST /v1/admin/cloud/preview", "POST /v1/admin/cloud/confirm", "POST /v1/admin/cloud/link", "GET /v1/admin/cloud", "POST /v1/admin/cloud/{id}/reconcile", "POST /v1/admin/notices/{id}/retry":
		return role == "ops"
	case "POST /v1/admin/site/history/{page}/{locale}", "POST /v1/admin/releases/compare", "GET /v1/admin/releases/links", "GET /v1/admin/releases/studio", "POST /v1/admin/releases/history", "POST /v1/admin/releases/exceptions", "POST /v1/admin/releases/config-history", "POST /v1/admin/releases/apply", "GET /v1/admin/site", "POST /v1/admin/releases/preview", "GET /v1/admin/releases", "GET /v1/admin/releases/downloads", "POST /v1/admin/releases", "GET /v1/admin/content/guide-order", "POST /v1/admin/content/guide-order", "GET /v1/admin/content/guide-categories", "POST /v1/admin/content/guide-categories", "POST /v1/admin/content/guides/search", "GET /v1/admin/content/guides/{id}/references", "GET /v1/admin/content/guide", "GET /v1/admin/content/notice", "GET /v1/admin/content", "POST /v1/admin/content":
		return role == "publisher"
	case "POST /v1/admin/support/{id}/case", "GET /v1/admin/support/events", "POST /v1/admin/support/queue", "POST /v1/admin/support/{id}/preview", "POST /v1/admin/support/{id}/context", "POST /v1/admin/support/{id}/history", "POST /v1/admin/support/{id}/handback", "POST /v1/admin/support/{id}/summary", "GET /v1/admin/support/targets", "POST /v1/admin/support/{id}/transfer", "POST /v1/admin/support/heartbeat", "GET /v1/admin/inbox/telegram", "POST /v1/admin/inbox/telegram/link", "POST /v1/admin/inbox/telegram/unlink", "GET /v1/admin/inbox", "POST /v1/admin/inbox/list", "POST /v1/admin/inbox/receipt", "GET /v1/admin/inbox/preferences", "POST /v1/admin/inbox/preferences", "GET /v1/admin/support/duty", "POST /v1/admin/support/duty", "POST /v1/admin/support/presence",
		"GET /v1/admin/support/push/status", "POST /v1/admin/support/push/register", "POST /v1/admin/support/push/presence", "POST /v1/admin/support/push/unregister",
		"GET /v1/admin/support/ai/knowledge", "GET /v1/admin/support/ai/documents/{id}", "POST /v1/admin/support/ai/retrieve", "GET /v1/admin/support/ai/options", "POST /v1/admin/support/ai/draft",
		"GET /v1/admin/support/reply-categories", "POST /v1/admin/support/reply-categories", "GET /v1/admin/support/replies", "POST /v1/admin/support/replies/search", "POST /v1/admin/support/snippets", "POST /v1/admin/support/replies", "POST /v1/admin/support/draft", "GET /v1/admin/support", "POST /v1/admin/support/{id}/claim", "POST /v1/admin/support/{id}/close", "POST /v1/admin/support/{id}/release",
		"POST /v1/admin/support/{id}/assist", "POST /v1/admin/support/{id}/diagnose", "POST /v1/admin/support/{id}/refresh", "POST /v1/admin/support/messages",
		"POST /v1/admin/support/send", "POST /v1/admin/support/read", "GET /v1/admin/support/files/{id}", "POST /v1/admin/support/suggest":
		return role == "support"
	}
	return false
}
func (s *Server) operator(q *request, token string) error {
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.Admin)) == 1 && len(token) >= 32 {
		if s.BootstrapManagerOnly {
			var retired bool
			if err := s.DB.QueryRow(q, "SELECT EXISTS(SELECT FROM panel_first_login)").Scan(&retired); err != nil {
				return err
			}
			if retired {
				return unauthorized
			}
		}
		q.staff = api.Staff{ID: "bootstrap", Name: "部署管理员", Role: "manager", Roles: []string{"manager"}, Enabled: true}
	} else {
		e := s.DB.QueryRow(q, `SELECT s.id,s.name,s.role,s.email,s.enabled,array_prepend(s.role,s.extra_roles),s.revision,s.pending_review,t.public_key,
 s.seat_only AND s.role<>'manager',coalesce(d.supervisor AND d.seat_enabled,false),NOT coalesce(d.seat_enabled,true),coalesce(d.capabilities,'{profile,orders,ai,diagnose,transfer}')
 FROM staff_sessions t JOIN staff s ON t.staff_id=s.id LEFT JOIN notification_duty d ON d.staff_id=s.id
 LEFT JOIN accounts a ON a.id=s.account_id
 WHERE s.enabled AND (NOT $3 OR (a.id IS NOT NULL AND (s.role='manager' OR (s.role='support' AND s.employee)))) AND t.digest=$1 AND t.expires>$2 AND (a.id IS NULL OR (NOT a.suspended AND a.closed_at=0))
 AND (NOT s.seat_only OR s.role='manager' OR coalesce(d.seat_enabled,true))`, q.token, time.Now().Unix(), s.BootstrapManagerOnly).Scan(&q.staff.ID, &q.staff.Name, &q.staff.Role, &q.staff.Email, &q.staff.Enabled, &q.staff.Roles, &q.staff.Revision, &q.staff.PendingReview, &q.key, &q.seatOnly, &q.supervisor, &q.seatDisabled, &q.seatCaps)
		if e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				q.w.Header().Set("X-FCP-Session", "expired")
			}
			return e
		}
		// The panel uses member switches. Legacy provisioning tools may still
		// exercise the old role model outside the deployed panel.
		if s.BootstrapManagerOnly {
			if q.staff.Role != "manager" && q.staff.Role != "support" {
				return forbidden
			}
			q.staff.Roles = []string{q.staff.Role}
			q.seatOnly = q.staff.Role == "support"
			q.supervisor = q.staff.Role == "manager"
			q.seatCaps = defaultSeatCapabilities
		}
		if e = s.proof(q, q.key, token); e != nil {
			return e
		}
	}
	if (q.staff.ID != "bootstrap" || (s.BootstrapManagerOnly && q.r.Pattern != "POST /v1/admin/staff")) && q.r.Method == "POST" && strings.HasPrefix(q.r.Pattern, "POST /v1/admin/staff") {
		return forbidden
	}
	if !q.seatPermitted() || !slices.ContainsFunc(q.staff.Roles, func(role string) bool { return permitted(role, q.r.Pattern) }) {
		if e := s.auditStart(q, "denied"); e != nil {
			return e
		}
		return forbidden
	}
	return nil
}

func (q *request) seatCan(action string) bool {
	return q.staff.HasRole("manager") || slices.Contains(q.seatCaps, action)
}

// Keep the limited identity out of member, billing and publishing actions,
// even when a client calls the underlying endpoint directly.
func (q *request) seatPermitted() bool {
	p := q.r.Pattern
	if q.seatDisabled && strings.Contains(p, "/admin/support") && !q.staff.HasRole("manager") {
		return p == "GET /v1/admin/support/duty" || p == "POST /v1/admin/support/push/unregister"
	}
	switch p {
	case "POST /v1/admin/support/{id}/handback", "POST /v1/admin/support/{id}/summary", "POST /v1/admin/support/ai/draft", "POST /v1/admin/support/draft":
		if !q.seatCan("ai") {
			return false
		}
	case "POST /v1/admin/support/{id}/assist", "POST /v1/admin/support/{id}/diagnose", "POST /v1/admin/support/{id}/refresh":
		if !q.seatCan("diagnose") {
			return false
		}
	case "GET /v1/admin/support/targets", "POST /v1/admin/support/{id}/transfer":
		if !q.seatCan("transfer") {
			return false
		}
	}
	if !q.seatOnly {
		return true
	}
	switch p {
	case "POST /v1/admin/session/renew", "GET /v1/admin/navigation", "POST /v1/admin/workbench", "GET /v1/admin/me", "POST /v1/admin/logout":
		return true
	case "POST /v1/admin/support/replies", "POST /v1/admin/support/reply-categories":
		return false
	}
	// permitted() also checks the exact method and registered route.
	return strings.Contains(p, "/admin/support") || strings.Contains(p, "/admin/inbox")
}
func (s *Server) auditStart(q *request, outcome string) error {
	target := q.r.PathValue("id")
	if q.r.Pattern == deskPattern {
		target = strings.ReplaceAll(target, ".", "-")
	}
	if !shortName.MatchString(target) {
		target = ""
	}
	q.auditID = id()
	q.w.Header().Set("X-FCP-Request", q.auditID)
	_, e := s.DB.Exec(q, "INSERT INTO audit_events(id,actor,role,action,target,outcome) VALUES($1,$2,$3,$4,$5,$6)", q.auditID, q.staff.ID, strings.Join(q.staff.Roles, ","), q.r.Pattern, target, outcome)
	return e
}
func (s *Server) auditDone(q *request, err error) error {
	result := "ok"
	if err != nil {
		result = "failed"
	}
	// Finish the audit even when the client disconnects after committing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q), 3*time.Second)
	defer cancel()
	_, e := s.DB.Exec(ctx, "UPDATE audit_events SET outcome=$2,task=$3 WHERE id=$1", q.auditID, result, q.task)
	return e
}
func (s *Server) auditLog(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT id,floor(extract(epoch FROM occurred))::bigint,actor,role,action,target,outcome,reason FROM audit_events ORDER BY occurred DESC LIMIT 200")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Audit])
}

func validRole(role string) bool {
	switch role {
	case "manager", "operator", "finance", "ops", "support", "publisher":
		return true
	}
	return false
}
func (s *Server) addStaff(q *request) (any, error) {
	var v api.StaffWrite
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) < 12 || len(v.Password) > 72 || strings.TrimSpace(v.Name) == "" || len(v.Name) > 90 {
		return nil, bad
	}
	if v.Roles == nil {
		v.Roles = []string{v.Role}
	} else if v.Role != "" {
		return nil, bad
	}
	if !normalizeRoles(v.Roles) || s.BootstrapManagerOnly && (len(v.Roles) != 1 || v.Roles[0] != "manager") {
		return nil, bad
	}
	key, e := bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	v.Email = email(v.Email)
	r := api.Staff{ID: id(), Email: v.Email, Name: strings.TrimSpace(v.Name), Role: v.Roles[0], Roles: v.Roles, Revision: 1, Enabled: true}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if s.BootstrapManagerOnly {
			if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381145)"); e != nil {
				return e
			}
			var retired bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM panel_first_login)").Scan(&retired); e != nil {
				return e
			}
			if retired {
				return unauthorized
			}
		}
		_, e := tx.Exec(q, "INSERT INTO staff(id,email,name,role,secret,extra_roles) VALUES($1,$2,$3,$4,$5,$6)", r.ID, r.Email, r.Name, r.Role, key, r.Roles[1:])
		if e != nil {
			return e
		}
		if r.Role == "manager" || r.Role == "support" {
			if _, e = tx.Exec(q, "INSERT INTO plans(id,name,device_limit,quota) VALUES('未开通','未开通',3,1) ON CONFLICT DO NOTHING"); e != nil {
				return e
			}
			if _, e = tx.Exec(q, "INSERT INTO accounts(id,email,secret,plan_id,expires,registered_at,member_no) VALUES($1,$2,$3,'未开通',0,extract(epoch FROM now())::bigint,next_public_member_no())", r.ID, r.Email, key); e != nil {
				return e
			}
			if _, e = tx.Exec(q, "UPDATE staff SET account_id=$1,employee=(role='support') WHERE id=$1", r.ID); e != nil {
				return e
			}
		}
		_, e = tx.Exec(q, "UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1", q.auditID, r.ID, strings.Join(r.Roles, ","))
		return e
	})
	return r, e
}
func (s *Server) listStaff(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT "+staffFields+" FROM staff ORDER BY email")
	if e != nil {
		return nil, e
	}
	// Only the authenticated profile includes an avatar.
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Staff, error) {
		var member api.Staff
		err := row.Scan(&member.ID, &member.Email, &member.Name, &member.Role, &member.Enabled, &member.Roles, &member.Revision, &member.PendingReview)
		return member, err
	})
}

const staffFields = "id,email,name,role,enabled,array_prepend(role,extra_roles),revision,pending_review"

func normalizeRoles(roles []string) bool {
	if len(roles) < 1 || len(roles) > 6 {
		return false
	}
	for i, r := range roles {
		if !validRole(r) || slices.Contains(roles[:i], r) {
			return false
		}
	}
	// Keep manager as primary so recovery and older binaries still find it.
	if i := slices.Index(roles, "manager"); i > 0 {
		roles[0], roles[i] = roles[i], roles[0]
	}
	return true
}
func (s *Server) disableStaff(q *request) (any, error) {
	return s.updateStaff(q, "disable", api.StaffRoles{})
}
func (s *Server) enableStaff(q *request) (any, error) {
	return s.updateStaff(q, "enable", api.StaffRoles{})
}
func (s *Server) changeRoles(q *request) (any, error) {
	var in api.StaffRoles
	if q.decode(&in) != nil || in.Revision < 1 || !normalizeRoles(in.Roles) {
		return nil, bad
	}
	return s.updateStaff(q, "roles", in)
}
func (s *Server) updateStaff(q *request, action string, in api.StaffRoles) (any, error) {
	uid := q.r.PathValue("id")
	if uid == q.staff.ID && action != "roles" {
		return nil, forbidden
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381118)"); e != nil {
			return e
		}
		if q.staff.ID != "bootstrap" {
			var valid bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM staff WHERE id=$1 AND enabled AND role='manager')", q.staff.ID).Scan(&valid); e != nil {
				return e
			}
			if !valid {
				return forbidden
			}
		}
		var old api.Staff
		if e := tx.QueryRow(q, "SELECT "+staffFields+" FROM staff WHERE id=$1 FOR UPDATE", uid).Scan(&old.ID, &old.Email, &old.Name, &old.Role, &old.Enabled, &old.Roles, &old.Revision, &old.PendingReview); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return bad
			}
			return e
		}
		next := old
		switch action {
		case "roles":
			if in.Revision != old.Revision {
				return conflict
			}
			next.Roles, next.Role, next.PendingReview = in.Roles, in.Roles[0], false
			if uid == q.staff.ID && next.Role != "manager" {
				return forbidden
			}
		case "enable":
			next.Enabled = true
		case "disable":
			next.Enabled = false
		default:
			return bad
		}
		if old.Role == "manager" && old.Enabled && (next.Role != "manager" || !next.Enabled) {
			var other bool
			if e := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM staff WHERE id<>$1 AND role='manager' AND enabled)", uid).Scan(&other); e != nil {
				return e
			}
			if !other {
				return forbidden
			}
		}
		if _, e := tx.Exec(q, "UPDATE staff SET role=$2,extra_roles=$3,enabled=$4,pending_review=$5,revision=revision+1 WHERE id=$1", uid, next.Role, next.Roles[1:], next.Enabled, next.PendingReview); e != nil {
			return e
		}
		if old.HasRole("ops") && (!next.Enabled || !next.HasRole("ops")) {
			if err := cancelUnsent(q, tx, uid); err != nil {
				return err
			}
		}
		if !next.Enabled || !next.HasRole("support") {
			if _, e := tx.Exec(q, "UPDATE support_threads SET assigned=NULL WHERE assigned=$1", uid); e != nil {
				return e
			}
			if _, e := tx.Exec(q, "DELETE FROM support_permissions WHERE staff_id=$1", uid); e != nil {
				return e
			}
		}
		if !next.Enabled {
			if _, e := tx.Exec(q, "DELETE FROM staff_sessions WHERE staff_id=$1", uid); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET reason=$2 WHERE id=$1", q.auditID, strings.Join(old.Roles, ",")+" → "+strings.Join(next.Roles, ","))
		return e
	})
	return api.Result{OK: true}, err
}
func (s *Server) renewStaff(q *request) (any, error) {
	now := time.Now().Unix()
	var expires int64
	err := s.DB.QueryRow(q, `UPDATE staff_sessions SET expires=greatest(expires,least(renew_until,$2::bigint+86400))
 WHERE digest=$1 AND expires>$2 AND staff_id=$3 RETURNING expires`, q.token, now, q.staff.ID).Scan(&expires)
	return map[string]int64{"expires": expires}, err
}

const deskSessionTTL = 30 * 24 * time.Hour

func (s *Server) staffLogin(q *request) (any, error) {
	var v struct {
		api.Login
		Remember bool `json:"remember"`
		Browser  bool `json:"browser"`
		DeskApp  bool `json:"desk_app"`
	}
	if q.decode(&v) != nil || email(v.Email) == "" || len(v.Password) > 72 {
		return nil, bad
	}
	if e := s.proof(q, v.Public, ""); e != nil {
		return nil, e
	}
	var r api.StaffAuth
	var hash []byte
	u := &r.Staff
	e := s.DB.QueryRow(q, "SELECT "+staffFields+",secret FROM staff WHERE email=$1 AND enabled AND (NOT $2 OR (account_id IS NOT NULL AND (role='manager' OR (role='support' AND employee)))) AND NOT EXISTS(SELECT FROM accounts a WHERE a.id=staff.account_id AND (a.suspended OR a.closed_at<>0)) AND (NOT seat_only OR role='manager' OR NOT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=staff.id AND NOT d.seat_enabled))", email(v.Email), s.BootstrapManagerOnly).Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Enabled, &u.Roles, &u.Revision, &u.PendingReview, &hash)
	if errors.Is(e, pgx.ErrNoRows) {
		bcrypt.GenerateFromPassword([]byte(v.Password), bcrypt.DefaultCost)
		return nil, unauthorized
	}
	if e != nil {
		return nil, e
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(v.Password)) != nil {
		return nil, unauthorized
	}
	r.Token = id()
	now := time.Now()
	r.Expires = now.Add(2 * time.Hour).Unix()
	var limit int64
	if v.DeskApp {
		if v.Browser || v.Remember {
			return nil, bad
		}
		if !u.HasRole("support") {
			return nil, forbidden
		}
		r.Expires = now.Add(deskSessionTTL).Unix()
	} else if v.Browser {
		limit = now.Add(7 * 24 * time.Hour).Unix()
		r.Expires = now.Add(24 * time.Hour).Unix()
		if v.Remember {
			r.Expires = limit
		}
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if s.BootstrapManagerOnly && u.Role == "manager" && !v.DeskApp {
			if _, err := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381145)"); err != nil {
				return err
			}
			if _, err := tx.Exec(q, "INSERT INTO panel_first_login(singleton) VALUES(true) ON CONFLICT DO NOTHING"); err != nil {
				return err
			}
		}
		tag, e := tx.Exec(q, `INSERT INTO staff_sessions(digest,staff_id,public_key,expires,renew_until,desk_app)
    SELECT $1,id,$2,$3,$7,$8 FROM staff WHERE id=$4 AND enabled AND secret=$5 AND revision=$6 FOR SHARE`, api.Hash([]byte(r.Token)), v.Public, r.Expires, u.ID, hash, u.Revision, limit, v.DeskApp)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return unauthorized
		}
		_, e = tx.Exec(q, "INSERT INTO audit_events(id,actor,role,action,outcome) VALUES($1,$2,$3,$4,'ok')", id(), u.ID, strings.Join(u.Roles, ","), q.r.Pattern)
		return e
	})
	return r, e
}
func (s *Server) staffLogout(q *request) (any, error) {
	_, e := s.DB.Exec(q, "DELETE FROM staff_sessions WHERE digest=$1", q.token)
	return api.Result{OK: true}, e
}

// Serialize administrative enqueues with reassignment. Queued work can be
// cancelled, but already dispatched commands must still report their receipts.
func lockOperationsSeat(q *request, tx pgx.Tx) error {
	if q.staff.ID == "bootstrap" {
		return nil
	}
	var allowed bool
	err := tx.QueryRow(q, `SELECT enabled AND (role IN ('ops','manager') OR 'ops'=ANY(extra_roles)) FROM staff WHERE id=$1 FOR SHARE`, q.staff.ID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !allowed {
		return forbidden
	}
	return err
}
func cancelUnsent(q *request, tx pgx.Tx, uid string) error {
	if _, err := tx.Exec(q, `UPDATE maintenance_tasks t SET state='cancelled',reason='permission_revoked',finished=now()
 FROM maintenance_batches b WHERE t.batch=b.id AND b.actor=$1 AND t.state='queued'`, uid); err != nil {
		return err
	}
	_, err := tx.Exec(q, `WITH stale AS (
 UPDATE resource_jobs SET state='expired',reason='permission_revoked',updated=$2,revision=revision+1 WHERE owner=$1 AND state IN ('preview','queued')
 RETURNING id,state,updated,reason)
 INSERT INTO resource_events(job,state,at,reason) SELECT * FROM stale`, uid, time.Now().Unix())
	return err
}

func (s *Server) initialization(q *request) (any, error) {
	if q.staff.Role != "manager" || q.staff.ID == "bootstrap" {
		return nil, forbidden
	}
	var snapshot string
	var failed bool
	err := s.DB.QueryRow(q, "SELECT snapshot,failed FROM panel_first_login").Scan(&snapshot, &failed)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{"enabled": false}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"enabled": true, "snapshot": snapshot, "failed": failed}, nil
}
