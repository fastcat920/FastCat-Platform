package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
)

func (s *Server) promotionRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/promotions", s.wrap(s.promotions, "admin"))
	m.HandleFunc("POST /v1/admin/promotions", s.wrap(s.savePromotion, "admin"))
}

const promoJSON = `p.config||jsonb_build_object('id',p.id,'revision',p.revision)`

func (s *Server) promotions(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT `+promoJSON+`,stats.* FROM promotions p CROSS JOIN LATERAL(
 SELECT count(*) FILTER(WHERE o.status='paid'),count(*) FILTER(WHERE o.status='pending'),count(DISTINCT o.account_id) FILTER(WHERE o.status='paid'),
 coalesce(sum((o.quote->>'final')::bigint-coalesce((SELECT sum(amount) FROM refunds WHERE order_id=o.id),0)) FILTER(WHERE o.status='paid'),0)::bigint,
 coalesce(sum((o.quote->>'activity')::bigint) FILTER(WHERE o.status='paid'),0)::bigint
 FROM orders o WHERE o.quote ? 'promotion_id' AND (o.quote->>'promotion_id')::bigint=p.id AND o.status IN ('pending','paid')) stats ORDER BY p.id DESC`)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (v api.PromotionRow, err error) {
		err = r.Scan(&v.Promotion, &v.Paid, &v.Pending, &v.Participants, &v.Net, &v.Discounted)
		return
	})
}
func validPromotion(p api.Promotion) bool {
	if p.ID < 0 || p.Revision < 0 || (p.ID == 0) != (p.Revision == 0) || p.Priority < 0 || p.Priority > 1000000 || p.PerUser < 0 || p.PerUser > 10000 || p.Name == "" || len(p.Name) > 192 || len(p.Summary) > 500 || p.From < 0 || p.Until <= p.From || p.Until > 253402300799 || !pricing.ValidScope(p.Scope) || !p.Bonus.Valid() {
		return false
	}
	if p.Discount.Type == "gift" {
		if p.Discount.Value != 0 || p.Bonus.Empty() {
			return false
		}
	} else if !pricing.Valid(p.Discount, true) {
		return false
	}
	for _, m := range p.Scope.Periods {
		if m == 0 {
			return false
		}
	}
	for _, k := range p.Scope.Kinds {
		if k == "reset" || p.Scope.UpgradeOnly && k != "change" {
			return false
		}
	}
	return true
}
func (s *Server) savePromotion(q *request) (any, error) {
	var p api.Promotion
	if q.decode(&p) != nil {
		return nil, bad
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Summary = strings.TrimSpace(p.Summary)
	if !validPromotion(p) {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := validPlans(q, tx, p.Scope.Plans); e != nil {
			return e
		}
		if p.ID == 0 {
			return tx.QueryRow(q, "INSERT INTO promotions(config) VALUES($1) RETURNING id,revision", p).Scan(&p.ID, &p.Revision)
		}
		e := tx.QueryRow(q, "UPDATE promotions SET config=$3,revision=revision+1 WHERE id=$1 AND revision=$2 RETURNING revision", p.ID, p.Revision, p).Scan(&p.Revision)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		return e
	})
	return p, err
}

// The caller holds the account lock for checkout. A pending order occupies
// one participation slot until it is closed. Anonymous catalogs only see
// offers valid without an account, never a personalized price or audience.
func activePromotions(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, uid string, now int64, lock bool) ([]api.Promotion, error) {
	sql := `SELECT ` + promoJSON + ` FROM promotions p
 WHERE p.config->>'enabled'='true' AND (p.config->>'from')::bigint<=$2 AND (p.config->>'until')::bigint>$2
 AND ($1::text='' OR (p.config->>'per_user')::integer=0 OR
 (SELECT count(*) FROM orders o WHERE o.account_id=$1 AND o.status IN ('pending','paid') AND o.quote ? 'promotion_id' AND (o.quote->>'promotion_id')::bigint=p.id)<(p.config->>'per_user')::integer)
 ORDER BY (p.config->>'priority')::integer DESC,p.id`
	if lock {
		sql += " FOR SHARE OF p"
	}
	rows, e := db.Query(ctx, sql, uid, now)
	if e != nil {
		return nil, e
	}
	rules, e := pgx.CollectRows(rows, pgx.RowTo[api.Promotion])
	if e != nil || uid != "" {
		return rules, e
	}
	public := rules[:0]
	for _, r := range rules {
		if !r.Scope.UpgradeOnly && len(r.Scope.Kinds) == 0 && (r.Scope.Audience == "" || r.Scope.Audience == "all") {
			public = append(public, r)
		}
	}
	return public, nil
}

func fulfilPromotion(q *request, tx pgx.Tx, o *api.Order, now int64) error {
	if o.Quote.Bonus == nil || o.Quote.Bonus.Empty() {
		return nil
	}
	if o.Quote.PromotionID == 0 || o.Quote.Action != "purchase" {
		return bad
	}
	if e := grantBonus(q, tx, q.account, "promotion", o.ID, *o.Quote.Bonus, now); e != nil {
		return e
	}
	if e := tx.QueryRow(q, `UPDATE orders o SET service_until=a.expires FROM accounts a WHERE a.id=o.account_id AND o.id=$1 RETURNING o.service_until`, o.ID).Scan(&o.ServiceUntil); e != nil {
		return e
	}
	return marketingEvent(q, tx, q.account, "promotion_bonus", o.ID, "活动奖励已到账", o.Quote.Campaign, now)
}
