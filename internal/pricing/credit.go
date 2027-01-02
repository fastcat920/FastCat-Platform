package pricing

import (
	"fastcat.local/platform/api"
	"math/bits"
)

// A Period belongs to one paid subscription order. Its basis is the net
// purchase cost after promotions and refunds, including carried value.
type Period struct {
	Number               string
	Starts, Ends         int64
	Sequence, Months     int
	Basis, PreviousUsage int64
}

// ratio rounds once, half up. Even valid byte quotas can overflow an int64
// when multiplied by the purchase price.
func ratio(amount, part, whole int64) int64 {
	if amount <= 0 || part <= 0 || whole <= 0 {
		return 0
	}
	if part >= whole {
		return amount
	}
	hi, lo := bits.Mul64(uint64(amount), uint64(part))
	result, remainder := bits.Div64(hi, lo, uint64(whole))
	if remainder*2 >= uint64(whole) {
		result++
	}
	return int64(result)
}

// Value assigns each cent exactly once, including non-divisible annual rates.
// Input is the remaining (non-overlapping) schedule, ordered by start.
func Value(d *api.ChangeDetail, periods []Period, used int64) error {
	d.Remaining = d.Quota - min(used, d.Quota)
	d.Sources = []string{}
	if d.Method == "none" || d.Method == "unverified" {
		return nil
	}
	var end int64
	for _, p := range periods {
		if p.Basis < 0 || p.Basis > MaxAmount || p.Months < 1 || p.Months > 60 || p.Sequence < 1 || p.Sequence > p.Months ||
			p.Starts < end || p.Ends <= p.Starts || p.Ends > d.Expires || p.PreviousUsage < 0 {
			return Invalid
		}
		end = p.Ends
		if p.Ends <= d.At {
			continue
		}
		n, m := int64(p.Sequence), int64(p.Months)
		cost := p.Basis*n/m - p.Basis*(n-1)/m
		if len(d.Sources) == 0 || d.Sources[len(d.Sources)-1] != p.Number {
			d.Sources = append(d.Sources, p.Number)
		}
		if p.Starts > d.At {
			d.Future += cost
			d.FutureMonths++
			continue
		}
		d.PeriodStart, d.PeriodEnd = p.Starts, p.Ends
		d.Remaining -= min(d.Remaining, p.PreviousUsage)
		d.CurrentCost = cost
		d.Current = ratio(cost, p.Ends-d.At, p.Ends-p.Starts)
		if d.Method == "combined" {
			d.Current = min(d.Current, ratio(cost, d.Remaining, d.Quota))
		}
	}
	return nil
}
