package control

import (
	"context"
	_ "embed"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"time"
)

//go:embed marketing.sql
var marketingSchema string

func (s *Server) marketingRoutes(m *http.ServeMux) {
	s.couponRoutes(m)
	s.promotionRoutes(m)
	s.giftRoutes(m)
	m.HandleFunc("GET /v1/marketing/version", s.wrap(s.marketingVersion, "user"))
	m.HandleFunc("POST /v1/marketing/read", s.wrap(s.markMarketingRead, "user"))
	m.HandleFunc("POST /v1/admin/marketing/trial", s.wrap(s.marketingTrial, "admin"))
	m.HandleFunc("POST /v1/admin/marketing/quote", s.wrap(s.marketingQuote, "admin"))
}

// Use the checkout path without exposing a usable confirmation token.
func (s *Server) marketingQuote(q *request) (any, error) {
	var in api.QuotePreview
	if q.decode(&in) != nil || email(in.Email) == "" || in.Cart.Action == "deposit" {
		return nil, bad
	}
	var result api.Quote
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		user := *q
		if e := tx.QueryRow(q, "SELECT id FROM accounts WHERE email=$1 AND NOT suspended AND closed_at=0 FOR UPDATE", email(in.Email)).Scan(&user.account); e != nil {
			if e == pgx.ErrNoRows {
				return api.Error{Code: "unknown_account"}
			}
			return e
		}
		now := time.Now().Unix()
		v, e := s.priceFor(&user, tx, in.Cart, now, now)
		v.Version = ""
		v.ValidUntil = 0
		v.CouponID = ""
		result = v
		return e
	})
	return result, e
}
func marketingEvent(ctx context.Context, tx pgx.Tx, uid, topic, ref, title, body string, now int64) error {
	_, e := tx.Exec(ctx, "INSERT INTO marketing_events(account_id,topic,reference,title,body,created) SELECT $1,$2,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT FROM marketing_events WHERE account_id=$1 AND topic=$2 AND reference=$3) ON CONFLICT(account_id,topic,reference) DO NOTHING", uid, topic, ref, title, body, now)
	return e
}
func withBonus(expiry int64, b api.Bonus) int64 {
	if b.Months != 0 {
		expiry = shift(expiry, b.Months)
	}
	return expiry + int64(b.Days)*86400
}

// Caller owns the account lock. A referral can reach an inactive account.
// Hold its benefit until activation. Do not alter a different pending order.
func grantBonus(ctx context.Context, tx pgx.Tx, uid, source, ref string, b api.Bonus, now int64) error {
	if b.Empty() {
		return nil
	}
	if !b.Valid() || ref == "" || source == "" {
		return bad
	}
	tag, e := tx.Exec(ctx, "INSERT INTO benefit_grants(account_id,source,reference,benefit,created) VALUES($1,$2,$3,$4,$5) ON CONFLICT(account_id,source,reference) DO NOTHING", uid, source, ref, b, now)
	if e != nil || tag.RowsAffected() == 0 {
		return e
	}
	return applyBenefits(ctx, tx, uid, now)
}
func applyBenefits(ctx context.Context, tx pgx.Tx, uid string, now int64) error {
	rows, e := tx.Query(ctx, "SELECT id,benefit FROM benefit_grants WHERE account_id=$1 AND applied IS NULL ORDER BY id FOR UPDATE", uid)
	if e != nil {
		return e
	}
	list, e := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID     int64
		Reward api.Bonus
	}])
	if e != nil || len(list) == 0 {
		return e
	}
	var expiry int64
	e = tx.QueryRow(ctx, `SELECT expires FROM accounts WHERE id=$1 AND expires>$2 AND NOT suspended AND closed_at=0 AND NOT EXISTS(SELECT FROM orders WHERE account_id=$1 AND status='pending') FOR UPDATE`, uid, now).Scan(&expiry)
	if e == pgx.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	var bonus int64
	for _, v := range list {
		after := withBonus(expiry, v.Reward)
		if _, e = tx.Exec(ctx, "UPDATE benefit_grants SET applied=$2,previous_until=$3,resulting_until=$4 WHERE id=$1", v.ID, now, expiry, after); e != nil {
			return e
		}
		expiry = after
		bonus += v.Reward.Bytes
	}
	// Historical overage cannot consume a grant made after that usage.
	_, e = tx.Exec(ctx, `UPDATE accounts a SET expires=$2,bonus_bytes=CASE WHEN $3::bigint=0 THEN bonus_bytes ELSE greatest(bonus_bytes,a.used-p.quota)+$3 END FROM account_plans p WHERE p.account_id=a.id AND a.id=$1`, uid, expiry, bonus)
	return e
}
