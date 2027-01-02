package control

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type fcTerm struct {
	Account, Order                  string
	Paid, Updated, Expiry, Captured int64
	Kind, Months                    int
	Current, Credited               bool
}

type fcSlice struct {
	order      string
	seq        int
	start, end int64
}

// FCBoard used PHP strtotime("+N month") in Shanghai, including month
// overflow. Start with the last purchase/change and follow paid renewals.
// Only accept a complete chain ending exactly at the imported expiration.
func fcSlices(rows []fcTerm) []fcSlice {
	i := len(rows) - 1
	for i >= 0 && rows[i].Kind == 2 {
		i--
	}
	if i < 0 || (rows[i].Kind != 1 && rows[i].Kind != 3) {
		return nil
	}
	rows = rows[i:]
	first := rows[0]
	if first.Paid <= 0 || first.Expiry <= first.Captured {
		return nil
	}
	for _, r := range rows {
		if !r.Current || r.Credited || r.Months < 1 || r.Months > 36 || r.Paid <= 0 {
			return nil
		}
	}
	// Payment and activation can be seconds apart. Never infer arbitrary
	// gifted days or substitute current list prices for past payments.
	start := time.Unix(first.Paid, 0).In(fcZone)
	end := start
	for _, r := range rows {
		end = end.AddDate(0, r.Months, 0)
	}
	delay := first.Expiry - end.Unix()
	if delay < 0 || delay > 60 || first.Paid+delay > first.Updated {
		return nil
	}
	start = start.Add(time.Duration(delay) * time.Second)
	var out []fcSlice
	for _, r := range rows {
		if r.Paid > start.Unix() {
			return nil
		}
		prev := start
		for n := 1; n <= r.Months; n++ {
			next := start.AddDate(0, n, 0)
			if next.Unix() > first.Captured {
				out = append(out, fcSlice{r.Order, n, prev.Unix(), next.Unix()})
			}
			prev = next
		}
		start = prev
	}
	if start.Unix() != first.Expiry {
		return nil
	}
	return out
}

func restoreFCBoardCredit(ctx context.Context, tx pgx.Tx) error {
	sources, err := tx.Query(ctx, "SELECT source FROM fcboard_import WHERE NOT periods_checked AND source LIKE 'fcboard-data-%' FOR UPDATE")
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(sources, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, src := range ids {
		rows, err := tx.Query(ctx, `SELECT a.id,o.id,coalesce(o.paid,0),(f.original->>'updated_at')::bigint,
 (e.original->>'expires')::bigint,i.captured,(f.original->>'type')::int,coalesce((o.quote->>'months')::int,0),
 o.quote->>'plan'=a.plan_id,f.credited
 FROM fcboard_import i JOIN fcboard_orders f USING(source) JOIN orders o ON o.id=f.order_id
 JOIN accounts a ON a.id=o.account_id JOIN fcboard_entitlements e ON e.account_id=a.id
 WHERE i.source=$1 AND o.status='paid' AND o.quote->>'action'<>'deposit'
 AND a.closed_at=0 AND NOT e.permanent AND a.expires>i.captured
 AND a.expires=(e.original->>'expires')::bigint
 AND NOT EXISTS(SELECT FROM orders p JOIN order_periods t ON t.order_id=p.id WHERE p.account_id=a.id)
 ORDER BY a.id,o.paid NULLS LAST,f.legacy_id`, src)
		if err != nil {
			return err
		}
		terms, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fcTerm])
		if err != nil {
			return err
		}
		var orders []string
		var seq []int16
		var starts, ends []int64
		for len(terms) > 0 {
			j := 1
			for j < len(terms) && terms[j].Account == terms[0].Account {
				j++
			}
			for _, s := range fcSlices(terms[:j]) {
				orders = append(orders, s.order)
				seq = append(seq, int16(s.seq))
				starts = append(starts, s.start)
				ends = append(ends, s.end)
			}
			terms = terms[j:]
		}
		if _, err = tx.Exec(ctx, `INSERT INTO order_periods(order_id,sequence,starts,ends)
 SELECT * FROM unnest($1::text[],$2::smallint[],$3::bigint[],$4::bigint[])`, orders, seq, starts, ends); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE fcboard_import SET periods_checked=true WHERE source=$1", src); err != nil {
			return err
		}
	}
	return nil
}
