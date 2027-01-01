package control

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type fcAccount struct {
	ID, Source, Email, UUID                                                            string
	Legacy, Created, Plan, Quota, Used, Up, Next, Expires, Balance, Commission, Period int64
	Devices, Speed                                                                     int
	Product                                                                            FCBoardPlan
}

func (a fcAccount) expiry() any {
	if a.Expires == fcPermanent {
		return nil
	}
	return a.Expires
}
func (s *Server) fcAccount(ctx context.Context, uid string) (fcAccount, error) {
	var a fcAccount
	e := s.DB.QueryRow(ctx, `SELECT a.id,u.source,a.email,u.legacy_uuid,u.legacy_id,a.registered_at,coalesce(f.legacy_id,0),
    p.quota+a.bonus_bytes,a.used,
    least(a.used,coalesce(c.upstream,0)+CASE WHEN a.period=1 THEN coalesce(t.opening_upload,0) ELSE 0 END+
    coalesce((SELECT sum(trunc(coalesce(b.billed,b.up+b.down)::numeric*b.up/nullif(b.up+b.down,0)))::bigint
      FROM usage_batches b JOIN grants g ON g.id=b.grant_id JOIN sessions s ON s.digest=g.session_digest
      JOIN devices d ON d.id=s.device_id WHERE d.account_id=a.id AND g.period=a.period),0)),
    a.reset_at,a.expires,a.balance,a.commission,a.period,p.device_limit,p.bandwidth_mbps,coalesce(f.original,'{}'::jsonb)
    FROM fcboard_users u JOIN accounts a ON a.id=u.account_id JOIN account_plans p ON p.account_id=a.id
    LEFT JOIN fcboard_plans f ON f.plan_id=a.plan_id AND f.source=u.source
    LEFT JOIN fcboard_entitlements t ON t.account_id=a.id
    LEFT JOIN fcboard_counters c ON c.account_id=a.id AND c.period=a.period
    WHERE u.account_id=$1 AND NOT a.suspended AND a.closed_at=0 AND a.deleted_at=0`, uid).
		Scan(&a.ID, &a.Source, &a.Email, &a.UUID, &a.Legacy, &a.Created, &a.Plan, &a.Quota, &a.Used, &a.Up, &a.Next, &a.Expires, &a.Balance, &a.Commission, &a.Period, &a.Devices, &a.Speed, &a.Product)
	return a, e
}

func (s *Server) fcRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/v1/auth/qr/sessions", s.fcCreateQR)
	m.HandleFunc("/api/v1/auth/qr/sessions/{challenge}", s.fcUseQR)
	m.HandleFunc("POST /api/v1/auth/qr/sessions/{challenge}/ack", s.fcUseQR)
	m.HandleFunc("POST /api/v1/passport/auth/login", s.fcGatewayLogin)
	m.HandleFunc("GET /api/v1/client/subscribe", s.fcSubscribe)
	m.HandleFunc("GET /api/v2/server/config", s.fcNode)
	m.HandleFunc("GET /api/v1/server/UniProxy/config", s.fcNode)
	m.HandleFunc("GET /api/v1/server/UniProxy/user", s.fcNode)
	m.HandleFunc("POST /api/v1/server/UniProxy/push", s.fcNode)
	m.HandleFunc("POST /api/v1/server/UniProxy/alive", s.fcNode)
	m.HandleFunc("GET /api/v1/server/UniProxy/alivelist", s.fcNode)
	m.HandleFunc("GET /api/v1/guest/comm/config", func(w http.ResponseWriter, r *http.Request) {
		if !s.FCBoard.enabled() {
			w.WriteHeader(404)
			return
		}
		fcData(w, map[string]any{"gateway_urls": legacyAt(r).Gateways, "app_name": "FastCat", "app_url": s.fcMemberPortal(r), "is_email_verify": 1, "is_invite_force": 0, "is_register_close": 1})
	})
	// No generic proxy to privileged APIs. Unsupported writes must never
	// silently succeed during the transition.
	m.HandleFunc("/api/v1/user/", s.fcLegacyUser)
}
func fcJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fcData(w http.ResponseWriter, v any) { fcJSON(w, 200, map[string]any{"data": v}) }
func fcFailure(w http.ResponseWriter, status int, msg string) {
	fcJSON(w, status, map[string]string{"message": msg})
}

func fcCredential(r *http.Request) string {
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		return ""
	}
	raw := headers[0]
	if len(raw) > 7 && strings.EqualFold(raw[:7], "Bearer ") {
		raw = raw[7:]
	}
	if len(raw) < 32 || len(raw) > 4096 || strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	return raw
}

var (
	errLegacyExpired = errors.New("legacy session expired")
	errLegacyRevoked = errors.New("legacy session revoked")
)

// Old clients may disconnect VPN on an explicit terminal error. A database
// outage is not evidence of revocation, even if it happens during login.
func fcSessionFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errLegacyExpired):
		fcDGFail(w, 401, "DEVICE_SESSION_EXPIRED", "登录已过期，请重新登录")
	case errors.Is(err, errLegacyRevoked):
		fcDGFail(w, 401, "DEVICE_REVOKED", "设备授权已撤销，请重新登录")
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, unauthorized):
		fcFailure(w, 401, "请重新登录")
	default:
		fcFailure(w, 503, "暂时无法验证登录状态，请稍后重试")
	}
}
func (s *Server) fcSession(r *http.Request) (string, string, error) {
	raw := fcCredential(r)
	if raw == "" {
		return "", "", unauthorized
	}
	auth, gateway := s.FCBoard.legacyDigest(raw)
	var uid string
	var revoked, expired bool
	err := s.DB.QueryRow(r.Context(), `SELECT account_id,revoked OR exchanged_at IS NOT NULL,expires<=$2 FROM fcboard_sessions
 WHERE digest=$1 AND gateway=$3`, auth, time.Now().Unix(), gateway).Scan(&uid, &revoked, &expired)
	if err != nil {
		return "", "", err
	}
	if revoked {
		return "", "", errLegacyRevoked
	}
	if expired {
		return "", "", errLegacyExpired
	}
	return uid, auth, nil
}
func fcPlan(p FCBoardPlan, english bool) map[string]any {
	name, desc := p.Name, p.Description
	if english && p.English != "" {
		name = p.English
	}
	if english && p.DescriptionEN != "" {
		desc = p.DescriptionEN
	}
	data := map[string]any{"id": p.ID, "name": name, "content": desc, "transfer_enable": p.GiB, "device_limit": p.Devices,
		"speed_limit": p.Speed, "reset_traffic_method": p.Reset, "renew": 0, "show": 0, "sort": p.Rank}
	for period, months := range fcMonths {
		if months == 0 {
			continue
		}
		for _, price := range p.Prices {
			if price.Months == months {
				data[period] = price.Amount
			}
		}
	}
	return data
}
func fcEnglish(r *http.Request) bool {
	lang := r.URL.Query().Get("lang")
	if lang == "" {
		lang = r.Header.Get("Accept-Language")
	}
	return lang != "" && !strings.HasPrefix(strings.ToLower(lang), "zh")
}
func (s *Server) fcMemberPortal(r *http.Request) string {
	u, e := url.Parse(legacyAt(r).Member)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, "\\ ") {
		return ""
	}
	return u.String()
}
func (s *Server) fcCommerceGuide(w http.ResponseWriter, r *http.Request) {
	message := "请在会员中心或新版客户端购买、续费。"
	if fcEnglish(r) {
		message = "Use the member portal or the latest app to purchase or renew."
	}
	portal := s.fcMemberPortal(r)
	if portal != "" {
		message += " " + portal
	}
	fcJSON(w, http.StatusConflict, map[string]any{"message": message, "member_url": portal, "code": "MEMBER_PORTAL_REQUIRED"})
}
func (s *Server) fcLegacyUser(w http.ResponseWriter, r *http.Request) {
	if !s.FCBoard.enabled() {
		w.WriteHeader(404)
		return
	}
	if !s.throttle(r, "fc_api", 600) {
		fcFailure(w, 429, "请求过于频繁")
		return
	}
	uid, auth, err := s.fcSession(r)
	if err != nil {
		fcSessionFailure(w, err)
		return
	}
	a, err := s.fcAccount(r.Context(), uid)
	if err != nil {
		fcSessionFailure(w, err)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/user/")
	if path == "devices" || strings.HasPrefix(path, "devices/") || path == "logout" || path == "service-status" {
		s.fcGatewayRequest(w, r, path, a, auth)
		return
	}
	if r.Method != "GET" {
		if strings.HasPrefix(path, "order/") || path == "newPeriod" {
			s.fcCommerceGuide(w, r)
			return
		}
		fcFailure(w, 409, "请在新版客户端或会员中心办理")
		return
	}
	switch path {
	case "invite/details", "invite/ledger", "giftcard/redemptions":
		s.fcBenefitHistory(w, r, a, path)
	case "invite/fetch":
		s.fcInvitations(w, r, a)
	case "notice/fetch", "knowledge/fetch", "knowledge/getCategory", "ticket/fetch":
		s.fcReadHistory(w, r, a, path)
	case "stat/getTrafficLog":
		s.fcTrafficLog(w, r, a)
	case "comm/config":
		fcData(w, map[string]any{"currency": "CNY", "currency_symbol": "¥", "is_telegram": 0, "withdraw_close": 1, "withdraw_methods": []string{}, "deposit_bounus": []int{}})
	case "info", "getSubscribe":
		data := map[string]any{"id": a.Legacy, "email": a.Email, "uuid": a.UUID, "expired_at": a.expiry(), "created_at": a.Created,
			"device_limit": a.Devices, "speed_limit": a.Speed, "transfer_enable": a.Quota, "u": a.Up, "d": a.Used - a.Up,
			"balance": a.Balance, "commission_balance": a.Commission, "banned": 0, "plan_id": nil, "auto_renewal": 0, "is_admin": false,
			"allow_new_period": false, "new_period": map[string]any{"eligible": false}, "next_reset_at": nil, "reset_day": nil}
		if a.Plan != 0 {
			data["plan_id"] = a.Plan
			data["plan"] = fcPlan(a.Product, fcEnglish(r))
		}
		if a.Next > time.Now().Unix() {
			data["next_reset_at"] = a.Next
			data["reset_day"] = (a.Next - time.Now().Unix() + 86399) / 86400
		}
		data["gateway_urls"] = legacyAt(r).Gateways
		if path == "getSubscribe" {
			origin := ""
			if g := legacyAt(r).Gateways; len(g) > 0 {
				origin = g[0]
			}
			u, e := url.Parse(origin)
			if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.String() != "https://"+u.Host {
				fcFailure(w, 503, "订阅入口尚未核准")
				return
			}
			token, e := s.fcSubscriptionToken(r.Context(), auth)
			if e != nil {
				fcSessionFailure(w, e)
				return
			}
			data["token"] = token
			data["subscribe_url"] = origin + "/api/v1/client/subscribe?token=" + token
		}
		fcData(w, data)
	case "order/fetch", "order/check", "order/detail":
		s.fcOrders(w, r, a, path)
	case "plan/fetch", "order/getPaymentMethod":
		// Old clients have no compatible native checkout proof. The merchant
		// must opt into an audited bridge before accepting new legacy orders.
		s.fcCommerceGuide(w, r)
	default:
		fcFailure(w, 404, "请升级至新版客户端")
	}
}

func (s *Server) fcOrders(w http.ResponseWriter, r *http.Request, a fcAccount, path string) {
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		fcFailure(w, 400, "查询条件无效")
		return
	}
	for _, values := range q {
		if len(values) != 1 {
			fcFailure(w, 400, "重复条件")
			return
		}
	}
	status := -1
	if q.Has("status") {
		status, e = strconv.Atoi(q.Get("status"))
		if e != nil || status < 0 || status > 4 {
			fcFailure(w, 400, "状态无效")
			return
		}
	}
	number := ""
	if path != "order/fetch" {
		number = q.Get("trade_no")
		if !fcTrade.MatchString(number) {
			fcFailure(w, 400, "请提供订单号")
			return
		}
	}
	paged := path == "order/fetch" && (q.Get("paginate") == "1" || q.Get("paginate") == "true")
	page, size := 1, 30
	for k, field := range map[string]*int{"page": &page, "pageSize": &size} {
		if q.Has(k) {
			*field, e = strconv.Atoi(q.Get(k))
			if e != nil || *field < 1 || *field > 1000000 {
				fcFailure(w, 400, "分页参数无效")
				return
			}
		}
	}
	size = min(100, size)
	var data []map[string]any
	total := 0
	err := pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		const where = ` FROM fcboard_orders f JOIN orders o ON o.id=f.order_id
        LEFT JOIN fcboard_plans p ON p.plan_id=o.quote->>'plan'
        WHERE o.account_id=$1 AND ($2='' OR o.order_no=$2) AND ($3::int<0 OR (f.original->>'status')::int=$3)`
		if err := tx.QueryRow(r.Context(), "SELECT count(*)"+where, a.ID, number, status).Scan(&total); err != nil {
			return err
		}
		offset, limit := 0, total
		if paged {
			offset = (page - 1) * size
			limit = size
		}
		if limit > 10000 {
			return errors.New("pagination required")
		}
		rows, err := tx.Query(r.Context(), "SELECT f.original,coalesce(p.original,'{}'::jsonb)"+where+" ORDER BY o.created DESC,f.legacy_id DESC OFFSET $4 LIMIT $5", a.ID, number, status, offset, limit)
		if err != nil {
			return err
		}
		data, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
			var values map[string]any
			var plan FCBoardPlan
			if err := row.Scan(&values, &plan); err != nil {
				return nil, err
			}
			for _, k := range []string{"id", "user_id", "invite_user_id", "commission_balance", "actual_commission_balance", "commission_status", "surplus_order_ids", "callback_no"} {
				delete(values, k)
			}
			if plan.ID != 0 {
				values["plan"] = fcPlan(plan, fcEnglish(r))
			}
			return values, nil
		})
		return err
	})
	if err != nil {
		fcFailure(w, 503, "请分页查询")
		return
	}
	if path != "order/fetch" {
		if len(data) != 1 {
			fcFailure(w, 404, "找不到订单")
			return
		}
		if path == "order/check" {
			fcData(w, data[0]["status"])
		} else {
			fcData(w, data[0])
		}
	} else if paged {
		fcData(w, map[string]any{"items": data, "total": total})
	} else {
		fcData(w, data)
	}
}
