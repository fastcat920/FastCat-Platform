package pricing

import (
	"cmp"
	"fastcat.local/platform/api"
	"slices"
)

// Estimate uses the checkout evaluator, including the rule that a coupon
// must improve the payable cost when unused credit would be forfeited.
// There are no locks, reservations or checkout tokens at this stage.
func Estimate(s Status, item api.CatalogItem, devices int, now int64) *api.StoreOffer {
	out := &api.StoreOffer{Periods: []api.PeriodEstimate{}}
	if item.Plan != s.Plan && devices > item.Devices {
		out.Blocked = "remove_devices_first"
		return out
	}
	if s.Change != nil && s.Change.Method == "unverified" {
		out.Blocked = "credit_unverified"
		return out
	}
	s.Coupons = PrepareCoupons(s.Coupons)
	for _, period := range item.Prices {
		if period.Months <= 0 {
			continue
		}
		v, err := price(s, item, api.Cart{Plan: item.Plan, Action: "purchase", Months: period.Months}, now, false)
		if err != nil {
			continue
		}
		x := api.PeriodEstimate{Months: v.Months, Original: v.Original, Total: v.Final, Monthly: v.Monthly, Activity: v.Activity, Member: v.Member, Coupon: v.Coupon}
		x.Bonus = v.Bonus
		if v.Activity > 0 || v.Bonus != nil {
			x.Campaign = v.Campaign
			if v.PromotionID > 0 {
				for _, r := range s.Promotions {
					if r.ID == v.PromotionID {
						x.Until = r.Until
						x.ShowHome = r.ShowHome
						if r.Notify && s.Account != "" {
							x.NotifyID = r.ID
						}
						x.Banner = r.Summary
						break
					}
				}
			} else if period.Campaign != nil {
				x.Until = period.Campaign.Until
			}
		}
		out.Periods = append(out.Periods, x)
	}
	if len(out.Periods) == 0 {
		out.Blocked = "unavailable"
		return out
	}
	slices.SortFunc(out.Periods, func(a, b api.PeriodEstimate) int { return cmp.Compare(a.Months, b.Months) })
	// Amounts are bounded by MaxAmount, terms by 60 months. Compare exact
	// fractions; on a tie keep the first (shorter) term.
	best := out.Periods[0]
	for _, v := range out.Periods[1:] {
		if v.Total*int64(best.Months) < best.Total*int64(v.Months) {
			best = v
		}
	}
	if best.Months > 1 {
		out.Lowest = &best
	}
	return out
}

// Resolve eligible coupon destinations with the same checkout evaluator,
// including plan restrictions, prior purchases, device cap and change policy.
func CouponOptions(st Status, item api.CatalogItem, now int64) map[string][]api.CouponOption {
	if len(st.Coupons) == 0 {
		return nil
	}
	out := map[string][]api.CouponOption{}
	for _, c := range st.Coupons {
		user := st
		user.Coupons = []api.Coupon{c}
		for _, period := range item.Prices {
			cart := api.Cart{Plan: item.Plan, Months: period.Months, Coupon: c.ID, Action: "purchase"}
			if period.Months == 0 {
				cart.Action = "reset"
			}
			if !CouponAllowed(st, c, cart, period.Amount, now) {
				continue
			}
			if _, e := price(user, item, cart, now, false); e == nil {
				out[c.ID] = append(out[c.ID], api.CouponOption{Plan: item.Plan, Months: period.Months})
			}
		}
	}
	return out
}
