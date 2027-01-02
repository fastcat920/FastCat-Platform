package control

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
)

//go:embed store.sql
var storeSchema string

func (s *Server) storeRoutes(m *http.ServeMux) {
	s.epayRoutes(m)
	admin := func(name string, fn reply) { m.HandleFunc("POST /v1/admin/"+name, s.wrap(fn, "admin")) }
	user := func(method, path string, fn reply) { m.HandleFunc(method+" /v1/"+path, s.wrap(fn, "user")) }
	admin("invitation-links", s.invitationLinks)
	m.HandleFunc("GET /v1/admin/referral-overview", s.wrap(s.referralOverview, "admin"))
	admin("promoters", s.promoterList)
	admin("promoters/update", s.promoterEdit)
	admin("referral-rewards", s.adminRewards)
	user("GET", "wallet/rewards", s.myRewards)
	admin("products", s.setProduct)
	admin("order-policy", s.orderPolicy)
	m.HandleFunc("GET /v1/admin/order-policy", s.wrap(s.orderPolicy, "admin"))
	admin("benefits", s.setBenefits)
	admin("coupons", s.award)
	admin("gifts", s.issueGift)
	admin("withdrawals/search", s.staffWithdrawals)
	admin("withdrawals/{id}", s.decide)
	admin("withdrawals/{id}/payment", s.paymentRecord)
	m.HandleFunc("GET /v1/admin/withdrawals", s.wrap(s.withdrawalList, "admin"))
	m.HandleFunc("POST /v1/payments/callback", s.wrap(s.payment, "payment"))
	user("GET", "store", s.catalog)
	m.HandleFunc("GET /v1/public/store", s.wrap(s.publicCatalog, "public"))
	user("POST", "wallet/invites", s.invitePage)
	user("POST", "store/quote", s.quote)
	user("POST", "orders", s.checkout)
	user("GET", "orders", s.orders)
	user("GET", "orders/{id}/older", s.orders)
	user("GET", "orders/{id}", s.order)
	user("POST", "orders/{id}/cancel", s.cancelOrder)
	user("POST", "orders/{id}/pay", s.startPayment)
	user("GET", "coupons", s.coupons)
	user("GET", "wallet", s.wallet)
	user("GET", "wallet/history", s.ledger)
	user("POST", "wallet/redeem", s.redeemGift)
	user("POST", "wallet/transfer", s.transfer)
	user("POST", "wallet/withdraw", s.withdraw)
	user("GET", "wallet/withdrawals", s.withdrawalList)
	user("POST", "account/advance", s.advance)
}
func (s *Server) setProduct(q *request) (any, error) {
	var p api.Product
	if q.decode(&p) != nil {
		return nil, bad
	}
	p.NameEN = strings.TrimSpace(p.NameEN)
	p.DescriptionEN = strings.TrimSpace(p.DescriptionEN)
	subscriptionPrices(&p)
	if !shortName.MatchString(p.Plan) || !pricing.ProductValid(p) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		_, e := tx.Exec(q, `INSERT INTO products(plan_id,config) VALUES ($1,$2) ON CONFLICT(plan_id) DO UPDATE SET config=$2,updated_at=now()`, p.Plan, p)
		return e
	})
	return p, e
}
func (s *Server) setBenefits(q *request) (any, error) {
	var b api.Benefits
	if q.decode(&b) != nil || email(b.Email) == "" || b.MemberBP < 0 || b.MemberBP > 10000 || b.ReferralBP < 0 || b.ReferralBP > 10000 {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, "UPDATE accounts SET promoter_revision=promoter_revision+1,member_bp=$1,referral_bp=$2,all_orders=$3,referral_override=NOT $5 WHERE email=$4", b.MemberBP, b.ReferralBP, b.AllOrders, email(b.Email), b.UseDefault)
	if e == nil && tag.RowsAffected() == 0 {
		return nil, api.Error{Code: "unknown_account"}
	}
	return api.Result{OK: true}, e
}
func (s *Server) award(q *request) (any, error) {
	var v api.Award
	if q.decode(&v) != nil || email(v.Email) == "" || v.Coupon.ID == "-" || !shortName.MatchString(v.Coupon.ID) || !pricing.CouponValid(v.Coupon) {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `WITH awarded AS (INSERT INTO coupons(id,account_id,data,awarded_at)
 SELECT $1,a.id,$2,$5 FROM accounts a WHERE a.email=$3 AND ($4='' OR EXISTS(SELECT 1 FROM plans WHERE id=$4)) RETURNING id,account_id)
 INSERT INTO marketing_events(account_id,topic,reference,title,body,created)
 SELECT account_id,'coupon',id,'收到优惠券',$6,$5 FROM awarded`, v.Coupon.ID, v.Coupon, email(v.Email), v.Coupon.Plan, time.Now().Unix(), v.Coupon.Title)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, api.Error{Code: "unknown_account_or_plan"}
	}
	return api.Result{OK: true}, e
}
func (s *Server) coupons(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT data,reserved IS NOT NULL,used IS NOT NULL,voided_at>0 FROM coupons WHERE account_id=$1 ORDER BY awarded_at DESC,id", q.account)
	if e != nil {
		return nil, e
	}
	now := time.Now().Unix()
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.WalletCoupon, error) {
		var c api.WalletCoupon
		var held, used, voided bool
		if e := r.Scan(&c.Coupon, &held, &used, &voided); e != nil {
			return c, e
		}
		switch {
		case voided:
			c.State = "void"
		case used:
			c.State = "used"
		case held:
			c.State = "reserved"
		case now < c.From:
			c.State = "pending"
		case now >= c.Until:
			c.State = "expired"
		default:
			c.State = "available"
		}
		return c, nil
	})
}
func customerStatus(q *request, tx pgx.Tx) (pricing.Status, error) {
	st := pricing.Status{Account: q.account}
	e := tx.QueryRow(q, `SELECT plan_id,expires,period,balance,carried_balance,member_bp,EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND status='paid' AND quote->>'action'='purchase' AND (quote->>'final')::bigint>0) FROM accounts WHERE id=$1 AND NOT suspended`, q.account).Scan(&st.Plan, &st.Expires, &st.Period, &st.Balance, &st.Carried, &st.MemberBP, &st.Purchased)
	if e != nil {
		return st, e
	}
	return st, nil
}
func customerCoupons(q *request, tx pgx.Tx, now int64) ([]api.Coupon, error) {
	rows, err := tx.Query(q, "SELECT data FROM coupons WHERE account_id=$1 AND voided_at=0 AND used IS NULL AND reserved IS NULL AND (data->>'until')::bigint>$2 AND (data->>'from')::bigint<=$2", q.account, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[api.Coupon])
}

func lockAccount(q *request, tx pgx.Tx, uid string) error {
	var id string
	return tx.QueryRow(q, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", uid).Scan(&id)
}
func checkoutQuote(st pricing.Status, p api.CatalogItem, v api.Cart, now int64) (api.Quote, error) {
	quote, err := pricing.Build(st, p, v, now)
	if err != nil {
		return api.Quote{}, err
	}
	if v.Action != "deposit" && st.Plan == v.Plan && st.Expires > now {
		quote.PreviousUntil = st.Expires
	}
	if v.Action == "purchase" {
		quote.EstimatedUntil = shift(max(now, quote.PreviousUntil), v.Months)
		if quote.Bonus != nil {
			quote.EstimatedUntil = withBonus(quote.EstimatedUntil, *quote.Bonus)
		}
	}

	return quote, nil
}
func priceInputs(q *request, tx pgx.Tx, v api.Cart, now, at int64) (pricing.Status, api.CatalogItem, error) {
	var p api.CatalogItem
	st, e := customerStatus(q, tx)
	if e != nil {
		return st, p, e
	}
	if v.Action != "deposit" {
		e = tx.QueryRow(q, `SELECT config,l.name,l.device_limit,l.quota,l.bandwidth_mbps FROM products p JOIN plans l ON p.plan_id=l.id WHERE l.id=$1 FOR SHARE OF p,l`, v.Plan).Scan(&p.Product, &p.Name, &p.Devices, &p.Quota, &p.Bandwidth)
		if errors.Is(e, pgx.ErrNoRows) {
			return st, p, pricing.Unavailable
		}
		if e != nil {
			return st, p, e
		}
		if v.Action == "purchase" {
			st.Promotions, e = activePromotions(q, tx, q.account, now, true)
			if e != nil {
				return st, p, e
			}
		}
		st.Coupons, e = customerCoupons(q, tx, now)
		if e != nil {
			return st, p, e
		}
		if v.Action == "purchase" {
			if e = priceChange(q, tx, &st, p, now, at); e != nil {
				return st, p, e
			}
		}
		if v.Plan != st.Plan {
			var n int
			if e = tx.QueryRow(q, "SELECT count(*),coalesce((SELECT custom_devices FROM accounts WHERE id=$1),$2::int) FROM active_devices WHERE account_id=$1", q.account, p.Devices).Scan(&n, &p.Devices); e != nil {
				return st, p, e
			}
			if n > p.Devices {
				return st, p, api.Error{Code: "remove_devices_first"}
			}
		}
	}
	return st, p, nil
}

func (s *Server) priceFor(q *request, tx pgx.Tx, v api.Cart, now, at int64) (api.Quote, error) {
	st, p, err := priceInputs(q, tx, v, now, at)
	if err != nil {
		return api.Quote{}, err
	}
	quote, err := checkoutQuote(st, p, v, now)
	if err != nil {
		return api.Quote{}, err
	}
	if quote.Change != nil {
		// A change price locks the valuation instant. Bind it to the account
		// and the server-issued quote so callers cannot backdate a switch.
		mac := hmac.New(sha256.New, s.Key.Seed())
		mac.Write([]byte("fastcat/plan-change/v1:" + quote.Version))
		quote.Version = hex.EncodeToString(mac.Sum(nil))
	}
	return quote, nil
}
func (s *Server) quote(q *request) (any, error) {
	var c api.Cart
	if q.decode(&c) != nil {
		return nil, bad
	}
	var v api.Quote
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := lockAccount(q, tx, q.account); err != nil {
			return err
		}
		var err error
		now := time.Now().Unix()
		v, err = s.priceFor(q, tx, c, now, now)
		return err
	})
	return v, e
}
func loadOrder(row pgx.Row) (api.Order, error) {
	var o api.Order
	e := row.Scan(&o.ID, &o.Number, &o.ServiceUntil, &o.State, &o.Quote, &o.Created, &o.Expires, &o.Paid, &o.Refunded)
	return o, e
}

const orderFields = `SELECT id,coalesce(order_no,id),service_until,status,quote,created,expires,coalesce(paid,0),coalesce((SELECT sum(amount) FROM refunds WHERE order_id=orders.id),0) FROM orders `

func (s *Server) order(q *request) (any, error) {
	return loadOrder(s.DB.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=$2", q.account, q.r.PathValue("id")))
}
func (s *Server) orders(q *request) (any, error) {
	// Match the initial ordering even when several orders share a second.
	// Resolve a cursor only within this account; display numbers are not IDs.
	where := "WHERE account_id=$1"
	args := []any{q.account}
	if after := q.r.PathValue("id"); after != "" {
		where += ` AND EXISTS(SELECT FROM orders marker WHERE marker.account_id=$1 AND marker.id=$2
		 AND (orders.created<marker.created OR (orders.created=marker.created AND orders.id>marker.id)))`
		args = append(args, after)
	}
	rows, e := s.DB.Query(q, orderFields+where+" ORDER BY created DESC,id LIMIT 100", args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Order, error) { return loadOrder(r) })
}
func digest(v any) string { b, _ := json.Marshal(v); return api.Hash(b) }
func (s *Server) checkout(q *request) (any, error) {
	var req api.Checkout
	if q.decode(&req) != nil || !shortName.MatchString(req.Key) || len(req.Expected) != 64 {
		return nil, bad
	}
	var result api.Order
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		var old, hash string
		err := tx.QueryRow(q, "SELECT id,request_hash FROM orders WHERE account_id=$1 AND op_key=$2", q.account, req.Key).Scan(&old, &hash)
		if err == nil {
			if hash != digest(req) {
				return conflict
			}
			result, err = loadOrder(tx.QueryRow(q, orderFields+"WHERE id=$1", old))
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now := time.Now().Unix()
		if req.Expires <= now || req.Expires > now+300 {
			return api.Error{Code: "reconfirm"}
		}
		// Value time at the same instant as the five-minute quote, but
		// refresh actual usage, payments, policy and coupons before reserving.
		quote, e := s.priceFor(q, tx, req.Cart, now, req.Expires-300)
		if e != nil {
			return e
		}
		if !hmac.Equal([]byte(quote.Version), []byte(req.Expected)) {
			return api.Error{Code: "reconfirm"}
		}
		requiresConsent := quote.Change != nil && quote.Change.Method == "unverified"
		if req.AcceptNoCredit && (!requiresConsent || quote.Kind != "change" || quote.Credit != 0 || quote.Returned != 0) {
			return api.Error{Code: "reconfirm"}
		}
		if requiresConsent && !req.AcceptNoCredit {
			return api.Error{Code: "credit_unverified"}
		}
		quote.ValidUntil = req.Expires
		if quote.Payable > 0 && len(s.PaymentKey) < 32 {
			var enabled bool
			if err := tx.QueryRow(q, epayEnabled).Scan(&enabled); err != nil {
				return err
			}
			if !enabled {
				return api.Error{Code: "payments_disabled"}
			}
		}
		result = api.Order{ID: id(), State: "pending", Quote: quote, Created: now, Expires: now + 900}
		// Do not accept a late payment as a new purchase when the
		// customer confirmed a renewal.
		if quote.PreviousUntil > 0 {
			result.Expires = min(result.Expires, quote.PreviousUntil)
		}
		if d := quote.Change; d != nil {
			result.Expires = min(result.Expires, d.Expires)
			if d.PeriodEnd > 0 {
				result.Expires = min(result.Expires, d.PeriodEnd)
			}
			if result.Expires <= now {
				return api.Error{Code: "reconfirm"}
			}
		}
		if err := insertOrder(q, tx, &result, req); err != nil {
			return err
		}
		if e = reservePeriods(q, tx, result); e != nil {
			return e
		}
		if quote.CouponID != "" {
			tag, e := tx.Exec(q, "UPDATE coupons SET reserved=$1 WHERE id=$2 AND account_id=$3 AND voided_at=0 AND reserved IS NULL AND used IS NULL", result.ID, quote.CouponID, q.account)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		if e = moveWithCarry(q, tx, q.account, "balance", -quote.Balance, -quote.Reused, "order", result.ID); e != nil {
			return e
		}
		if quote.Payable == 0 {
			return settle(q, tx, &result, "internal-"+result.ID, now)
		}
		return nil
	})
	return result, e
}

func (s *Server) verifyPayment(q *request) error {
	if len(s.PaymentKey) < 32 {
		return forbidden
	}
	got, e := hex.DecodeString(q.r.Header.Get("X-FCP-Payment"))
	if e != nil {
		return unauthorized
	}
	mac := hmac.New(sha256.New, s.PaymentKey)
	if q.r.Pattern == "POST /v1/payments/refund" {
		mac.Write([]byte("FastCat refund v1\n"))
	} else {
		mac.Write([]byte("FastCat payment v1\n"))
	}
	mac.Write(q.raw)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return unauthorized
	}
	return nil
}
func (s *Server) payment(q *request) (any, error) {
	var r api.Payment
	now := time.Now().Unix()
	if q.decode(&r) != nil || !shortName.MatchString(r.Reference) || strings.HasPrefix(r.Reference, "internal-") || r.Currency != "CNY" || r.Amount <= 0 || r.Timestamp < now-300 || r.Timestamp > now+300 {
		return nil, bad
	}
	return api.Result{OK: true}, s.recordPayment(q, r, false)
}

func (s *Server) recordPayment(q *request, r api.Payment, epay bool) error {
	return pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := tx.QueryRow(q, "SELECT account_id FROM orders WHERE id=$1", r.Order).Scan(&q.account); e != nil {
			return e
		}
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		o, e := loadOrder(tx.QueryRow(q, orderFields+"WHERE id=$1 FOR UPDATE", r.Order))
		if e != nil {
			return e
		}
		var bound bool
		if e = tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM epay_orders WHERE order_id=$1)", r.Order).Scan(&bound); e != nil {
			return e
		}
		now := time.Now().Unix()
		if epay != bound || r.Amount != o.Quote.Payable {
			return conflict
		}
		if o.State == "paid" {
			var same bool
			if e = tx.QueryRow(q, "SELECT payment_ref=$1 FROM orders WHERE id=$2", r.Reference, r.Order).Scan(&same); e != nil {
				return e
			}
			if !same {
				return conflict
			}
			return nil
		}
		if o.State != "pending" || o.Expires <= now {
			return conflict
		}
		return settle(q, tx, &o, r.Reference, now)
	})
}

func (s *Server) startPayment(q *request) (any, error) {
	if s.BeginPayment == nil && s.Gateway == nil {
		return s.startEPay(q)
	}
	o, e := loadOrder(s.DB.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=$2", q.account, q.r.PathValue("id")))
	if e != nil {
		return nil, e
	}
	if o.State == "paid" {
		return o, nil
	}
	if o.State != "pending" || o.Expires <= time.Now().Unix() || o.Quote.Payable <= 0 {
		return nil, conflict
	}
	if s.Gateway != nil {
		o.CheckoutURL, e = s.Gateway.Link(o, time.Now().Unix())
		return o, e
	}
	if e = s.BeginPayment(q, o); e != nil {
		return nil, e
	}
	return s.order(q)
}
