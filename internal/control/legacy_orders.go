package control

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The old service extended a live plan from its expiry and started any
// other product at payment time. Replaying that rule is safe only if it
// agrees with the account and no intervening action moved its boundaries.
type historicPlan struct {
	account, livePlan        string
	expires, advanced, reset int64
	trialEnd                 int64
	mixed                    bool
	order, plan              string
	months                   int
	created, paid, amount    int64
	kind                     string
	starts, ends             int64
}

func replayHistory(items []historicPlan, now int64) int {
	if len(items) == 0 {
		return 0
	}
	first := true
	chain := 0
	valid := !items[0].mixed
	for i := range items {
		item := &items[i]
		item.kind = "legacy"
		if item.months < 1 || item.months > 60 || item.paid <= 0 || item.paid < item.created ||
			i > 0 && item.paid == items[i-1].paid && item.created == items[i-1].created {
			valid = false
		}
		if !valid {
			continue
		}
		item.starts = item.paid
		// A same-plan purchase during the original trial extended its
		// expiry. Only trust the initial reset boundary if replaying the
		// entire chain also yields the exact current plan and expiry.
		if i == 0 && item.trialEnd > item.paid && item.trialEnd < shift(item.paid, 1) {
			item.starts = item.trialEnd
		}
		renewal := i > 0 && items[i-1].ends > item.paid && items[i-1].plan == item.plan
		switch {
		case first && item.amount == 0:
			item.kind = "free"
		case first:
			item.kind = "first"
			first = false
		case items[i-1].ends <= item.paid:
			item.kind = "new"
		case renewal:
			item.kind = "renew"
		default:
			item.kind = "change"
		}
		if renewal {
			item.starts = items[i-1].ends
		} else {
			chain = i
		}
		item.ends = shift(item.starts, item.months)
	}
	last := items[len(items)-1]
	// Identical second-resolution timestamps cannot establish which
	// purchase was first. Never guess the user's paid basis in this case.
	if !valid || last.advanced >= items[0].paid || last.plan != last.livePlan || last.ends != last.expires {
		for i := range items {
			item := &items[i]
			if item.kind != "first" || !valid {
				item.kind = "legacy"
			}
			item.ends = 0
		}
		return len(items)
	}
	if last.expires <= now {
		return len(items)
	}
	// A purchased reset does not record pre-reset usage in the old schema.
	// Do not create credit for a current period with unknown usage.
	if last.reset >= items[chain].starts {
		for i := chain; i < len(items); i++ {
			it := &items[i]
			for n := 0; n < it.months; n++ {
				if shift(it.starts, n) <= last.reset && shift(it.starts, n+1) > now {
					for j := chain; j < len(items); j++ {
						items[j].ends = 0
					}
					return len(items)
				}
			}
		}
	}
	return chain
}

// Called inside the existing schema migration lock. A first purchase
// extending a trial can also be recovered after a classification-only upgrade.
// Only classifications and verified term boundaries
// are backfilled; payment references, amounts, IDs and ledgers stay intact.
func upgradeLegacyOrders(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `UPDATE orders SET quote=jsonb_set(quote,'{kind}',to_jsonb(
 CASE WHEN quote->>'action' IN ('reset','deposit') THEN quote->>'action' ELSE 'legacy' END))
 WHERE order_no IS NULL AND NOT (quote ? 'kind') AND (status<>'paid' OR quote->>'action'<>'purchase'
 OR op_key LIKE 'history:%')`); err != nil {
		return err
	}
	now := time.Now().Unix()
	after := ""
	for {
		rows, err := tx.Query(ctx, `WITH cohort AS (
 SELECT DISTINCT o.account_id FROM orders o JOIN accounts a ON a.id=o.account_id
 WHERE o.account_id>$1 AND o.order_no IS NULL AND o.status='paid' AND o.quote->>'action'='purchase'
 AND (NOT (o.quote ? 'kind') OR (o.quote->>'kind'='first' AND o.service_until=0 AND a.period=1
 AND o.paid<a.reset_at AND a.reset_at<a.expires AND o.quote->>'plan'=a.plan_id AND o.op_key NOT LIKE 'history:%'
 AND NOT EXISTS (SELECT 1 FROM orders later WHERE later.account_id=a.id AND later.status='paid'
 AND later.quote->>'action'='purchase' AND (later.order_no IS NOT NULL OR later.service_until>0))))
 ORDER BY o.account_id LIMIT 200
 )
 SELECT a.id,a.plan_id,a.expires,CASE WHEN a.period=1 THEN a.reset_at ELSE 0 END,
 coalesce((SELECT max(created) FROM account_actions WHERE account_id=a.id AND action='advance'),0),
 coalesce((SELECT max(paid) FROM orders WHERE account_id=a.id AND status='paid' AND quote->>'action'='reset'),0),
 EXISTS(SELECT 1 FROM orders WHERE account_id=a.id AND status='paid' AND quote->>'action'='purchase'
 AND (order_no IS NOT NULL OR service_until>0 OR op_key LIKE 'history:%')) OR EXISTS(
 SELECT 1 FROM orders prev JOIN order_periods t ON t.order_id=prev.id WHERE prev.account_id=a.id),
 o.id,o.quote->>'plan',(o.quote->>'months')::int,o.created,coalesce(o.paid,0),(o.quote->>'final')::bigint
 FROM cohort JOIN accounts a ON a.id=cohort.account_id JOIN orders o ON o.account_id=a.id
 WHERE o.order_no IS NULL AND o.service_until=0 AND o.op_key NOT LIKE 'history:%'
 AND o.status='paid' AND o.quote->>'action'='purchase'
 ORDER BY a.id,o.paid,o.created,o.id`, after)
		if err != nil {
			return err
		}
		history, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (historicPlan, error) {
			var h historicPlan
			e := r.Scan(&h.account, &h.livePlan, &h.expires, &h.trialEnd, &h.advanced, &h.reset, &h.mixed, &h.order, &h.plan, &h.months, &h.created, &h.paid, &h.amount)
			return h, e
		})
		if err != nil || len(history) == 0 {
			return err
		}
		after = history[len(history)-1].account
		batch := &pgx.Batch{}
		for len(history) > 0 {
			n := 1
			for n < len(history) && history[n].account == history[0].account {
				n++
			}
			items := history[:n]
			history = history[n:]
			chain := replayHistory(items, now)
			for i, h := range items {
				batch.Queue("UPDATE orders SET quote=jsonb_set(quote,'{kind}',to_jsonb($2::text)),service_until=$3 WHERE id=$1", h.order, h.kind, h.ends)
				if i >= chain && h.ends > now {
					queuePeriods(batch, h.order, h.starts, h.months)
				}
			}
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
	}
}
