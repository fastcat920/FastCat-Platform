package control

import (
	"encoding/json"
	"net/http"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// The website and self-service applications share the wallet, profile and store.
// A browser never needs a VPN enrollment, network document or session key.
func (s *Server) webRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/public/features", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var enabled bool
		if err := s.DB.QueryRow(r.Context(), epayEnabled).Scan(&enabled); err != nil {
			sendError(w, err)
			return
		}
		cfg, err := s.readSignup(r.Context(), s.DB)
		if err != nil {
			sendError(w, err)
			return
		}
		fields := map[string]any{"signup": cfg.Enabled, "invite_required": cfg.Invite, "verify_email": cfg.Verify, "payments": enabled || s.BeginPayment != nil || s.Gateway != nil, "simulation": s.Simulation}
		if r.Header.Get("X-FCP-Platform") != "" {
			c, err := panelCatalog(r.Context(), s.DB)
			if err != nil {
				sendError(w, err)
				return
			}
			fields["client_releases"] = c
		}
		_ = json.NewEncoder(w).Encode(fields)
	})
	m.HandleFunc("GET /v1/web/overview", s.wrap(s.overview, "user"))
	m.HandleFunc("POST /v1/admin/orders/{id}/cancel", s.wrap(s.adminOrderAction, "admin"))
	m.HandleFunc("POST /v1/admin/orders/{id}/complete", s.wrap(s.adminOrderAction, "admin"))
	m.HandleFunc("POST /v1/admin/orders/search", s.wrap(s.adminOrders, "admin"))
	m.HandleFunc("GET /v1/admin/summary", s.wrap(s.summary, "admin"))
	m.HandleFunc("GET /v1/admin/catalog", s.wrap(s.inventory, "admin"))
	m.HandleFunc("POST /v1/admin/lookup", s.wrap(s.lookup, "admin"))
	m.HandleFunc("GET /v1/admin/withdrawals/{id}", s.wrap(s.reviewWithdrawal, "admin"))
}

type Summary struct {
	Refunds     int64 `json:"refunds"`
	Accounts    int64 `json:"accounts"`
	Active      int64 `json:"active"`
	Devices     int64 `json:"devices"`
	Paid        int64 `json:"paid"`
	Receipts    int64 `json:"receipts"`
	Pending     int64 `json:"pending"`
	Withdrawals int64 `json:"withdrawals"`
}

func (s *Server) summary(q *request) (any, error) {
	var v Summary
	err := s.DB.QueryRow(q, `SELECT (SELECT coalesce(sum(amount),0) FROM refunds),count(*),count(*) filter(where expires>$1 and not suspended),
 (SELECT count(*) FROM devices WHERE NOT revoked),
 (SELECT count(*) FROM orders WHERE status='paid'),
 (SELECT coalesce(sum((quote->>'payable')::bigint),0) FROM orders WHERE status='paid'),
 (SELECT count(*) FROM orders WHERE status='pending'),
 (SELECT count(*) FROM withdrawals WHERE status='requested') FROM accounts`, time.Now().Unix()).Scan(&v.Refunds, &v.Accounts, &v.Active, &v.Devices, &v.Paid, &v.Receipts, &v.Pending, &v.Withdrawals)
	return v, err
}
func (s *Server) inventory(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT coalesce(p.config,jsonb_build_object('plan',l.id,'prices','[]'::jsonb)),l.name,l.device_limit,l.quota,
 coalesce(u.total,0),coalesce(u.active,0),
 (SELECT count(*) FROM effective_plan_lines b WHERE b.plan_id=l.id),
 (SELECT count(*) FROM effective_plan_lines b JOIN lines t ON t.id=b.line_id WHERE b.plan_id=l.id AND t.enabled AND t.retired_at IS NULL),
 EXISTS(SELECT FROM registration_settings r WHERE r.plan=l.id AND r.enabled AND r.days>0),`+planMembership+`,`+planVersion+`
 FROM plans l LEFT JOIN products p ON p.plan_id=l.id
 LEFT JOIN (SELECT plan_id,count(*) total,count(*) FILTER (WHERE NOT suspended AND expires>$1) active
 FROM accounts WHERE closed_at=0 GROUP BY plan_id) u ON u.plan_id=l.id
 WHERE l.id<>'未开通' ORDER BY l.display_rank,l.quota,l.id`, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	type inventoryItem struct {
		Groups  []string `json:"groups"`
		Version string   `json:"version"`
		api.CatalogItem
		Users        int64 `json:"users"`
		ActiveUsers  int64 `json:"active_users"`
		LineCount    int64 `json:"line_count"`
		EnabledLines int64 `json:"enabled_lines"`
		Signup       bool  `json:"signup"`
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (inventoryItem, error) {
		var p inventoryItem
		err := r.Scan(&p.Product, &p.Name, &p.Devices, &p.Quota, &p.Users, &p.ActiveUsers, &p.LineCount, &p.EnabledLines, &p.Signup, &p.Groups, &p.Version)
		return p, err
	})
}
func catalogRow(r pgx.CollectableRow) (api.CatalogItem, error) {
	var p api.CatalogItem
	e := r.Scan(&p.Product, &p.Name, &p.Devices, &p.Quota)
	return p, e
}
func (s *Server) lookup(q *request) (any, error) {
	var v struct {
		Email string `json:"email"`
	}
	if q.decode(&v) != nil || email(v.Email) == "" {
		return nil, bad
	}
	var result api.AccountLookup
	err := s.DB.QueryRow(q, `SELECT a.id,a.email,a.plan_id,a.expires,a.used,(p.quota+a.bonus_bytes),p.device_limit,a.period,a.reset_at,
  (SELECT COUNT(*) FROM devices WHERE account_id=a.id AND NOT revoked),a.balance,a.commission,a.member_bp,CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END,CASE WHEN a.referral_override THEN a.all_orders ELSE r.all_orders END,NOT a.referral_override
 FROM accounts a JOIN plans p ON p.id=a.plan_id CROSS JOIN referral_policy r WHERE a.email=$1`, email(v.Email)).Scan(&result.ID, &result.Email, &result.Plan, &result.Expires, &result.Used, &result.Quota, &result.Devices, &result.Period, &result.ResetAt, &result.Registered, &result.Balance, &result.Commission, &result.MemberBP, &result.ReferralBP, &result.AllOrders, &result.UseDefault)
	if err == pgx.ErrNoRows {
		return nil, api.Error{Code: "unknown_account"}
	}
	return result, err
}
func (s *Server) reviewWithdrawal(q *request) (any, error) {
	var destination string
	e := s.DB.QueryRow(q, "SELECT destination FROM withdrawals WHERE id=$1 AND status='requested'", q.r.PathValue("id")).Scan(&destination)
	if e == pgx.ErrNoRows {
		return nil, conflict
	}
	return map[string]string{"destination": destination}, e
}
