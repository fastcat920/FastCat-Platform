package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

type orderRow struct {
	api.Order
	Email     string `json:"email"`
	PlanName  string `json:"plan_name"`
	Reference string `json:"reference"`
	Merchant  string `json:"merchant"`
}

func (s *Server) adminOrders(q *request) (any, error) {
	var f struct {
		Search, State, Action, BeforeID string
		From, Until, Before             int64
	}
	if q.decode(&f) != nil || len(f.Search) > 320 || f.From < 0 || f.Until < 0 || (f.Until != 0 && f.Until <= f.From) || f.Before < 0 || (f.Before == 0) != (f.BeforeID == "") || len(f.BeforeID) > 64 {
		return nil, bad
	}
	switch f.State {
	case "", "pending", "cancelled", "paid", "expired", "refunded":
	default:
		return nil, bad
	}
	switch f.Action {
	case "", "purchase", "deposit", "reset":
	default:
		return nil, bad
	}
	rows, e := s.DB.Query(q, `SELECT o.id,o.status,o.quote,o.created,o.expires,coalesce(o.paid,0),
 coalesce((SELECT sum(amount) FROM refunds WHERE order_id=o.id),0), a.email,coalesce(p.name,''),coalesce(o.payment_ref,''),coalesce(ep.merchant_number,'')
 FROM orders o JOIN accounts a ON a.id=o.account_id
 LEFT JOIN plans p ON p.id=(o.quote->>'plan')
 LEFT JOIN epay_orders ep ON ep.order_id=o.id
 WHERE ($1='' OR o.id=$1 OR o.payment_ref=$1 OR ep.merchant_number=$1 OR strpos(lower(a.email),lower($1))>0)
 AND ($2='' OR o.status=$2 OR ($2='refunded' AND EXISTS(SELECT 1 FROM refunds WHERE order_id=o.id)))
 AND ($3='' OR o.quote->>'action'=$3)
 AND o.created>=$4 AND ($5::bigint=0 OR o.created<$5)
 AND ($6::bigint=0 OR (o.created,o.id)<($6,$7))
 ORDER BY o.created DESC,o.id DESC LIMIT 26`, strings.TrimSpace(f.Search), f.State, f.Action, f.From, f.Until, f.Before, f.BeforeID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := make([]orderRow, 0, 26)
	for rows.Next() {
		var o orderRow
		if e = rows.Scan(&o.ID, &o.State, &o.Quote, &o.Created, &o.Expires, &o.Paid, &o.Refunded, &o.Email, &o.PlanName, &o.Reference, &o.Merchant); e != nil {
			return nil, e
		}
		list = append(list, o)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return map[string]any{"items": list[:min(25, len(list))], "more": len(list) > 25}, nil
}

func (s *Server) adminOrderAction(q *request) (any, error) {
	oid := q.r.PathValue("id")
	var in struct{ Payable int64 }
	if q.decode(&in) != nil || len(oid) > 64 || oid == "" {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := tx.QueryRow(q, "SELECT account_id FROM orders WHERE id=$1", oid).Scan(&q.account); e != nil {
			return e
		}
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		o, e := loadOrder(tx.QueryRow(q, orderFields+"WHERE id=$1 FOR UPDATE", oid))
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		if o.State != "pending" || o.Expires <= now || o.Quote.Payable != in.Payable {
			return conflict
		}
		switch q.r.Pattern {
		case "POST /v1/admin/orders/{id}/cancel":
			return releaseOrder(q, tx, oid, "cancelled", now)
		case "POST /v1/admin/orders/{id}/complete":
			return settle(q, tx, &o, "internal-manual-"+oid, now)
		}
		return bad
	})
	return api.Result{OK: err == nil}, err
}
