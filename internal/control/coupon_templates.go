package control

import (
	"context"
	"crypto/sha256"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) couponRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/coupon-templates", s.wrap(s.couponTemplates, "admin"))
	m.HandleFunc("POST /v1/admin/coupon-templates", s.wrap(s.saveCouponTemplate, "admin"))
	m.HandleFunc("POST /v1/admin/coupon-templates/impact", s.wrap(s.couponImpact, "admin"))
	m.HandleFunc("POST /v1/admin/coupon-templates/revoke", s.wrap(s.voidCoupons, "admin"))
	m.HandleFunc("POST /v1/coupons/claim", s.wrap(s.claimCoupon, "user"))
}

const templateJSON = `config||jsonb_build_object('id',id,'revision',revision)`

func (s *Server) couponTemplates(q *request) (any, error) {
	rows, e := s.DB.Query(q, `SELECT `+templateJSON+`,issued,counts.* FROM coupon_templates t CROSS JOIN LATERAL (
 SELECT count(used),count(*) FILTER(WHERE voided_at>0),count(*) FILTER(WHERE used IS NULL AND reserved IS NULL AND voided_at=0 AND (data->>'until')::bigint>$1)
 FROM coupons WHERE template_id=t.id) counts ORDER BY t.id DESC`, time.Now().Unix())
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (v api.CouponTemplateRow, err error) {
		err = r.Scan(&v.CouponTemplate, &v.Issued, &v.Used, &v.Voided, &v.Revocable)
		return
	})
}

func validPlans(ctx context.Context, tx pgx.Tx, plans []string) error {
	if len(plans) == 0 {
		return nil
	}
	var count int
	if e := tx.QueryRow(ctx, "SELECT count(*) FROM (SELECT id FROM plans WHERE id=ANY($1) ORDER BY id FOR KEY SHARE) p", plans).Scan(&count); e != nil {
		return e
	}
	if count != len(plans) {
		return bad
	}
	return nil
}
func checkTemplate(t *api.CouponTemplate, now int64) error {
	t.Code = strings.ToUpper(strings.TrimSpace(t.Code))
	t.Offer.Title = strings.TrimSpace(t.Offer.Title)
	if t.ID < 0 || t.Revision < 0 || (t.ID == 0) != (t.Revision == 0) || t.Limit < 0 || t.Limit > 10000000 || t.PerUser < 1 || t.PerUser > 1000 || t.Days < 0 || t.Days > 3650 || t.Offer.ID != "" || t.Offer.FirstOnly || t.Offer.Plan != "" || t.Offer.From != 0 {
		return bad
	}
	if t.Trigger != "code" && t.Code != "" || t.Trigger != "before" && t.Trigger != "after" && t.OffsetDays != 0 {
		return bad
	}
	switch t.Trigger {
	case "manual", "signup", "first", "referral":
	case "code":
		if len(t.Code) < 4 || !shortName.MatchString(t.Code) {
			return bad
		}
	case "before", "after":
		if t.OffsetDays < 1 || t.OffsetDays > 365 {
			return bad
		}
	default:
		return bad
	}
	check := t.Offer
	check.ID = "test"
	if t.Days > 0 {
		t.Offer.Until = 0
		check.Until = now + int64(t.Days)*86400
	} else if check.Until > 253402300799 || t.Enabled && check.Until <= now {
		return bad
	}
	if !pricing.CouponValid(check) {
		return bad
	}
	return nil
}
func (s *Server) saveCouponTemplate(q *request) (any, error) {
	var t api.CouponTemplate
	now := time.Now().Unix()
	if q.decode(&t) != nil || checkTemplate(&t, now) != nil {
		return nil, bad
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := validPlans(q, tx, t.Offer.Plans); e != nil {
			return e
		}
		if t.ID == 0 {
			return tx.QueryRow(q, "INSERT INTO coupon_templates(config,enabled_at) VALUES($1,$2) RETURNING id,revision", t, now).Scan(&t.ID, &t.Revision)
		}
		e := tx.QueryRow(q, `UPDATE coupon_templates SET config=$3,revision=revision+1,
 enabled_at=CASE WHEN config->>'enabled'='false' OR config->>'trigger'<>$3::jsonb->>'trigger' THEN $4 ELSE enabled_at END
 WHERE id=$1 AND revision=$2 AND ($5::int=0 OR issued<=$5) RETURNING revision`, t.ID, t.Revision, t, now, t.Limit).Scan(&t.Revision)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		return e
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, api.Error{Code: "duplicate_promo_code"}
	}
	return t, err
}

type couponEffect struct {
	Revocable int    `json:"revocable"`
	Holders   int    `json:"holders"`
	Held      int    `json:"held"`
	Used      int    `json:"used"`
	Expired   int    `json:"expired"`
	Scope     string `json:"scope"`
}

func (s *Server) couponImpact(q *request) (any, error) {
	var ref api.TemplateRef
	if q.decode(&ref) != nil || ref.ID <= 0 || ref.Revision <= 0 {
		return nil, bad
	}
	var v couponEffect
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var ok bool
		if e := tx.QueryRow(q, "SELECT EXISTS(SELECT FROM coupon_templates WHERE id=$1 AND revision=$2 AND config->>'enabled'='false')", ref.ID, ref.Revision).Scan(&ok); e != nil {
			return e
		}
		if !ok {
			return conflict
		}
		var e error
		v, e = calculateImpact(q, tx, ref.ID, time.Now().Unix(), false)
		return e
	})
	return v, err
}
func calculateImpact(q *request, tx pgx.Tx, id, now int64, lock bool) (couponEffect, error) {
	var v couponEffect
	sql := `SELECT id,account_id,used IS NOT NULL,reserved IS NOT NULL,(data->>'until')::bigint<=$2 FROM coupons WHERE template_id=$1 AND voided_at=0 ORDER BY id`
	if lock {
		sql += " FOR UPDATE"
	}
	rows, e := tx.Query(q, sql, id, now)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	h := sha256.New()
	users := map[string]bool{}
	for rows.Next() {
		var identifier, uid string
		var used, held, expired bool
		if e := rows.Scan(&identifier, &uid, &used, &held, &expired); e != nil {
			return v, e
		}
		switch {
		case used:
			v.Used++
		case held:
			v.Held++
		case expired:
			v.Expired++
		default:
			v.Revocable++
			users[uid] = true
			fmt.Fprintf(h, "%q/%q\n", identifier, uid)
		}
	}
	v.Holders = len(users)
	v.Scope = fmt.Sprintf("%x", h.Sum(nil))
	return v, rows.Err()
}
func (s *Server) voidCoupons(q *request) (any, error) {
	var in struct {
		api.TemplateRef
		Scope string
	}
	if q.decode(&in) != nil || in.ID <= 0 || in.Revision <= 0 {
		return nil, bad
	}
	var n int64
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		tag, e := tx.Exec(q, `UPDATE coupon_templates SET revision=revision+1 WHERE id=$1 AND revision=$2 AND config->>'enabled'='false'`, in.ID, in.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return conflict
		}
		now := time.Now().Unix()
		var expected couponEffect
		if in.Scope != "" {
			expected, e = calculateImpact(q, tx, in.ID, now, true)
			if e != nil {
				return e
			}
			if expected.Scope != in.Scope {
				return conflict
			}
		}
		tag, e = tx.Exec(q, `WITH revoked AS (UPDATE coupons SET voided_at=$2 WHERE template_id=$1 AND voided_at=0 AND used IS NULL AND reserved IS NULL AND (data->>'until')::bigint>$2 RETURNING id,account_id,data)
 INSERT INTO marketing_events(account_id,topic,reference,title,body,created) SELECT account_id,'coupon_void',id,'优惠券已作废',data->>'title',$2 FROM revoked`, in.ID, now)
		if e == nil && in.Scope != "" && int64(expected.Revocable) != tag.RowsAffected() {
			return conflict
		}
		n = tag.RowsAffected()
		return e
	})
	return map[string]int64{"count": n}, err
}

// Always take the account lock before template locks. Issued coupons keep
// an immutable snapshot of their terms and validity, even after edits.
type couponStock struct {
	Template api.CouponTemplate
	Issued   int
}

func loadStock(ctx context.Context, tx pgx.Tx, tid int64, lock bool) (c couponStock, e error) {
	query := "SELECT " + templateJSON + ",issued FROM coupon_templates WHERE id=$1"
	if lock {
		query += " FOR UPDATE"
	}
	e = tx.QueryRow(ctx, query, tid).Scan(&c.Template, &c.Issued)
	if errors.Is(e, pgx.ErrNoRows) {
		e = conflict
	}
	return
}
func (c couponStock) available(now int64, n int) bool {
	t := c.Template
	return t.Enabled && (t.Days > 0 || t.Offer.Until > now) && (t.Limit == 0 || c.Issued+n <= t.Limit)
}
func couponSnapshot(t api.CouponTemplate, now int64) api.Coupon {
	c := t.Offer
	c.From = now
	if t.Days > 0 {
		c.Until = now + int64(t.Days)*86400
	}
	return c
}
func awardTemplate(ctx context.Context, tx pgx.Tx, uid string, stock *couponStock, stamp string, now int64) (bool, error) {
	t := stock.Template
	if !stock.available(now, 1) {
		return false, nil
	}
	var eligible bool
	if e := tx.QueryRow(ctx, `SELECT count(*)<$3 AND count(*) FILTER(WHERE event_key=$4)=0 FROM coupons WHERE template_id=$1 AND account_id=$2`, t.ID, uid, t.PerUser, stamp).Scan(&eligible); e != nil || !eligible {
		return false, e
	}
	c := couponSnapshot(t, now)
	c.ID = id()
	if _, e := tx.Exec(ctx, `INSERT INTO coupons(id,account_id,data,template_id,source,event_key,awarded_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, c.ID, uid, c, t.ID, t.Trigger, stamp, now); e != nil {
		return false, e
	}
	if _, e := tx.Exec(ctx, "UPDATE coupon_templates SET issued=issued+1 WHERE id=$1", t.ID); e != nil {
		return false, e
	}
	stock.Issued++
	return true, marketingEvent(ctx, tx, uid, "coupon", c.ID, "收到优惠券", c.Title, now)
}
func (s *Server) claimCoupon(q *request) (any, error) {
	var v api.CouponClaim
	if q.decode(&v) != nil || !shortName.MatchString(v.Key) {
		return nil, bad
	}
	v.Code = strings.ToUpper(strings.TrimSpace(v.Code))
	if !shortName.MatchString(v.Code) {
		return nil, bad
	}
	if !s.throttle(q.r, "coupon:"+q.account, 20) {
		return nil, api.Error{Code: "retry_later"}
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		if old, e := recordOnce(q, tx, "coupon", v.Key, v); e != nil || old {
			return e
		}
		var c couponStock
		e := tx.QueryRow(q, `SELECT `+templateJSON+`,issued FROM coupon_templates WHERE config->>'trigger'='code' AND config->>'code'=$1 FOR UPDATE`, v.Code).Scan(&c.Template, &c.Issued)
		if errors.Is(e, pgx.ErrNoRows) {
			return api.Error{Code: "invalid_promo_code"}
		}
		if e != nil {
			return e
		}
		now := time.Now().Unix()
		if !c.available(now, 1) {
			return api.Error{Code: "coupon_unavailable"}
		}
		ok, e := awardTemplate(q, tx, q.account, &c, "claim:"+v.Key, now)
		if e == nil && !ok {
			return api.Error{Code: "coupon_limit"}
		}
		return e
	})
	return api.Result{OK: true}, err
}

func autoCoupons(ctx context.Context, tx pgx.Tx, uid, trigger string, now int64) error {
	return applyAutoCoupons(ctx, tx, uid, trigger, now, 0)
}
func applyAutoCoupons(ctx context.Context, tx pgx.Tx, uid, trigger string, now, couponID int64) error {
	rows, e := tx.Query(ctx, `SELECT `+templateJSON+`,issued FROM coupon_templates WHERE config->>'enabled'='true' AND (config->>'trigger'=$1 OR (id=$2 AND config->>'trigger'='referral')) AND ((config->>'limit')::int=0 OR issued<(config->>'limit')::int) ORDER BY id FOR UPDATE`, trigger, couponID)
	if e != nil {
		return e
	}
	items, e := pgx.CollectRows(rows, pgx.RowToStructByPos[couponStock])
	if e != nil {
		return e
	}
	for i := range items {
		if _, e = awardTemplate(ctx, tx, uid, &items[i], items[i].Template.Trigger, now); e != nil {
			return e
		}
	}
	return nil
}

// Only process newly reached expiry milestones. An "after" template must
// never send to the entire historic subscriber base on first publication.
func (s *Server) expiryCoupons(ctx context.Context, now int64) error {
	rows, e := s.DB.Query(ctx, `SELECT `+templateJSON+`,enabled_at,issued FROM coupon_templates WHERE config->>'enabled'='true' AND config->>'trigger' IN ('before','after') ORDER BY id`)
	if e != nil {
		return e
	}
	type rule struct {
		T      api.CouponTemplate
		Since  int64
		Issued int
	}
	rules, e := pgx.CollectRows(rows, pgx.RowToStructByPos[rule])
	if e != nil {
		return e
	}
	for _, r := range rules {
		t := r.T
		if !(couponStock{t, r.Issued}).available(now, 1) {
			continue
		}
		d := int64(t.OffsetDays) * 86400
		minTime, maxTime := now+1, now+d
		if t.Trigger == "after" {
			minTime = max(int64(1), r.Since-d)
			maxTime = now - d
		}
		e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			rows, e := tx.Query(ctx, `SELECT a.id,a.expires FROM accounts a WHERE a.expires>0 AND NOT a.suspended AND a.closed_at=0 AND a.expires BETWEEN $1 AND $2
 AND (SELECT count(*)<$4 AND count(*) FILTER(WHERE event_key=$5||a.expires::text)=0 FROM coupons WHERE template_id=$3 AND account_id=a.id)
 ORDER BY a.id LIMIT 250 FOR UPDATE OF a SKIP LOCKED`, minTime, maxTime, t.ID, t.PerUser, t.Trigger+":")
			if e != nil {
				return e
			}
			type target struct {
				UID    string
				Expiry int64
			}
			list, e := pgx.CollectRows(rows, pgx.RowToStructByPos[target])
			if e != nil || len(list) == 0 {
				return e
			}
			stock, e := loadStock(ctx, tx, t.ID, true)
			if e != nil || stock.Template.Revision != t.Revision {
				return e
			}
			for _, a := range list {
				if !stock.available(now, 1) {
					break
				}
				if _, e = awardTemplate(ctx, tx, a.UID, &stock, t.Trigger+":"+strconv.FormatInt(a.Expiry, 10), now); e != nil {
					return e
				}
			}
			return nil
		})
		if e != nil {
			return e
		}
	}
	return nil
}
