// Package pricing is a pure pricing service. All clients consume the same
// quote; only the server can decide eligibility or reserve a coupon.
package pricing

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"fastcat.local/platform/api"
)

const MaxAmount int64 = 100_000_000

var Invalid = api.Error{Code: "invalid_input"}
var Unavailable = api.Error{Code: "unavailable"}
var Ineligible = api.Error{Code: "coupon_ineligible"}

func Valid(d api.Discount, allowPrice bool) bool {
	if d.Value < 0 || d.Value > MaxAmount {
		return false
	}
	switch d.Type {
	case "amount":
		return d.Value > 0
	case "price":
		return allowPrice
	case "percent":
		return d.Value > 0 && d.Value <= 10000
	}
	return false
}
func ProductValid(p api.Product) bool {
	if p.Plan == "" || len(p.Prices) < 1 || len(p.Prices) > 24 || len(p.Description) > 4096 {
		return false
	}
	seen := map[int]bool{}
	for _, price := range p.Prices {
		if seen[price.Months] || price.Months < 0 || price.Months > 60 || price.Amount < 1 || price.Amount > MaxAmount {
			return false
		}
		seen[price.Months] = true
		a := price.Campaign
		if a != nil && (strings.TrimSpace(a.Name) == "" || len(a.Name) > 192 || a.From >= a.Until || !Valid(a.Discount, true)) {
			return false
		}
	}
	return true
}
func CouponValid(c api.Coupon) bool {
	if c.ID == "" || len(c.Title) > 192 || c.Title == "" || !Valid(c.Discount, false) || c.Minimum < 0 || c.Minimum > MaxAmount || c.From >= c.Until {
		return false
	}
	for _, p := range c.Periods {
		if p < 0 || p > 60 {
			return false
		}
	}
	return true
}
func Rate(value, bp int64) int64 { return (value*bp + 5000) / 10000 }

func savings(b int64, d api.Discount, campaign bool) int64 {
	switch d.Type {
	case "amount":
		return min(b, d.Value)
	case "price":
		return max(0, b-d.Value)
	case "percent":
		if campaign {
			return b - Rate(b, 10000-d.Value)
		}
		return Rate(b, d.Value)
	}
	return 0
}

type Status struct {
	Account   string
	Plan      string
	Expires   int64
	Period    int64
	Balance   int64
	MemberBP  int64
	Purchased bool
	Coupons   []api.Coupon
}

func Eligible(c api.Coupon, cart api.Cart, base int64, first bool, now int64) bool {
	return now >= c.From && now < c.Until && base >= c.Minimum && (!c.FirstOnly || first) && (c.Plan == "" || c.Plan == cart.Plan) && (len(c.Periods) == 0 || slices.Contains(c.Periods, cart.Months))
}
func Build(s Status, product api.CatalogItem, cart api.Cart, now int64) (api.Quote, error) {
	if s.MemberBP < 0 || s.MemberBP > 10000 || s.Balance < 0 {
		return api.Quote{}, Invalid
	}
	if cart.Action == "deposit" {
		if cart.Amount <= 0 || cart.Amount > MaxAmount || cart.Plan != "" || cart.Months != 0 || cart.Coupon != "" || cart.Mode != "" {
			return api.Quote{}, Invalid
		}
		q := api.Quote{Action: cart.Action, Original: cart.Amount, Final: cart.Amount, Payable: cart.Amount}
		return seal(q, s, api.CatalogItem{}, now), nil
	}
	if cart.Plan == "" || cart.Plan != product.Plan || cart.Amount != 0 || !ProductValid(product.Product) {
		return api.Quote{}, Invalid
	}
	current := s.Plan == product.Plan
	switch cart.Action {
	case "purchase":
		if cart.Months < 1 || current && !product.Renewable || !current && !product.Visible {
			return api.Quote{}, Unavailable
		}
	case "reset":
		if !current || cart.Months != 0 || s.Expires <= now {
			return api.Quote{}, Unavailable
		}
	default:
		return api.Quote{}, Invalid
	}
	var selected api.Price
	var shortest api.Price
	for _, item := range product.Prices {
		if item.Months == cart.Months {
			selected = item
		}
		if item.Months > 0 && (shortest.Months == 0 || item.Months < shortest.Months) {
			shortest = item
		}
	}
	if selected.Amount == 0 {
		return api.Quote{}, Unavailable
	}
	q := api.Quote{Action: cart.Action, Plan: cart.Plan, Months: cart.Months, Original: selected.Amount}
	a := selected.Campaign
	if a != nil && (a.From > now || a.Until <= now) {
		a = nil
	}
	mode := cart.Mode
	if mode == "" {
		mode = "auto"
	}
	if cart.Coupon != "" && cart.Coupon != "-" {
		mode = "coupon"
	}
	if mode != "coupon" && mode != "auto" && mode != "campaign" && mode != "standard" {
		return api.Quote{}, Invalid
	}
	if mode == "campaign" && a == nil {
		return api.Quote{}, Unavailable
	}
	// Evaluate permitted combinations, preferring no coupon at equal net cost.
	var options []api.Quote
	add := func(activity *api.Campaign, c *api.Coupon) {
		v := q
		if activity != nil {
			v.Activity = savings(v.Original, activity.Discount, true)
			v.Campaign = activity.Name
		}
		base := v.Original - v.Activity
		if c != nil {
			if !Eligible(*c, cart, base, !s.Purchased, now) {
				return
			}
			v.CouponID = c.ID
			v.Coupon = savings(base, c.Discount, false)
			if v.Coupon == 0 {
				return
			}
		}
		if (activity == nil || activity.AllowMember) && (c == nil || c.Stackable) {
			v.Member = Rate(base-v.Coupon, s.MemberBP)
		}
		v.Final = base - v.Coupon - v.Member
		v.Balance = min(v.Final, s.Balance)
		v.Payable = v.Final - v.Balance
		if v.Months > 0 {
			v.Monthly = (v.Final + int64(v.Months)/2) / int64(v.Months)
			den := shortest.Amount * int64(v.Months)
			v.DiscountBP = max(0, 10000-(10000*v.Final*int64(shortest.Months)+den/2)/den)
		}
		options = append(options, v)
	}
	if mode != "coupon" && mode != "standard" && a != nil {
		add(a, nil)
	}
	if mode == "standard" || mode == "auto" {
		add(nil, nil)
	}
	coupons := slices.Clone(s.Coupons)
	sort.Slice(coupons, func(i, j int) bool {
		if coupons[i].Until != coupons[j].Until {
			return coupons[i].Until < coupons[j].Until
		}
		return coupons[i].ID < coupons[j].ID
	})
	if mode == "coupon" || mode == "auto" && cart.Coupon != "-" {
		for _, coupon := range coupons {
			if mode == "coupon" && coupon.ID != cart.Coupon {
				continue
			}
			if a != nil && a.AllowCoupon {
				add(a, &coupon)
			}
			// A smaller campaign can disallow a larger member reduction or
			// drop the price below a coupon threshold. Compare the regular rate too.
			add(nil, &coupon)
		}
	}
	if len(options) == 0 {
		return api.Quote{}, Ineligible
	}
	best := options[0]
	for _, opt := range options[1:] {
		if opt.Final < best.Final {
			best = opt
		}
	}
	return seal(best, s, product, now), nil
}
func seal(q api.Quote, s Status, p api.CatalogItem, now int64) api.Quote {
	// The version is a comparison token. Checkout always recomputes under lock.
	b, _ := json.Marshal([]any{s.Account, s.Plan, s.Period, s.Expires, p, q})
	q.Version = api.Hash(b)
	q.ValidUntil = now + 300
	return q
}
