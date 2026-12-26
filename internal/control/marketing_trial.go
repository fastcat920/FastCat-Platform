package control

import (
	"slices"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
)

type trialChoice struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Reason string `json:"reason,omitempty"`
	Until  int64  `json:"until"`
}
type trialResult struct {
	Quote      api.Quote     `json:"quote"`
	Options    []trialChoice `json:"options"`
	Promotions []string      `json:"promotions"`
}

// The user's actual checkout inputs are read once. No claim, order, reservation or usable quote token.
func (s *Server) marketingTrial(q *request) (any, error) {
	var in api.QuotePreview
	if q.decode(&in) != nil || email(in.Email) == "" || (in.Cart.Action != "purchase" && in.Cart.Action != "reset") || in.Cart.Mode != "" {
		return nil, bad
	}
	out := trialResult{Options: []trialChoice{}, Promotions: []string{}}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		user := *q
		if e := tx.QueryRow(q, "SELECT id FROM accounts WHERE email=$1 AND NOT suspended AND closed_at=0 FOR UPDATE", email(in.Email)).Scan(&user.account); e != nil {
			if e == pgx.ErrNoRows {
				return api.Error{Code: "unknown_account"}
			}
			return e
		}
		now := time.Now().Unix()
		cart := in.Cart
		st, p, e := priceInputs(&user, tx, cart, now, now)
		if e != nil {
			return e
		}
		quote, e := checkoutQuote(st, p, cart, now)
		if e != nil {
			return e
		}
		quote.Version = ""
		quote.ValidUntil = 0
		out.Quote = quote
		for _, r := range st.Promotions {
			msg := "可参与，按最优组合结算"
			switch {
			case quote.PromotionID == r.ID:
				msg = "已采用"
			case !pricing.Matches(st, r.Scope, p.Product, cart, quote.Original, now):
				msg = scopeMiss(st, r.Scope, p.Product, cart, quote.Original, now)
			case quote.CouponID != "" && !r.AllowCoupon:
				msg = "与优惠券互斥"
			}
			out.Promotions = append(out.Promotions, r.Name+" · "+msg)
		}
		rows, e := tx.Query(q, `SELECT data,reserved IS NOT NULL FROM coupons WHERE account_id=$1 AND voided_at=0 AND used IS NULL AND (data->>'until')::bigint>$2 ORDER BY (data->>'until')::bigint,id`, user.account, now)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var c api.Coupon
			var held bool
			if e := rows.Scan(&c, &held); e != nil {
				return e
			}
			opt := trialChoice{ID: c.ID, Title: c.Title, Until: c.Until}
			cart.Coupon = c.ID
			only := st
			only.Coupons = []api.Coupon{c}
			switch {
			case held:
				opt.Reason = "待支付订单已占用"
			case now < c.From:
				opt.Reason = "尚未生效"
			default:
				if _, e := pricing.Build(only, p, cart, now); e != nil {
					opt.Reason = scopeMiss(st, api.OfferScope{Plans: c.Plans, Kinds: c.Kinds, Minimum: c.Minimum, Periods: c.Periods}, p.Product, cart, quote.Original, now)
					if c.FirstOnly && (st.Purchased || cart.Action != "purchase") {
						opt.Reason = "仅限首购"
					}
					if c.Plan != "" && cart.Plan != c.Plan {
						opt.Reason = "不适用于该套餐"
					}
				}
			}
			out.Options = append(out.Options, opt)
		}
		return rows.Err()
	})
	return out, err
}
func scopeMiss(st pricing.Status, s api.OfferScope, p api.Product, c api.Cart, base, now int64) string {
	switch {
	case len(s.Plans) > 0 && !slices.Contains(s.Plans, c.Plan):
		return "不适用于该套餐"
	case len(s.Periods) > 0 && !slices.Contains(s.Periods, c.Months):
		return "不适用于该周期"
	case len(s.Kinds) > 0 && !slices.Contains(s.Kinds, pricing.Intent(st, c, now)):
		return "不适用于本次订单类型"
	case s.Minimum > base:
		return "原价未满使用门槛"
	case s.UpgradeOnly && (p.Level <= st.Level || pricing.Intent(st, c, now) != "change"):
		return "仅限升级"
	case s.Audience != "" && s.Audience != "all":
		return "不符合参与人群"
	}
	return "当前组合没有可用优惠"
}
