package control

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"sort"
	"strings"
	"time"
)

func (s *Server) refund(q *request) (any, error) {
	var r api.Refund
	now := time.Now().Unix()
	if q.decode(&r) != nil || !shortName.MatchString(r.Order) || !shortName.MatchString(r.Payment) || !shortName.MatchString(r.Reference) || strings.HasPrefix(r.Payment, "internal-") || r.Currency != "CNY" || r.Amount <= 0 || r.Amount > pricing.MaxAmount || r.Timestamp < now-300 || r.Timestamp > now+300 {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var total, balance, already int64
		var kind string
		// Same locking order as checkout, including simultaneous partial refunds.
		if e := tx.QueryRow(q, `SELECT a.id,a.balance-a.carried_balance FROM accounts a JOIN orders o ON o.account_id=a.id
   WHERE o.id=$1 AND o.status='paid' AND o.payment_ref=$2 FOR UPDATE OF a`, r.Order, r.Payment).Scan(&q.account, &balance); e != nil {
			return e
		}
		var same bool
		e := tx.QueryRow(q, "SELECT order_id=$2 AND amount=$3 FROM refunds WHERE reference=$1", r.Reference, r.Order, r.Amount).Scan(&same)
		if e == nil {
			if same {
				return nil
			}
			return conflict
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if e = tx.QueryRow(q, `SELECT (quote->>'payable')::bigint,quote->>'action',coalesce((SELECT sum(amount) FROM refunds WHERE order_id=$1),0) FROM orders WHERE id=$1 FOR UPDATE`, r.Order).Scan(&total, &kind, &already); e != nil {
			return e
		}
		if r.Amount > total-already {
			return conflict
		}
		// An unpaid exchange can no longer rely on the refunded source.
		// Release its holds as one transaction before accepting a new quote.
		if kind == "purchase" {
			var held string
			err := tx.QueryRow(q, "SELECT reserved_by FROM order_periods WHERE order_id=$1 AND reserved_by IS NOT NULL LIMIT 1", r.Order).Scan(&held)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if held != "" {
				if err = releaseOrder(q, tx, held, "cancelled", now); err != nil {
					return err
				}
			}
		}
		// An authenticated refund already happened outside the platform. Never
		// destroy an intervening renewal or create a negative pocket on its behalf.
		state := "review"
		if kind == "deposit" && balance >= r.Amount {
			if e = move(q, tx, q.account, "balance", -r.Amount, "refund", r.Reference); e != nil {
				return e
			}
			state = "debited"
		}
		_, e = tx.Exec(q, "INSERT INTO refunds(reference,order_id,amount,created,state) VALUES($1,$2,$3,$4,$5)", r.Reference, r.Order, r.Amount, now, state)
		if e == nil && kind == "purchase" {
			return adjustReferral(q, tx, r.Order, r.Reference, already+r.Amount, now)
		}
		return e
	})
	return api.Result{OK: true}, err
}

const refundRows = `SELECT (SELECT sum(so.amount) FROM refunds so WHERE so.order_id=r.order_id) total,coalesce(r.reason,'') review_note,r.reference,r.order_id AS "order",o.quote->>'action' AS action,r.amount,r.created,r.state,coalesce(o.order_no,o.id) order_no,
 coalesce((SELECT coalesce(target.order_no,target.id) FROM order_periods t JOIN orders target ON target.id=t.consumed_by
 WHERE t.order_id=r.order_id AND coalesce((target.quote->>'credit')::bigint,0)+coalesce((target.quote->>'returned')::bigint,0)>0 LIMIT 1),'') AS applied_to
 FROM refunds r JOIN orders o ON o.id=r.order_id`

func (s *Server) refundQueue(q *request) (any, error) {
	rows, e := s.DB.Query(q, refundRows+` ORDER BY CASE WHEN r.state='review' THEN r.created END ASC NULLS LAST,r.created DESC,r.reference LIMIT 200`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.RefundReview])
}
func (s *Server) resolveRefund(q *request) (any, error) {
	var d api.RefundDecision
	if q.decode(&d) != nil {
		return nil, bad
	}
	d.Reason = strings.TrimSpace(d.Reason)
	if d.Reason == "" || len(d.Reason) > 360 || strings.ContainsAny(d.Reason, "\r\n\t") {
		return nil, bad
	}
	ref := q.r.PathValue("id")
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var pocket, action, old, reason, actor string
		var amount int64
		if e := tx.QueryRow(q, `SELECT o.account_id,o.quote->>'action',r.amount,r.state,coalesce(r.reason,''),coalesce(r.reviewer,'')
    FROM refunds r JOIN orders o ON o.id=r.order_id WHERE r.reference=$1 FOR UPDATE OF r`, ref).Scan(&pocket, &action, &amount, &old, &reason, &actor); e != nil {
			return e
		}
		if old != "review" {
			if d.Disposition == old && reason == d.Reason && q.staff.ID == actor {
				return nil
			}
			return conflict
		}
		switch d.Disposition {
		case "preserved":
			if action == "deposit" {
				return bad
			}
		case "absorbed":
			if action != "deposit" {
				return bad
			}
		case "debited":
			if action != "deposit" {
				return bad
			}
			if e := move(q, tx, pocket, "balance", -amount, "refund", ref); e != nil {
				return e
			}
		default:
			return bad
		}
		if _, e := tx.Exec(q, "UPDATE refunds SET state=$2,reviewer=$3,reason=$4,reviewed_at=$5 WHERE reference=$1", ref, d.Disposition, q.staff.ID, d.Reason, time.Now().Unix()); e != nil {
			return e
		}
		_, e := tx.Exec(q, "UPDATE audit_events SET reason=$1 WHERE id=$2", d.Disposition+" · "+d.Reason, q.auditID)
		return e
	})
	return api.Result{OK: true}, err
}

// Compare only real cash movements. Internal wallet orders, promotional
// savings and pre-migration receipts with no provider ID are not cash entries.
const statementChannel = `$3='' OR $3=CASE WHEN starts_with(o.payment_ref,'internal-manual-') THEN '@manual'
 ELSE coalesce((SELECT c.channel FROM epay_orders e JOIN epay_settings c ON c.revision=e.revision WHERE e.order_id=o.id),'@external') END`

func (s *Server) reconcile(q *request) (any, error) {
	var in struct {
		api.CashStatement
		Full bool
	}
	if q.decode(&in) != nil || len(in.Channel) > 128 || in.From < 0 || in.Until <= in.From || in.Until > 253402300799 || in.Until-in.From > 31*86400 || in.Currency != "CNY" || in.Entries == nil || len(in.Entries) > 10000 {
		return nil, bad
	}
	r := api.Reconciliation{Items: []api.Variance{}}
	rows := map[string]api.CashRow{}
	for _, item := range in.Entries {
		k := item.Kind + "/" + item.Reference
		if _, dup := rows[k]; dup || !shortName.MatchString(item.Reference) || !shortName.MatchString(item.Order) || item.Kind != "payment" && item.Kind != "refund" || item.Amount <= 0 || item.Amount > pricing.MaxAmount {
			return nil, bad
		}
		if item.Kind == "refund" {
			r.Reported -= item.Amount
		} else {
			r.Reported += item.Amount
		}
		rows[k] = item
	}
	diff := func(e api.CashRow, reason string, recorded, reported int64) {
		r.Differences++
		if in.Full || len(r.Items) < 200 {
			r.Items = append(r.Items, api.Variance{Kind: e.Kind, Reference: e.Reference, Order: e.Order, Reason: reason, Recorded: recorded, Reported: reported})
		}
	}
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		cursor, e := tx.Query(q, `SELECT 'payment' AS kind,payment_ref AS ref,id AS oid,(quote->>'payable')::bigint,coalesce(order_no,id) FROM orders o
   WHERE status='paid' AND payment_ref IS NOT NULL AND paid>=$1 AND paid<$2 AND (quote->>'payable')::bigint>0 AND (`+statementChannel+`)
   UNION ALL SELECT 'refund',r.reference,r.order_id,r.amount,coalesce(o.order_no,o.id) FROM refunds r JOIN orders o ON o.id=r.order_id WHERE r.created>=$1 AND r.created<$2 AND (`+statementChannel+`) ORDER BY 1,2 LIMIT 10001`, in.From, in.Until, in.Channel)
		if e != nil {
			return e
		}
		type entry struct {
			api.CashRow
			number string
		}
		items, e := pgx.CollectRows(cursor, func(row pgx.CollectableRow) (entry, error) {
			var x entry
			e := row.Scan(&x.Kind, &x.Reference, &x.Order, &x.Amount, &x.number)
			return x, e
		})
		if e != nil {
			return e
		}
		if len(items) > 10000 {
			return api.Error{Code: "statement_too_large"}
		}
		for _, local := range items {
			x := local.CashRow
			x.Order = local.number
			if x.Kind == "refund" {
				r.Refunds += x.Amount
			} else {
				r.Payments += x.Amount
				if strings.HasPrefix(x.Reference, "internal-manual-") {
					r.Manual += x.Amount
				}
			}
			key := x.Kind + "/" + x.Reference
			remote, ok := rows[key]
			delete(rows, key)
			switch {
			case !ok:
				diff(x, "merchant_missing", x.Amount, 0)
			case remote.Order != x.Order && remote.Order != local.Order:
				diff(x, "order", x.Amount, remote.Amount)
			case remote.Amount != x.Amount:
				diff(x, "amount", x.Amount, remote.Amount)
			default:
				r.Matched++
			}
		}
		keys := make([]string, 0, len(rows))
		for k := range rows {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			x := rows[k]
			diff(x, "platform_missing", 0, x.Amount)
		}
		// Verify every running balance, as well as the account snapshots. This
		// detects offsetting errors that disappear in a simple sum(delta).
		return tx.QueryRow(q, `WITH flow AS (
    SELECT account_id,pocket,after_value,sum(delta) OVER(PARTITION BY account_id,pocket ORDER BY seq) expected
    FROM money_ledger
  ), checks AS (SELECT account_id,pocket,bool_or(expected<>after_value) broken
    FROM flow GROUP BY account_id,pocket),
   totals AS (SELECT account_id,pocket,sum(delta) total FROM money_ledger GROUP BY account_id,pocket)
   SELECT count(*),(SELECT count(*) FROM refunds WHERE state='review')
   FROM accounts a CROSS JOIN LATERAL (VALUES('balance',a.balance),('commission',a.commission)) v(pocket,amount)
   LEFT JOIN totals t ON t.account_id=a.id AND t.pocket=v.pocket
   LEFT JOIN checks c ON c.account_id=a.id AND c.pocket=v.pocket WHERE coalesce(t.total,0)<>v.amount OR c.broken`).Scan(&r.LedgerErrors, &r.PendingReviews)
	})
	return r, err
}
