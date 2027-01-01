package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"

	"github.com/jackc/pgx/v5"
	"time"
)

// Only the unused part of extra traffic survives a billing boundary.
const carryTraffic = "greatest(0,bonus_bytes-greatest(0,used-coalesce(custom_quota,held_quota,(SELECT quota FROM plans WHERE id=accounts.plan_id))))"

// shift keeps the time of day and clamps the billing day at month end.
func shift(at int64, months int) int64 {
	t := time.Unix(at, 0).UTC()
	last := time.Date(t.Year(), t.Month()+time.Month(months)+1, 0, 0, 0, 0, 0, time.UTC)
	return time.Date(last.Year(), last.Month(), min(t.Day(), last.Day()), t.Hour(), t.Minute(), t.Second(), 0, time.UTC).Unix()
}

func settle(q *request, tx pgx.Tx, o *api.Order, ref string, now int64) error {
	quote := o.Quote
	if o.State != "pending" {
		return conflict
	}
	if quote.CouponID != "" {
		tag, e := tx.Exec(q, "UPDATE coupons SET used=$1,reserved=NULL WHERE id=$2 AND account_id=$3 AND reserved=$1", o.ID, quote.CouponID, q.account)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
	}
	switch quote.Action {
	case "deposit":
		if e := move(q, tx, q.account, "balance", quote.Final, "deposit", o.ID); e != nil {
			return e
		}
	case "reset":
		if e := noteReset(q, tx, now); e != nil {
			return e
		}
		tag, e := tx.Exec(q, "UPDATE accounts SET period=period+1,bonus_bytes="+carryTraffic+",used=0 WHERE id=$1 AND plan_id=$2 AND expires>$3", q.account, quote.Plan, now)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
	case "purchase":
		var plan string
		var expiry, reset int64
		if e := tx.QueryRow(q, "SELECT plan_id,expires,reset_at FROM accounts WHERE id=$1", q.account).Scan(&plan, &expiry, &reset); e != nil {
			return e
		}
		renewal := plan == quote.Plan && expiry > now
		calendar, err := readCalendar(q, tx, q.account)
		if err != nil {
			return err
		}
		if calendar != nil && !renewal {
			if _, err = tx.Exec(q, "DELETE FROM subscription_calendars WHERE account_id=$1", q.account); err != nil {
				return err
			}
			calendar = nil
		}
		if renewal && expiry == fcPermanent {
			return pricing.Unavailable
		}
		if !renewal {
			// A prior gift, free trial, or legacy pending order can replace
			// a plan without a credit reservation. Retire its remaining slices.
			if quote.Change == nil {
				if _, e := tx.Exec(q, `UPDATE order_periods t SET consumed_by=$1
 FROM orders source WHERE source.id=t.order_id AND source.account_id=$2 AND t.ends>$3
 AND t.reserved_by IS NULL AND t.consumed_by IS NULL`, o.ID, q.account, now); e != nil {
					return e
				}
			}
			expiry = now
			reset = 0
		}
		if reset == 0 && calendar == nil {
			reset = shift(now, 1)
		}
		if e := consumePeriods(q, tx, *o); e != nil {
			return e
		}
		if renewal && quote.ResetOnRenew {
			if e := noteReset(q, tx, now); e != nil {
				return e
			}
		}
		if e := insertPeriods(q, tx, o.ID, expiry, quote.Months); e != nil {
			return e
		}
		expiry = shift(expiry, quote.Months)
		if calendar != nil {
			if reset > 0 && reset <= now {
				return conflict
			} // maintenance must close the due cycle first
			reset = fcNext(now, expiry, calendar.Method, calendar.Hold)
		}
		o.ServiceUntil = expiry
		_, e := tx.Exec(q, `UPDATE accounts SET plan_id=$2,expires=$3,reset_at=$4,
    period=CASE WHEN $5 THEN period ELSE period+1 END,bonus_bytes=CASE WHEN $5 THEN bonus_bytes ELSE `+carryTraffic+` END,used=CASE WHEN $5 THEN used ELSE 0 END WHERE id=$1`, q.account, quote.Plan, expiry, reset, renewal && !quote.ResetOnRenew)
		if e != nil {
			return e
		}
		if quote.Returned > 0 {
			if e = moveWithCarry(q, tx, q.account, "balance", quote.Returned, quote.Returned, "change_return", o.ID); e != nil {
				return e
			}
		}
	default:
		return bad
	}
	tag, e := tx.Exec(q, "UPDATE orders SET status='paid',paid=$1,payment_ref=$2,service_until=$4 WHERE id=$3 AND status='pending'", now, ref, o.ID, o.ServiceUntil)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return conflict
	}
	o.State = "paid"
	o.Paid = now
	if err := recordReward(q, tx, o, now); err != nil {
		return err
	}
	if e := fulfilPromotion(q, tx, o, now); e != nil {
		return e
	}
	if quote.Kind == "first" && quote.Final > 0 {
		if err := autoCoupons(q, tx, q.account, "first", now); err != nil {
			return err
		}
	}
	return applyBenefits(q, tx, q.account, now)
}
func releaseOrder(q *request, tx pgx.Tx, oid, reason string, now int64) error {
	if e := lockAccount(q, tx, q.account); e != nil {
		return e
	}
	o, e := loadOrder(tx.QueryRow(q, orderFields+"WHERE account_id=$1 AND id=$2 FOR UPDATE", q.account, oid))
	if e != nil {
		return e
	}
	if o.State == reason {
		return nil
	}
	if o.State != "pending" || reason == "expired" && o.Expires > now {
		return conflict
	}
	if e = moveWithCarry(q, tx, q.account, "balance", o.Quote.Balance, o.Quote.Reused, "release", oid); e != nil {
		return e
	}
	if _, e = tx.Exec(q, "UPDATE coupons SET reserved=NULL WHERE reserved=$1", oid); e != nil {
		return e
	}
	if _, e = tx.Exec(q, "UPDATE order_periods SET reserved_by=NULL WHERE reserved_by=$1", oid); e != nil {
		return e
	}
	_, e = tx.Exec(q, "UPDATE orders SET status=$1 WHERE id=$2", reason, oid)
	if e != nil {
		return e
	}
	return applyBenefits(q, tx, q.account, now)
}
func (s *Server) cancelOrder(q *request) (any, error) {
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error { return releaseOrder(q, tx, q.r.PathValue("id"), "cancelled", time.Now().Unix()) })
	return api.Result{OK: true}, e
}
func (s *Server) advance(q *request) (any, error) {
	var in api.PeriodChange
	if q.decode(&in) != nil || !shortName.MatchString(in.Key) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		done, e := recordOnce(q, tx, "advance", in.Key, in)
		if e != nil || done {
			return e
		}
		var used, quota, expires, reset, period int64
		var product api.Product
		if e = tx.QueryRow(q, `SELECT a.used,(p.quota+a.bonus_bytes),a.expires,a.reset_at,a.period,r.config FROM accounts a JOIN account_plans p ON p.account_id=a.id JOIN products r ON a.plan_id=r.plan_id WHERE a.id=$1`, q.account).Scan(&used, &quota, &expires, &reset, &period, &product); e != nil {
			return e
		}
		if in.Period != period {
			return conflict
		}
		now := time.Now().Unix()
		calendar, err := readCalendar(q, tx, q.account)
		if err != nil {
			return err
		}
		if !product.Advance || used < quota-quota/10 || reset <= now || calendar == nil && expires < shift(reset, 1) {
			return pricing.Unavailable
		}
		if calendar != nil {
			until, hold, err := calendar.advance(now, expires)
			if err != nil {
				return err
			}
			if err = advancePeriods(q, tx, now, now+expires-until); err != nil {
				return err
			}
			if _, err = tx.Exec(q, "UPDATE subscription_calendars SET not_before=$2 WHERE account_id=$1", q.account, hold); err != nil {
				return err
			}
			_, err = tx.Exec(q, "UPDATE accounts SET bonus_bytes="+carryTraffic+",used=0,period=period+1,expires=$1,reset_at=$2 WHERE id=$3", until, fcNext(now, until, calendar.Method, hold), q.account)
			return err
		}
		if e = advancePeriods(q, tx, now, reset); e != nil {
			return e
		}
		next, e := nextReset(q, tx, q.account, now)
		if e != nil {
			return e
		}
		_, e = tx.Exec(q, "UPDATE accounts SET bonus_bytes="+carryTraffic+",used=0,period=period+1,expires=$1,reset_at=$2 WHERE id=$3", expires-(reset-now), next, q.account)
		return e
	})
	return api.Result{OK: true}, e
}

// Maintain is safe with multiple workers. Account-first locking serializes
// callback, cancellation and timeout for each pending order.
func (s *Server) Maintain(ctx context.Context, now int64) error {
	if _, e := s.DB.Exec(ctx, "DELETE FROM registration_codes WHERE expires<=$1", now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM identity_challenges WHERE expires<=$1", now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM verification_limits WHERE last_sent<=$1", now-3600); e != nil {
		return e
	}
	if e := s.maintainAssistance(ctx, now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM support_permissions WHERE expires<=$1", now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM support_threads WHERE guest_until<=$1", now-86400); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM staff_sessions WHERE expires<=$1", now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM qr_sessions WHERE expires<=$1", now); e != nil {
		return e
	}
	if _, e := s.DB.Exec(ctx, "DELETE FROM web_sessions WHERE expires<=$1", now); e != nil {
		return e
	}
	if e := s.settleRewards(ctx, now); e != nil {
		return e
	}
	if e := s.scheduledGifts(ctx, now); e != nil {
		return e
	}
	if e := s.expiryCoupons(ctx, now); e != nil {
		return e
	}
	rows, e := s.DB.Query(ctx, "SELECT account_id,id FROM orders WHERE status='pending' AND expires<=$1 ORDER BY expires LIMIT 250", now)
	if e != nil {
		return e
	}
	type task struct{ Account, ID string }
	list, e := pgx.CollectRows(rows, pgx.RowToStructByPos[task])
	if e != nil {
		return e
	}
	for _, item := range list {
		q := &request{Context: ctx, account: item.Account}
		e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error { return releaseOrder(q, tx, item.ID, "expired", now) })
		if e != nil && !errors.Is(e, conflict) {
			return e
		}
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT a.id,a.reset_at,a.expires,coalesce(c.method,-1),coalesce(c.not_before,0) FROM accounts a
        LEFT JOIN subscription_calendars c ON c.account_id=a.id WHERE NOT a.suspended AND a.reset_at>0 AND a.reset_at<=$1 AND a.expires>$1 ORDER BY a.id LIMIT 250 FOR UPDATE OF a SKIP LOCKED`, now)
		if e != nil {
			return e
		}
		type due struct {
			ID      string
			At      int64
			Expires int64
			Method  int
			Hold    int64
		}
		data, e := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
		if e != nil {
			return e
		}
		for _, d := range data {
			var elapsed int64
			for d.At > 0 && d.At <= now {
				if d.Method >= 0 {
					d.At = fcNext(d.At, d.Expires, d.Method, d.Hold)
					elapsed++
					continue
				}
				d.At, e = nextReset(ctx, tx, d.ID, d.At)
				if e != nil {
					return e
				}
				elapsed++
			}
			if _, e = tx.Exec(ctx, "UPDATE accounts SET period=period+$1,reset_at=$2,bonus_bytes="+carryTraffic+",used=0 WHERE id=$3", elapsed, d.At, d.ID); e != nil {
				return e
			}
		}
		return nil
	})
}
