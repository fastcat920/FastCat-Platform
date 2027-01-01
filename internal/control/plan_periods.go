package control

import (
	"context"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
)

// Build the old subscription basis once for all offers in a catalog.
// Checkout holds account and product locks. Catalog reads use one stable,
// read-only snapshot and an empty lock clause.
type changeBasis struct {
	from    api.Product
	detail  api.ChangeDetail
	usage   int64
	periods []pricing.Period
}

func loadChangeBasis(q *request, tx pgx.Tx, st pricing.Status, now, at int64, lock string) (*changeBasis, error) {
	policy := st.Policy
	if !st.Purchased || st.Expires <= now {
		return nil, nil
	}
	var from api.Product
	var usage int64
	d := &api.ChangeDetail{Plan: st.Plan, Expires: st.Expires, At: at, Method: policy.Method}
	e := tx.QueryRow(q, `SELECT p.name,p.quota,a.used,coalesce((SELECT config FROM products WHERE plan_id=p.id`+lock+`),'{}'::jsonb)
 FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1`+lock, q.account).Scan(&d.Name, &d.Quota, &usage, &from)
	if e != nil {
		return nil, e
	}
	d.NameEN = from.NameEN
	rows, e := tx.Query(q, `SELECT coalesce(o.order_no,o.id),t.starts,t.ends,t.sequence,(o.quote->>'months')::int,
 greatest(0,(o.quote->>'final')::bigint+coalesce((o.quote->>'credit')::bigint,0)
 -coalesce((SELECT sum(r.amount) FROM refunds r WHERE r.order_id=o.id),0))::bigint,t.previous_usage
 FROM orders o JOIN order_periods t ON t.order_id=o.id
 WHERE o.account_id=$1 AND o.status='paid' AND o.quote->>'plan'=$2 AND t.ends>$3 AND t.consumed_by IS NULL
 ORDER BY t.starts`, q.account, st.Plan, at)
	if e != nil {
		return nil, e
	}
	periods, e := pgx.CollectRows(rows, pgx.RowToStructByPos[pricing.Period])
	if e != nil {
		return nil, e
	}
	if policy.Credit && !from.NoCredit && (len(periods) == 0 || periods[0].Starts > at) {
		// A paid legacy term with an unknown start or a reset must not be
		// silently discarded. Gifts have no associated paid order.
		var unknown bool
		if e = tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM orders
 WHERE account_id=$1 AND status='paid' AND quote->>'action'='purchase' AND quote->>'plan'=$2
 AND (quote->>'final')::bigint>0 AND ((service_until=0 AND order_no IS NULL) OR op_key LIKE 'history:%'))`, q.account, st.Plan).Scan(&unknown); e != nil {
			return nil, e
		}
		if unknown {
			d.Method = "unverified"
		}
	}
	return &changeBasis{from, *d, usage, periods}, nil
}

func (v *changeBasis) apply(st *pricing.Status, to api.CatalogItem) error {
	if v == nil || st.Plan == to.Plan {
		return nil
	}
	from, policy := v.from, st.Policy
	st.Level = from.Level
	detail := v.detail
	d := &detail
	if !policy.AllowChange || from.BlockOut || to.BlockIn {
		return api.Error{Code: "change_disabled"}
	}
	lower := to.Level < from.Level || to.Level == 0 && from.Level == 0 && to.Quota < d.Quota
	if !policy.Downgrade && lower {
		return api.Error{Code: "downgrade_disabled"}
	}
	if !policy.Credit || from.NoCredit || to.NoCredit {
		d.Method = "none"
	}
	if err := pricing.Value(d, v.periods, v.usage); err != nil {
		return err
	}
	st.Change = d
	return nil
}

func priceChange(q *request, tx pgx.Tx, st *pricing.Status, to api.CatalogItem, now, at int64) error {
	policy, err := readPolicy(q, tx)
	if err != nil {
		return err
	}
	st.Policy = &policy
	if to.Plan == st.Plan {
		return nil
	}
	basis, err := loadChangeBasis(q, tx, *st, now, at, " FOR SHARE")
	if err != nil {
		return err
	}
	return basis.apply(st, to)
}

func insertPeriods(ctx context.Context, tx pgx.Tx, oid string, start int64, months int) error {
	if months < 1 || months > 60 {
		return bad
	}
	batch := &pgx.Batch{}
	queuePeriods(batch, oid, start, months)
	return tx.SendBatch(ctx, batch).Close()
}

func queuePeriods(batch *pgx.Batch, oid string, start int64, months int) {
	starts, ends := make([]int64, months), make([]int64, months)
	for i := range months {
		starts[i] = shift(start, i)
		ends[i] = shift(start, i+1)
	}
	batch.Queue(`INSERT INTO order_periods(order_id,sequence,starts,ends)
 SELECT $1,i,s,e FROM unnest($2::bigint[],$3::bigint[]) WITH ORDINALITY AS slots(s,e,i)`, oid, starts, ends)
}

// The unique pending-order constraint serializes cart reservations. The
// source slices still serve the old plan until the new order is settled.
func reservePeriods(q *request, tx pgx.Tx, o api.Order) error {
	if o.Quote.Change == nil {
		return nil
	}
	_, err := tx.Exec(q, `UPDATE order_periods t SET reserved_by=$1 FROM orders o
 WHERE o.id=t.order_id AND o.account_id=$2 AND o.quote->>'plan'=$3 AND t.ends>$4 AND t.consumed_by IS NULL AND t.reserved_by IS NULL`,
		o.ID, q.account, o.Quote.Change.Plan, o.Created)
	return err
}

func consumePeriods(q *request, tx pgx.Tx, o api.Order) error {
	if o.Quote.Change == nil {
		return nil
	}
	tag, err := tx.Exec(q, "UPDATE order_periods SET consumed_by=$1,reserved_by=NULL WHERE reserved_by=$1 AND consumed_by IS NULL", o.ID)
	if err == nil && o.Quote.Credit+o.Quote.Returned > 0 && tag.RowsAffected() == 0 {
		return conflict
	}
	return err
}

// A monthly reset purchase never creates new redeemable value.
func noteReset(q *request, tx pgx.Tx, now int64) error {
	_, err := tx.Exec(q, `UPDATE order_periods t SET previous_usage=least(p.quota::numeric,t.previous_usage::numeric+a.used)::bigint
 FROM orders o JOIN accounts a ON a.id=o.account_id JOIN account_plans p ON p.account_id=a.id
 WHERE t.order_id=o.id AND a.id=$1 AND t.starts<=$2 AND t.ends>$2 AND t.consumed_by IS NULL`, q.account, now)
	return err
}

// Early renewal discards the rest of this period and moves only future
// billing boundaries. Preserve the original receipt and its cost allocation.
func advancePeriods(q *request, tx pgx.Tx, now, reset int64) error {
	var pending bool
	if err := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM orders WHERE account_id=$1 AND status='pending' AND quote->>'action'='purchase')", q.account).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return conflict
	}
	_, err := tx.Exec(q, `UPDATE order_periods t SET starts=CASE WHEN t.starts>=$2 THEN t.starts-$3 ELSE least(t.starts,$4-1) END,
 ends=CASE WHEN t.starts>=$2 THEN t.ends-$3 ELSE $4 END
 FROM orders o WHERE t.order_id=o.id AND o.account_id=$1 AND t.ends>$4 AND t.consumed_by IS NULL`, q.account, reset, reset-now, now)
	return err
}

func nextReset(ctx context.Context, tx pgx.Tx, uid string, at int64) (int64, error) {
	var end int64
	err := tx.QueryRow(ctx, `SELECT coalesce(min(t.ends),$3) FROM order_periods t JOIN orders o ON o.id=t.order_id
 WHERE o.account_id=$1 AND t.consumed_by IS NULL AND t.starts<=$2 AND t.ends>$2`, uid, at, shift(at, 1)).Scan(&end)
	return end, err
}
