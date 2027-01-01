// Package pricing is a pure pricing service. All clients consume the same
// quote; only the server can decide eligibility or reserve a coupon.
package pricing

import (
	"cmp"
	"encoding/json"
	"slices"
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
func ProductTextValid(p api.Product) bool {
	return len(p.NameEN) <= 160 && len(p.Description) <= 4096 && len(p.DescriptionEN) <= 4096
}

func ProductValid(p api.Product) bool {
	if p.Level < 0 || p.Level > 9999 || p.Plan == "" || len(p.Prices) < 1 || len(p.Prices) > 24 || !ProductTextValid(p) {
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
	if !ValidScope(api.OfferScope{Kinds: c.Kinds, Plans: c.Plans, Periods: c.Periods}) || c.Plan != "" && len(c.Plans) > 0 || c.ID == "" || len(c.Title) > 192 || c.Title == "" || !Valid(c.Discount, false) || c.Minimum < 0 || c.Minimum > MaxAmount || c.From >= c.Until {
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
	Promotions []api.Promotion
	Level      int
	Account    string
	Plan       string
	Expires    int64
	Period     int64
	Balance    int64
	MemberBP   int64
	Purchased  bool
	Coupons    []api.Coupon
	Policy     *api.OrderPolicy
	Change     *api.ChangeDetail
	Carried    int64
}

func Eligible(c api.Coupon, cart api.Cart, base int64, first bool, now int64) bool {
	return now >= c.From && now < c.Until && base >= c.Minimum && (!c.FirstOnly || first) && (c.Plan == "" || c.Plan == cart.Plan) && (len(c.Periods) == 0 || slices.Contains(c.Periods, cart.Months))
}

// PrepareCoupons orders otherwise equivalent coupons once per catalog.
// It never mutates the caller's slice.
func PrepareCoupons(coupons []api.Coupon) []api.Coupon {
	order := func(a, b api.Coupon) int {
		if a.Until != b.Until {
			return cmp.Compare(a.Until, b.Until)
		}
		return cmp.Compare(a.ID, b.ID)
	}
	if slices.IsSortedFunc(coupons, order) {
		return coupons
	}
	sorted := slices.Clone(coupons)
	slices.SortFunc(sorted, order)
	return sorted
}

func Build(s Status, product api.CatalogItem, cart api.Cart, now int64) (api.Quote, error) {
	s.Coupons = PrepareCoupons(s.Coupons)
	product.Offer = nil
	return price(s, product, cart, now, true)
}

func price(s Status, product api.CatalogItem, cart api.Cart, now int64, issue bool) (api.Quote, error) {
	if s.MemberBP < 0 || s.MemberBP > 10000 || s.Balance < 0 {
		return api.Quote{}, Invalid
	}
	if cart.Action == "deposit" {
		if cart.Amount <= 0 || cart.Amount > MaxAmount || cart.Plan != "" || cart.Months != 0 || cart.Coupon != "" || cart.Mode != "" {
			return api.Quote{}, Invalid
		}
		q := api.Quote{Action: cart.Action, Kind: cart.Action, Original: cart.Amount, Final: cart.Amount, Payable: cart.Amount}
		return seal(q, s, api.CatalogItem{}, now), nil
	}
	if cart.Plan == "" || cart.Plan != product.Plan || cart.Amount != 0 || !ProductValid(product.Product) {
		return api.Quote{}, Invalid
	}
	current := s.Plan == product.Plan
	switch cart.Action {
	case "purchase":
		renewal := current && s.Expires > now
		if cart.Months < 1 || renewal && !product.Renewable || !renewal && !product.Visible {
			return api.Quote{}, Unavailable
		}
	case "reset":
		return api.Quote{}, Unavailable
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
	// Each candidate competes against the regular price as well as any
	// legacy offer. The caller orders enabled promotions by priority then ID.
	type candidate struct {
		activity *api.Campaign
		rule     *api.Promotion
	}
	options := make([]candidate, 0, len(s.Promotions)+2)
	for i := range s.Promotions {
		r := &s.Promotions[i]
		if cart.Action == "purchase" && r.Enabled && r.From <= now && now < r.Until && Matches(s, r.Scope, product.Product, cart, selected.Amount, now) {
			options = append(options, candidate{&r.Campaign, r})
		}
	}
	if a != nil {
		options = append(options, candidate{a, nil})
	}
	if mode == "campaign" && len(options) == 0 {
		return api.Quote{}, Unavailable
	}
	// Evaluate permitted combinations, preferring no coupon at equal net cost.
	// With capped credit, an automatic coupon must save the customer
	// money. Avoid spending one just to forfeit more unused credit.
	netCost := func(q api.Quote) int64 {
		if s.Policy != nil && s.Policy.Surplus == "cap" && s.Change != nil && cart.Action == "purchase" {
			return max(0, q.Final-s.Change.Current-s.Change.Future)
		}
		return q.Final
	}
	var best api.Quote
	found := false
	add := func(option candidate, c *api.Coupon) {
		activity := option.activity
		v := q
		if activity != nil {
			v.Activity = savings(v.Original, activity.Discount, true)
			if option.rule != nil && v.Activity == 0 && option.rule.Bonus.Empty() {
				return
			}
			v.Campaign = activity.Name
			if r := option.rule; r != nil {
				v.PromotionID = r.ID
				v.PromotionRevision = r.Revision
				if !r.Bonus.Empty() {
					b := r.Bonus
					v.Bonus = &b
				}
			}
		}
		base := v.Original - v.Activity
		if (activity == nil || activity.AllowMember) && (c == nil || c.Stackable) {
			v.Member = Rate(base, s.MemberBP)
		}
		if c != nil {
			// Eligibility uses the advertised campaign price. The coupon
			// itself is applied to what remains after the membership rate.
			if activity != nil && c.NoCampaign || !CouponAllowed(s, *c, cart, base, now) {
				return
			}
			v.CouponID = c.ID
			v.CouponTitle = c.Title
			v.Coupon = savings(base-v.Member, c.Discount, false)
			if v.Coupon == 0 {
				return
			}
		}
		v.Final = base - v.Coupon - v.Member
		v.Balance = min(v.Final, s.Balance)
		v.Payable = v.Final - v.Balance
		if v.Months > 0 {
			v.Monthly = (v.Final + int64(v.Months)/2) / int64(v.Months)
			den := shortest.Amount * int64(v.Months)
			v.DiscountBP = max(0, 10000-(10000*v.Final*int64(shortest.Months)+den/2)/den)
		}
		if !found || netCost(v) < netCost(best) {
			best = v
			found = true
		}
	}
	if mode != "coupon" && mode != "standard" {
		for _, option := range options {
			add(option, nil)
		}
	}
	if mode == "standard" || mode == "auto" {
		add(candidate{}, nil)
	}
	if mode == "coupon" || mode == "auto" && cart.Coupon != "-" {
		for i := range s.Coupons {
			coupon := &s.Coupons[i]
			if mode == "coupon" && coupon.ID != cart.Coupon {
				continue
			}
			for _, option := range options {
				if option.activity.AllowCoupon {
					add(option, coupon)
				}
			}
			add(candidate{}, coupon)
		}
	}
	if !found {
		return api.Quote{}, Ineligible
	}
	if !issue {
		return best, nil
	}
	best.Kind = kind(s, best, now)
	best.PlanName = product.Name
	best.PlanNameEN = product.NameEN
	best.PlanQuota = product.Quota
	if best.Kind == "renew" && s.Policy != nil {
		best.ResetOnRenew = s.Policy.ResetOnRenew
	}
	if best.Kind == "change" && s.Change != nil && s.Policy != nil {
		detail := *s.Change
		value := detail.Current + detail.Future
		best.Credit = min(value, best.Final)
		if s.Policy.Surplus == "wallet" {
			best.Returned = value - best.Credit
		} else {
			detail.Forfeited = value - best.Credit
		}
		best.Change = &detail
		best.Final -= best.Credit
		best.Balance = min(best.Final, s.Balance)
		best.Payable = best.Final - best.Balance
	}
	best.Reused = min(s.Carried, best.Balance)
	return seal(best, s, product, now), nil
}
func seal(q api.Quote, s Status, p api.CatalogItem, now int64) api.Quote {
	// The version is a comparison token. Checkout always recomputes under lock.
	// Traffic bytes may change between display and submission. Recheck all
	// amounts under the account lock, but ignore sub-cent usage differences.
	compared := q
	if q.Change != nil {
		d := *q.Change
		d.Remaining = 0
		compared.Change = &d
	}
	b, _ := json.Marshal([]any{s.Account, s.Plan, s.Period, s.Expires, p, compared, s.Policy})
	q.Version = api.Hash(b)
	q.ValidUntil = now + 300
	return q
}

// Kind is fixed at checkout. An expired subscription is a new purchase,
// even if the product identifier is unchanged. A gift is not a paid sale.
func kind(s Status, q api.Quote, now int64) string {
	switch {
	case q.Action != "purchase":
		return q.Action
	case !s.Purchased && q.Final == 0:
		return "free"
	case !s.Purchased:
		return "first"
	case s.Expires <= now:
		return "new"
	case s.Plan == q.Plan:
		return "renew"
	default:
		return "change"
	}
}
