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
	admin("products", s.setProduct)
	admin("benefits", s.setBenefits)
	admin("coupons", s.award)
	admin("gifts", s.issueGift)
	admin("withdrawals/{id}", s.decide)
	m.HandleFunc("GET /v1/admin/withdrawals", s.wrap(s.withdrawalList, "admin"))
	m.HandleFunc("POST /v1/payments/callback", s.wrap(s.payment, "payment"))
	user("GET", "store", s.catalog)
	user("POST", "store/quote", s.quote)
	user("POST", "orders", s.checkout)
	user("GET", "orders", s.orders)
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
	if q.decode(&p) != nil || !shortName.MatchString(p.Plan) || !pricing.ProductValid(p) {
		return nil, bad
	}
	_, e := s.DB.Exec(q, `INSERT INTO products(plan_id,config) VALUES ($1,$2) ON CONFLICT(plan_id) DO UPDATE SET config=$2,updated_at=now()`, p.Plan, p)
	return p, e
}
func (s *Server) setBenefits(q *request) (any, error) {
	var b api.Benefits
	if q.decode(&b) != nil || email(b.Email) == "" || b.MemberBP < 0 || b.MemberBP > 10000 || b.ReferralBP < 0 || b.ReferralBP > 10000 {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, "UPDATE accounts SET member_bp=$1,referral_bp=$2,all_orders=$3 WHERE email=$4", b.MemberBP, b.ReferralBP, b.AllOrders, email(b.Email))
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
	tag, e := s.DB.Exec(q, `INSERT INTO coupons(id,account_id,data)
 SELECT $1,a.id,$2 FROM accounts a WHERE a.email=$3 AND ($4='' OR EXISTS(SELECT 1 FROM plans WHERE id=$4))`, v.Coupon.ID, v.Coupon, email(v.Email), v.Coupon.Plan)
	if e == nil && tag.RowsAffected() != 1 {
		return nil, api.Error{Code: "unknown_account_or_plan"}
	}
	return api.Result{OK: true}, e
}
func (s *Server) coupons(q *request) (any, error) {
	rows, e := s.DB.Query(q, "SELECT data,reserved IS NOT NULL,used IS NOT NULL FROM coupons WHERE account_id=$1 ORDER BY id", q.account)
	if e != nil {
		return nil, e
	}
	now := time.Now().Unix()
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.WalletCoupon, error) {
		var c api.WalletCoupon
		var held, used bool
		if e := r.Scan(&c.Coupon, &held, &used); e != nil {
			return c, e
		}
		switch {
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
func (s *Server) catalog(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT p.config,l.name,l.device_limit,l.quota FROM products p JOIN plans l ON p.plan_id=l.id
 JOIN accounts a ON a.id=$1 WHERE (p.config->>'visible')::boolean OR p.plan_id=a.plan_id
 ORDER BY l.quota,l.id`, q.account)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, catalogRow)

}
func lockAccount(q *request, tx pgx.Tx, uid string) error {
	var id string
	return tx.QueryRow(q, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", uid).Scan(&id)
}
func priceFor(q *request, tx pgx.Tx, v api.Cart, now int64) (api.Quote, error) {
	st := pricing.Status{Account: q.account}
	e := tx.QueryRow(q, `SELECT plan_id,expires,period,balance,member_bp,EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND status='paid' AND quote->>'action'='purchase') FROM accounts WHERE id=$1 AND NOT suspended`, q.account).Scan(&st.Plan, &st.Expires, &st.Period, &st.Balance, &st.MemberBP, &st.Purchased)
	if e != nil {
		return api.Quote{}, e
	}
	var p api.CatalogItem
	if v.Action != "deposit" {
		e = tx.QueryRow(q, `SELECT config,l.name,l.device_limit,l.quota FROM products p JOIN plans l ON p.plan_id=l.id WHERE l.id=$1 FOR SHARE OF p,l`, v.Plan).Scan(&p.Product, &p.Name, &p.Devices, &p.Quota)
		if errors.Is(e, pgx.ErrNoRows) {
			return api.Quote{}, pricing.Unavailable
		}
		if e != nil {
			return api.Quote{}, e
		}
		rows, e := tx.Query(q, "SELECT data FROM coupons WHERE account_id=$1 AND used IS NULL AND reserved IS NULL", q.account)
		if e != nil {
			return api.Quote{}, e
		}
		st.Coupons, e = pgx.CollectRows(rows, pgx.RowTo[api.Coupon])
		if e != nil {
			return api.Quote{}, e
		}
		if v.Plan != st.Plan {
			var n int
			if e = tx.QueryRow(q, "SELECT count(*) FROM devices WHERE account_id=$1 AND NOT revoked", q.account).Scan(&n); e != nil {
				return api.Quote{}, e
			}
			if n > p.Devices {
				return api.Quote{}, api.Error{Code: "remove_devices_first"}
			}
		}
	}
	return pricing.Build(st, p, v, now)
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
		v, err = priceFor(q, tx, c, time.Now().Unix())
		return err
	})
	return v, e
}
func loadOrder(row pgx.Row) (api.Order, error) {
	var o api.Order
	e := row.Scan(&o.ID, &o.State, &o.Quote, &o.Created, &o.Expires, &o.Paid, &o.Refunded)
	return o, e
}

const orderFields = `SELECT id,status,quote,created,expires,coalesce(paid,0),coalesce((SELECT sum(amount) FROM refunds WHERE order_id=orders.id),0) FROM orders `

func (s *Server) order(q *request) (any, error) {
	return loadOrder(s.DB.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=$2", q.account, q.r.PathValue("id")))
}
func (s *Server) orders(q *request) (any, error) {
	rows, e := s.DB.Query(q, orderFields+"WHERE account_id=$1 ORDER BY created DESC,id LIMIT 100", q.account)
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
		quote, e := priceFor(q, tx, req.Cart, now)
		if e != nil {
			return e
		}
		if quote.Version != req.Expected || req.Expires <= now || req.Expires > quote.ValidUntil {
			return api.Error{Code: "reconfirm"}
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
		_, e = tx.Exec(q, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires) VALUES($1,$2,$3,$4,$5,'pending',$6,$7)`, result.ID, q.account, req.Key, digest(req), quote, now, result.Expires)
		if e != nil {
			return e
		}
		if quote.CouponID != "" {
			tag, e := tx.Exec(q, "UPDATE coupons SET reserved=$1 WHERE id=$2 AND account_id=$3 AND reserved IS NULL AND used IS NULL", result.ID, quote.CouponID, q.account)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		if e = move(q, tx, q.account, "balance", -quote.Balance, "order", result.ID); e != nil {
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
