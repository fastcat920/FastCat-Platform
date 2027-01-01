package control

import (
	"regexp"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
)

type FCBoardCoupon struct {
	ID        int64    `json:"id"`
	User      int64    `json:"user_id"`
	Template  int64    `json:"template_id"`
	Order     int64    `json:"order_id"`
	State     string   `json:"status"`
	From      int64    `json:"starts_at"`
	Until     int64    `json:"expires_at"`
	Created   int64    `json:"created_at"`
	Title     string   `json:"name"`
	Discount  string   `json:"discount_type"`
	Value     int64    `json:"discount_value"`
	First     bool     `json:"first_order_only"`
	Stackable bool     `json:"stackable"`
	Enabled   bool     `json:"enabled"`
	Plans     []int64  `json:"plan_ids"`
	Periods   []string `json:"periods"`
}
type FCBoardCard struct {
	ID        int64   `json:"id"`
	Digest    string  `json:"digest"`
	Supported bool    `json:"supported"`
	Suffix    string  `json:"suffix"`
	Name      string  `json:"name"`
	Kind      int     `json:"type"`
	Value     int64   `json:"value"`
	Plan      int64   `json:"plan_id"`
	Remaining *int64  `json:"limit_use"`
	Used      []int64 `json:"used_user_ids"`
	From      int64   `json:"started_at"`
	Until     int64   `json:"ended_at"`
	Created   int64   `json:"created_at"`
}
type FCBoardUse struct {
	ID     int64  `json:"id"`
	Card   int64  `json:"giftcard_id"`
	User   int64  `json:"user_id"`
	Digest string `json:"digest"`
	Name   string `json:"name_snapshot"`
	Kind   int    `json:"type"`
	Value  int64  `json:"value"`
	Plan   int64  `json:"plan_id"`
	At     int64  `json:"redeemed_at"`
}

var fcGiftCode = regexp.MustCompile(`^[A-Za-z0-9]{16}$`)

func (job *fcImport) importBenefits() error {
	g := job.data.Community
	if g == nil {
		return nil
	}
	// Materialize the immutable, member-visible history after the matching
	// orders exist. Nothing here can be processed by the live reward worker.
	var linked map[int64]bool
	if job.data.DataOnly {
		linked = linkedReceipts(job.data)
	}
	for _, v := range g.Shares {
		if job.data.DataOnly && !linked[v.ID] {
			continue
		}
		tag, e := job.tx.Exec(job, `INSERT INTO imported_reward_history(source,legacy_id,order_id,buyer,payee,basis,net,settled)
        SELECT $1,$2,o.id,o.account_id,$3,$4,$5,$6 FROM orders o WHERE o.order_no=$7 AND o.account_id=$8`,
			job.data.Source, v.ID, job.accounts[v.User], v.Basis, v.Amount, v.Created, v.Number, job.accounts[v.Buyer])
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(v.ID, "commission_order_missing")
		}
	}
	orders := map[int64]int64{}
	for _, o := range job.data.Finance.Orders {
		orders[o.ID] = o.User
	}
	for _, v := range g.Coupons {
		if v.ID <= 0 || job.accounts[v.User] == "" || v.Template < 1 || v.Plans == nil || v.Periods == nil || v.From < 0 || v.Until <= v.From || v.Created <= 0 || v.Created > job.data.Captured ||
			v.Order != 0 && orders[v.Order] != v.User {
			job.report.issue(v.ID, "invalid_owned_coupon")
			continue
		}
		if e := job.archiveBenefit("coupon", v.ID, v.User, v); e != nil {
			return e
		}
		job.report.Coupons++
		switch v.State {
		case "locked":
			job.report.issue(v.ID, "coupon_still_reserved")
			continue
		case "revoked", "used", "expired":
			continue
		case "available", "pending":
		default:
			job.report.issue(v.ID, "invalid_coupon_status")
			continue
		}
		if !v.Enabled || v.Until < job.data.Captured {
			continue
		}
		if v.Order != 0 || v.Until >= fcPermanent || v.Value <= 0 || v.Value > pricing.MaxAmount {
			job.report.issue(v.ID, "coupon_conflict")
			continue
		}
		c := api.Coupon{ID: fcCatalogKey(job.data.Source, 'c', v.ID), Title: strings.TrimSpace(v.Title), FirstOnly: v.First,
			Stackable: v.Stackable, From: v.From, Until: v.Until + 1}
		switch v.Discount {
		case "fixed":
			c.Discount = api.Discount{Type: "amount", Value: v.Value}
		case "percent":
			if v.Value <= 100 {
				c.Discount = api.Discount{Type: "percent", Value: v.Value * 100}
			}
		}
		for _, n := range v.Plans {
			if job.plans[n].ID == 0 {
				job.report.issue(v.ID, "coupon_plan_not_found")
				continue
			}
			c.Plans = append(c.Plans, fcCatalogKey(job.data.Source, 'p', n))
		}
		for _, key := range v.Periods {
			months, ok := fcMonths[key]
			if !ok || key == "reset_price" || key == "deposit" {
				job.report.issue(v.ID, "coupon_period_unmapped")
				continue
			}
			c.Periods = append(c.Periods, months)
		}
		if !pricing.CouponValid(c) {
			job.report.issue(v.ID, "coupon_terms_unmapped")
			continue
		}
		if _, e := job.tx.Exec(job, `INSERT INTO coupons(id,account_id,data,source,awarded_at) VALUES($1,$2,$3,'fcboard',$4)`,
			c.ID, job.accounts[v.User], c, v.Created); e != nil {
			return e
		}
		job.report.ActiveCoupons++
	}
	cards := map[int64]FCBoardCard{}
	type use struct{ card, user int64 }
	redemptions := map[use]bool{}
	for _, v := range g.Cards {
		if v.ID <= 0 || cards[v.ID].ID > 0 || !fcHash.MatchString(v.Digest) || len(v.Suffix) > 4 || !fcText(v.Name, 512) || v.Kind < 1 || v.Kind > 5 || v.Value < 0 ||
			v.Plan < 0 || v.Used == nil || v.From < 0 || v.Until < 0 || v.Until >= fcPermanent || v.Until > 0 && v.Until < v.From || v.Created < 1 || v.Created > job.data.Captured ||
			v.Remaining != nil && *v.Remaining < 0 {
			job.report.issue(v.ID, "invalid_gift")
			continue
		}
		cards[v.ID] = v
		for _, user := range v.Used {
			k := use{v.ID, user}
			if _, dup := redemptions[k]; dup || job.accounts[user] == "" {
				job.report.issue(v.ID, "invalid_gift_user")
			}
			redemptions[k] = false
		}
		// A scheduled card is also an obligation. Only carry a fresh, single-use
		// balance card whose semantics and code can be honored by the wallet.
		outstanding := (v.Until == 0 || v.Until >= job.data.Captured) && (v.Remaining == nil || *v.Remaining > 0)
		if outstanding {
			if v.Kind != 1 || !v.Supported || v.Value == 0 || v.Value > pricing.MaxAmount || v.Remaining == nil || *v.Remaining != 1 || v.From > job.data.Captured || len(v.Used) != 0 {
				job.report.issue(v.ID, "unresolved_live_gift")
				continue
			}
			until := v.Until + 1
			if v.Until == 0 {
				until = fcPermanent
			}
			tag, e := job.tx.Exec(job, `INSERT INTO gifts(hash,amount,expires,suffix,created_by,created_at)
         VALUES($1,$2,$3,$4,'fcboard',$5) ON CONFLICT DO NOTHING`, v.Digest, v.Value, until, v.Suffix, v.Created)
			if e != nil {
				return e
			}
			if tag.RowsAffected() == 0 {
				job.report.issue(v.ID, "gift_conflict")
				continue
			}
			job.report.ActiveGifts++
		}
		tag, e := job.tx.Exec(job, `INSERT INTO fcboard_cards VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, job.data.Source, v.ID, v.Digest, v, outstanding)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			job.report.issue(v.ID, "duplicate_gift_code")
			continue
		}
		job.report.GiftCards++
	}
	for _, v := range g.Redemptions {
		old, ok := cards[v.Card]
		k := use{v.Card, v.User}
		recorded, linked := redemptions[k]
		if !ok || recorded || !linked || v.At < old.Created || v.At > job.data.Captured || v.Digest != old.Digest || v.Kind < 1 || v.Kind > 5 || v.Plan < 0 || v.Value < 0 || !fcText(v.Name, 512) || v.Value > fcMaxValue || v.Kind == 3 && v.Value > fcMaxValue>>30 {
			job.report.issue(v.ID, "gift_history_conflict")
			continue
		}
		redemptions[k] = true
		if e := job.archiveBenefit("redemption", v.ID, v.User, v); e != nil {
			return e
		}
		if len(job.report.Issues) > 0 {
			continue
		}
		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = old.Name
		}
		if name == "" {
			name = "礼品卡"
		}
		offer := api.GiftOffer{}
		switch v.Kind {
		case 1:
			offer.Kind = "balance"
			offer.Amount = v.Value
		case 2:
			offer.Kind = "duration"
			offer.Benefit.Days = int(v.Value)
		case 3:
			offer.Kind = "traffic"
			offer.Benefit.Bytes = v.Value << 30
		case 4:
			offer.Kind = "legacy_reset"

		case 5:
			offer.Kind = "plan"
			offer.Plan = job.plans[v.Plan].Name
			offer.Benefit.Days = int(v.Value)
		}
		if _, e := job.tx.Exec(job, `INSERT INTO imported_gift_history(source,legacy_id,owner,suffix,redeemed,name,offer)
         VALUES($1,$2,$3,$4,$5,$6,$7)`, job.data.Source, v.ID, job.accounts[v.User], old.Suffix, v.At, name, offer); e != nil {
			return e
		}
		job.report.Redeemed++
	}
	for k, ok := range redemptions {
		// Expired cards can predate the redemption log. Their user list
		// stays in fcboard_cards.original and never creates a second grant.
		if !ok && !(job.data.DataOnly && cards[k.card].Until > 0 && cards[k.card].Until < job.data.Captured) {
			job.report.issue(k.card, "gift_history_missing")
		}
	}
	return nil
}
