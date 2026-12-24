package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
)

func referralOptions(ctx context.Context, tx pgx.Tx) (api.ReferralOptions, error) {
	var v api.ReferralOptions
	e := tx.QueryRow(ctx, "SELECT options FROM referral_policy").Scan(&v)
	return v, e
}
func signupPerks(q *request, tx pgx.Tx, uid, invite string, now int64) error {
	// Lock templates in increasing order even if the signup also comes from a referral.
	var coupon int64
	if invite != "" {
		v, e := referralOptions(q, tx)
		if e != nil {
			return e
		}
		coupon = v.CouponID
	}
	return applyAutoCoupons(q, tx, uid, "signup", now, coupon)
}

// The account lock serializes caps and the award, including different buyers
// checking out simultaneously. Only the monetary increment can earn commission.
func recordReward(q *request, tx pgx.Tx, o *api.Order, now int64) error {
	v := o.Quote
	sale := v.Final - v.Reused
	if v.Action != "purchase" || sale <= 0 {
		return nil
	}
	var payee string
	var custom, all bool
	var bp, joined int64
	var opts api.ReferralOptions
	e := tx.QueryRow(q, `SELECT a.id,a.referral_override,CASE WHEN a.referral_override THEN a.referral_bp ELSE r.bp END,
 CASE WHEN a.referral_override THEN a.all_orders ELSE r.all_orders END,r.options,c.registered_at
 FROM accounts c JOIN accounts a ON c.inviter=a.id CROSS JOIN referral_policy r
 WHERE c.id=$1 AND c.id<>a.id AND NOT a.suspended AND a.closed_at=0 AND NOT a.promoter_disabled FOR UPDATE OF a`, q.account).Scan(&payee, &custom, &bp, &all, &opts, &joined)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if sale < opts.Minimum || opts.Months > 0 && (joined == 0 || now >= shift(joined, opts.Months)) {
		return nil
	}
	var first bool
	if e = tx.QueryRow(q, `SELECT NOT EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND id<>$2 AND status='paid'
 AND quote->>'action'='purchase' AND (quote->>'final')::bigint>coalesce((quote->>'reused')::bigint,0))`, q.account, o.ID).Scan(&first); e != nil {
		return e
	}
	eligible := all || first
	if !custom && len(opts.Kinds) > 0 {
		eligible = slices.Contains(opts.Kinds, v.Kind)
	}
	if eligible && opts.MaxOrders > 0 {
		var n int
		if e = tx.QueryRow(q, "SELECT count(*) FROM referral_rewards WHERE buyer=$1 AND payee=$2 AND NOT cancelled AND original>0", q.account, payee).Scan(&n); e != nil {
			return e
		}
		eligible = n < opts.MaxOrders
	}
	if !eligible {
		bp = 0
	}
	amount := pricing.Rate(sale, bp)
	if amount > 0 && opts.MonthlyCap > 0 {
		d := time.Unix(now, 0).UTC()
		start := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
		var allocated int64
		if e = tx.QueryRow(q, "SELECT coalesce(sum(net),0) FROM referral_rewards WHERE payee=$1 AND created>=$2 AND created<$3", payee, start, shift(start, 1)).Scan(&allocated); e != nil {
			return e
		}
		amount = min(amount, max(int64(0), opts.MonthlyCap-allocated))
	}
	if !first {
		opts.Inviter = api.Bonus{}
		opts.Invitee = api.Bonus{}
	}
	if amount == 0 && opts.Inviter.Empty() && opts.Invitee.Empty() {
		return nil
	}
	if _, e = tx.Exec(q, "UPDATE orders SET commission_bp=$1,commission_base=$2 WHERE id=$3", bp, sale, o.ID); e != nil {
		return e
	}
	due := now + int64(opts.DelayDays)*86400
	if _, e = tx.Exec(q, `INSERT INTO referral_rewards(order_id,payee,buyer,basis,bp,original,net,created,due,sponsor_bonus,buyer_bonus)
 VALUES($1,$2,$3,$4,$5,$6,$6,$7,$8,$9,$10)`, o.ID, payee, q.account, sale, bp, amount, now, due, opts.Inviter, opts.Invitee); e != nil {
		return e
	}
	if due <= now {
		return releaseReward(q, tx, o.ID, now)
	}
	return marketingEvent(q, tx, payee, "reward_pending", o.ID, "新增待结算奖励", "邀请奖励已进入结算期，可在邀请记录中查看。", now)
}

func releaseReward(q *request, tx pgx.Tx, oid string, now int64) error {
	var amount int64
	var sponsor, buyer api.Bonus
	var payee, customer string
	e := tx.QueryRow(q, `UPDATE referral_rewards SET settled=$2 WHERE order_id=$1 AND settled=0 AND NOT cancelled AND due<=$2
 RETURNING payee,buyer,net,sponsor_bonus,buyer_bonus`, oid, now).Scan(&payee, &customer, &amount, &sponsor, &buyer)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if amount > 0 {
		if e = move(q, tx, payee, "commission", amount, "referral", oid); e != nil {
			return e
		}
		if e = offsetDebt(q, tx, payee, "reward", oid, now); e != nil {
			return e
		}
	}
	if e = grantBonus(q, tx, payee, "referral", oid, sponsor, now); e != nil {
		return e
	}
	if e = grantBonus(q, tx, customer, "invitee", oid, buyer, now); e != nil {
		return e
	}
	if !buyer.Empty() {
		if e = marketingEvent(q, tx, customer, "invitee", oid, "邀请奖励已发放", "首购奖励已发放，可在套餐中查看。", now); e != nil {
			return e
		}
	}
	return marketingEvent(q, tx, payee, "reward", oid, "邀请奖励已结算", "请在邀请页查看明细，时长和流量在套餐有效时生效。", now)
}
func (s *Server) settleRewards(ctx context.Context, now int64) error {
	rows, e := s.DB.Query(ctx, "SELECT order_id,buyer,payee FROM referral_rewards WHERE due<=$1 AND settled=0 AND NOT cancelled ORDER BY due,order_id LIMIT 250", now)
	if e != nil {
		return e
	}
	type item struct{ Order, Buyer, Payee string }
	items, e := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if e != nil {
		return e
	}
	for _, v := range items {
		q := &request{Context: ctx, account: v.Buyer}
		if e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if e := lockAccount(q, tx, v.Buyer); e != nil {
				return e
			}
			if e := lockAccount(q, tx, v.Payee); e != nil {
				return e
			}
			return releaseReward(q, tx, v.Order, now)
		}); e != nil {
			return e
		}
	}
	return nil
}

// offsetDebt never debits stored value. An already transferred commission is
// recovered only from released commission or a returned withdrawal.
func offsetDebt(q *request, tx pgx.Tx, uid, source, ref string, now int64) error {
	var n int64
	if e := tx.QueryRow(q, "SELECT least(commission_debt,commission) FROM accounts WHERE id=$1 FOR UPDATE", uid).Scan(&n); e != nil || n == 0 {
		return e
	}
	key := source + ":" + ref
	if e := move(q, tx, uid, "commission", -n, "commission_offset", key); e != nil {
		return e
	}
	if _, e := tx.Exec(q, "UPDATE accounts SET commission_debt=commission_debt-$2 WHERE id=$1", uid, n); e != nil {
		return e
	}
	_, e := tx.Exec(q, `INSERT INTO referral_corrections(event,reference,payee,delta,debt_change,created) VALUES('offset',$1,$2,0,$3,$4)`, key, uid, -n, now)
	return e
}

// Refund callbacks have already locked the customer. Recompute from the
// cumulative refund (not individually rounded parts) and the original payout.
func adjustReferral(q *request, tx pgx.Tx, oid, ref string, refunded, now int64) error {
	var uid string
	var available int64
	e := tx.QueryRow(q, `SELECT a.id,a.commission FROM accounts a JOIN referral_rewards r ON a.id=r.payee WHERE r.order_id=$1 FOR UPDATE OF a`, oid).Scan(&uid, &available)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	var basis, orig, old, settled, previous int64
	if e = tx.QueryRow(q, "SELECT basis,original,net,settled,historical_refunds FROM referral_rewards WHERE order_id=$1 FOR UPDATE", oid).Scan(&basis, &orig, &old, &settled, &previous); e != nil {
		return e
	}
	remaining := max(int64(0), basis-max(int64(0), refunded-previous))
	net := min(old, (orig*remaining+basis/2)/basis)
	delta := old - net
	if delta == 0 && remaining > 0 {
		return nil
	}
	if _, e = tx.Exec(q, "UPDATE referral_rewards SET net=$2,cancelled=$3 WHERE order_id=$1", oid, net, remaining == 0); e != nil {
		return e
	}
	var debt int64
	if settled > 0 {
		taken := min(delta, available)
		debt = delta - taken
		if e = move(q, tx, uid, "commission", -taken, "referral_refund", ref); e != nil {
			return e
		}
		if debt > 0 {
			if _, e = tx.Exec(q, "UPDATE accounts SET commission_debt=commission_debt+$2 WHERE id=$1", uid, debt); e != nil {
				return e
			}
		}
		if remaining == 0 {
			// Already applied time/data go through the existing refund review process.
			if _, e = tx.Exec(q, `DELETE FROM benefit_grants WHERE reference=$1 AND source IN ('referral','invitee') AND applied IS NULL`, oid); e != nil {
				return e
			}
		}
	}
	if _, e = tx.Exec(q, `INSERT INTO referral_corrections(event,reference,payee,order_id,delta,debt_change,created)
 VALUES('refund',$1,$2,$3,$4,$5,$6)`, ref, uid, oid, -delta, debt, now); e != nil {
		return e
	}
	return marketingEvent(q, tx, uid, "reward_refund", ref, "邀请奖励有调整", "关联订单已退款，请在邀请页查看奖励记录。", now)
}
