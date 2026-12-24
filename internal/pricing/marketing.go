package pricing

import (
	"fastcat.local/platform/api"
	"slices"
)

func ValidKinds(kinds []string) bool {
	if len(kinds) > 5 {
		return false
	}
	for i, k := range kinds {
		if slices.Contains(kinds[:i], k) {
			return false
		}
		switch k {
		case "first", "new", "renew", "change", "reset":
		default:
			return false
		}
	}
	return true
}
func ValidScope(s api.OfferScope) bool {
	if !ValidKinds(s.Kinds) || len(s.Plans) > 200 || len(s.Periods) > 61 || s.Minimum < 0 || s.Minimum > MaxAmount || s.LapsedDays < 0 || s.LapsedDays > 3650 || s.LapsedDays > 0 && s.Audience != "lapsed" {
		return false
	}
	for i, p := range s.Plans {
		if p == "" || slices.Contains(s.Plans[:i], p) {
			return false
		}
	}
	for i, m := range s.Periods {
		if m < 0 || m > 60 || slices.Contains(s.Periods[:i], m) {
			return false
		}
	}
	switch s.Audience {
	case "", "all", "new", "active", "lapsed":
		return true
	}
	return false
}

// Determine intent before discounts so a free introductory offer does not
// consume the first paid purchase.
func Intent(s Status, c api.Cart, now int64) string {
	return kind(s, api.Quote{Action: c.Action, Plan: c.Plan, Final: 1}, now)
}
func Matches(s Status, scope api.OfferScope, p api.Product, c api.Cart, base, now int64) bool {
	if base < scope.Minimum || len(scope.Plans) > 0 && !slices.Contains(scope.Plans, c.Plan) || len(scope.Periods) > 0 && !slices.Contains(scope.Periods, c.Months) {
		return false
	}
	intent := Intent(s, c, now)
	if len(scope.Kinds) > 0 && !slices.Contains(scope.Kinds, intent) {
		return false
	}
	if scope.UpgradeOnly && (intent != "change" || p.Level <= s.Level) {
		return false
	}
	switch scope.Audience {
	case "", "all":
		return true
	case "new":
		return !s.Purchased && s.Account != ""
	case "active":
		return s.Expires > now
	case "lapsed":
		return s.Purchased && s.Expires > 0 && s.Expires <= now-int64(scope.LapsedDays)*86400
	}
	return false
}
func CouponAllowed(s Status, c api.Coupon, cart api.Cart, base, now int64) bool {
	return Eligible(c, cart, base, !s.Purchased && cart.Action == "purchase", now) && (len(c.Plans) == 0 || slices.Contains(c.Plans, cart.Plan)) && (len(c.Kinds) == 0 || slices.Contains(c.Kinds, Intent(s, cart, now)))
}
