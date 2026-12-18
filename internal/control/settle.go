package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"time"
)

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
		tag, e := tx.Exec(q, "UPDATE accounts SET period=period+1,used=0 WHERE id=$1 AND plan_id=$2 AND expires>$3", q.account, quote.Plan, now)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
	case "purchase":
		var plan, inviter string
		var expiry, reset int64
		if e := tx.QueryRow(q, "SELECT plan_id,expires,reset_at,COALESCE(inviter,'') FROM accounts WHERE id=$1", q.account).Scan(&plan, &expiry, &reset, &inviter); e != nil {
			return e
		}
		renewal := plan == quote.Plan && expiry > now
		if !renewal {
			expiry = now
			reset = 0
		}
		if reset == 0 {
			reset = shift(now, 1)
		}
		expiry = shift(expiry, quote.Months)
		_, e := tx.Exec(q, `UPDATE accounts SET plan_id=$2,expires=$3,reset_at=$4,
    period=CASE WHEN $5 THEN period ELSE period+1 END,used=CASE WHEN $5 THEN used ELSE 0 END WHERE id=$1`, q.account, quote.Plan, expiry, reset, renewal)
		if e != nil {
			return e
		}
		if inviter != "" && quote.Final > 0 {
			var bp int64
			var every, first bool
			e = tx.QueryRow(q, `SELECT referral_bp,all_orders,NOT EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND status='paid' AND quote->>'action'='purchase')
   FROM accounts WHERE id=$2 FOR UPDATE`, q.account, inviter).Scan(&bp, &every, &first)
			if e != nil {
				return e
			}
			if every || first {
				if e = move(q, tx, inviter, "commission", pricing.Rate(quote.Final, bp), "referral", o.ID); e != nil {
					return e
				}
			}
		}
	default:
		return bad
	}
	tag, e := tx.Exec(q, "UPDATE orders SET status='paid',paid=$1,payment_ref=$2 WHERE id=$3 AND status='pending'", now, ref, o.ID)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return conflict
	}
	o.State = "paid"
	o.Paid = now
	return nil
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
	if e = move(q, tx, q.account, "balance", o.Quote.Balance, "release", oid); e != nil {
		return e
	}
	if _, e = tx.Exec(q, "UPDATE coupons SET reserved=NULL WHERE reserved=$1", oid); e != nil {
		return e
	}
	_, e = tx.Exec(q, "UPDATE orders SET status=$1 WHERE id=$2", reason, oid)
	return e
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
		if e = tx.QueryRow(q, `SELECT a.used,p.quota,a.expires,a.reset_at,a.period,r.config FROM accounts a JOIN plans p ON a.plan_id=p.id JOIN products r ON a.plan_id=r.plan_id WHERE a.id=$1`, q.account).Scan(&used, &quota, &expires, &reset, &period, &product); e != nil {
			return e
		}
		if in.Period != period {
			return conflict
		}
		now := time.Now().Unix()
		if !product.Advance || used < quota-quota/10 || reset <= now || expires < shift(reset, 1) {
			return pricing.Unavailable
		}
		_, e = tx.Exec(q, "UPDATE accounts SET used=0,period=period+1,expires=$1,reset_at=$2 WHERE id=$3", expires-(reset-now), shift(now, 1), q.account)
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
		rows, e := tx.Query(ctx, `SELECT id,reset_at FROM accounts WHERE NOT suspended AND reset_at>0 AND reset_at<=$1 AND expires>$1 ORDER BY id LIMIT 250 FOR UPDATE SKIP LOCKED`, now)
		if e != nil {
			return e
		}
		type due struct {
			ID string
			At int64
		}
		data, e := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
		if e != nil {
			return e
		}
		for _, d := range data {
			var elapsed int64
			for d.At <= now {
				d.At = shift(d.At, 1)
				elapsed++
			}
			if _, e = tx.Exec(ctx, "UPDATE accounts SET period=period+$1,reset_at=$2,used=0 WHERE id=$3", elapsed, d.At, d.ID); e != nil {
				return e
			}
		}
		return nil
	})
}
