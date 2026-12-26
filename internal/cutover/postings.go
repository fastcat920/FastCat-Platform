package cutover

import (
	"fmt"

	"fastcat.local/platform/api"
)

// An independently balanced pocket can still contain a fictitious payment or
// a release for the wrong order. Match both the reference and the amount.
type entryKey struct{ pocket, event, reference string }

func (a Member) matchPostings() error {
	actual := map[entryKey]int64{}
	expected := map[entryKey]int64{}
	add := func(p, e, k string, n int64) {
		if n != 0 {
			expected[entryKey{p, e, k}] = n
		}
	}
	opened := map[string]bool{}
	for _, l := range a.Ledger {
		switch l.Event {
		case "opening":
			if opened[l.Pocket] || l.Change <= 0 || l.After != l.Change {
				return ErrMismatch
			}
			opened[l.Pocket] = true
			continue
		case "referral":
			// The foreign account and the original sale are checked across the batch.
			if l.Pocket != "commission" || l.Change <= 0 {
				return ErrMismatch
			}
			continue
		case "transfer":
			if l.Pocket == "commission" {
				if l.Change >= 0 {
					return ErrMismatch
				}
				add("commission", "transfer", l.Reference, l.Change)
				add("balance", "transfer", l.Reference, -l.Change)
			}
		}
		actual[entryKey{l.Pocket, l.Event, l.Reference}] = l.Change
	}
	for _, o := range a.Orders {
		q := o.Quote
		add("balance", "order", o.ID, -q.Balance)
		if o.State != "paid" {
			add("balance", "release", o.ID, q.Balance)
		} else if q.Action == "deposit" {
			add("balance", "deposit", o.ID, q.Final)
		} else if q.Action == "purchase" {
			add("balance", "change_return", o.ID, q.Returned)
		}
	}
	for _, w := range a.Withdrawals {
		add("commission", "withdraw", w.ID, -w.Amount)
		if w.State == "declined" {
			add("commission", "withdrawal_return", w.ID, w.Amount)
		}
	}
	for _, g := range a.Gifts {
		add("balance", "gift", g.Hash, g.Amount)
	}
	if len(actual) != len(expected) {
		return fmt.Errorf("%w: unmatched entry count", ErrMismatch)
	}
	for k, n := range expected {
		if actual[k] != n {
			return fmt.Errorf("%w: inconsistent %s", ErrMismatch, k.event)
		}
	}
	return nil
}

func (x Export) checkReferrals() error {
	type purchase struct {
		referrer string
		amount   int64
	}
	sales := make(map[string]purchase)
	for _, a := range x.Accounts {
		for _, o := range a.Orders {
			if o.State == "paid" && o.Quote.Action == "purchase" {
				sales[o.ID] = purchase{a.Inviter, o.Quote.Final - o.Quote.Reused}
			}
		}
	}
	for _, a := range x.Accounts {
		for _, l := range a.Ledger {
			if l.Event == "referral" {
				sale := sales[l.Reference]
				if sale.referrer != a.ID || l.Change > sale.amount {
					return fmt.Errorf("%w: referral", ErrMismatch)
				}
			}
		}
	}
	return nil
}

// Keep the historical entry linked to the new primary key. Native action keys
// must not collide with the old transfer idempotency keys.
func entryReference(l api.Entry) string {
	switch l.Event {
	case "withdraw", "withdrawal_return":
		return mapped("withdrawal", l.Reference)
	case "deposit", "release", "order", "referral", "change_return":
		return mapped("order", l.Reference)
	case "transfer":
		return "history:" + l.Reference
	default:
		return l.Reference
	}
}
