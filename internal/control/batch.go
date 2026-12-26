package control

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"net/http"
	"sort"
	"strings"
	"time"
)

//go:embed finance.sql
var financeSchema string

func (s *Server) financeRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/campaigns/preview", s.wrap(s.previewBatch, "admin"))
	m.HandleFunc("POST /v1/admin/campaigns/issue", s.wrap(s.issueBatch, "admin"))
	m.HandleFunc("GET /v1/admin/campaigns", s.wrap(s.batches, "admin"))
	m.HandleFunc("POST /v1/admin/reconcile", s.wrap(s.reconcile, "admin"))
	m.HandleFunc("GET /v1/admin/refunds", s.wrap(s.refundQueue, "admin"))
	m.HandleFunc("POST /v1/admin/refunds/{id}", s.wrap(s.resolveRefund, "admin"))
	m.HandleFunc("POST /v1/payments/refund", s.wrap(s.refund, "payment"))
}
func normalizeBatch(b *api.CouponBatch) error {
	if b.TemplateID < 0 || b.Revision < 0 || (b.TemplateID == 0) != (b.Revision == 0) {
		return bad
	}
	if b.TemplateID > 0 && b.Offer.Until == 0 {
		b.Offer.Until = 253402300799
	}
	if !shortName.MatchString(b.Key) || b.Offer.ID != "" || strings.TrimSpace(b.Offer.Title) == "" || b.Offer.From < 0 || b.Offer.Until > 253402300799 || len(b.Emails) > 500 || len(b.Offer.Periods) > 61 {
		return bad
	}
	check := b.Offer
	check.ID = b.Key
	if !pricing.CouponValid(check) || b.State != "" && b.State != "active" && b.State != "expired" || b.Buyers != "" && b.Buyers != "new" && b.Buyers != "repeat" {
		return bad
	}
	switch b.Scope {
	case "emails":
		if len(b.Emails) == 0 {
			return bad
		}
		set := map[string]bool{}
		for _, item := range b.Emails {
			to := email(item)
			if to == "" {
				return bad
			}
			set[to] = true
		}
		b.Emails = nil
		for to := range set {
			b.Emails = append(b.Emails, to)
		}
		sort.Strings(b.Emails)
	case "segment":
		if len(b.Emails) != 0 || b.Plan == "" && b.State == "" && b.Buyers == "" {
			return bad
		}
	case "all":
		if len(b.Emails) != 0 || b.Plan != "" || b.State != "" || b.Buyers != "" {
			return bad
		}
	default:
		return bad
	}
	return nil
}

type recipient struct{ ID, Email string }

// Re-evaluate in one statement at approval and compare all recipients, not only
// their count. Locks prevent an identity change during the actual distribution.
func (s *Server) audience(q *request, tx pgx.Tx, b api.CouponBatch, expires int64, locked bool) (api.BatchReview, []string, error) {
	var r api.BatchReview
	now := time.Now().Unix()
	if expires <= now || expires > now+300 || b.Offer.Until <= now {
		return r, nil, conflict
	}
	if err := validPlans(q, tx, b.Offer.Plans); err != nil {
		return r, nil, err
	}
	for _, p := range []string{b.Offer.Plan, b.Plan} {
		if p != "" {
			var found bool
			if err := tx.QueryRow(q, "SELECT EXISTS(SELECT 1 FROM plans WHERE id=$1)", p).Scan(&found); err != nil {
				return r, nil, err
			}
			if !found {
				return r, nil, bad
			}
		}
	}
	stmt := `SELECT a.id,a.email FROM accounts a
 WHERE NOT a.suspended AND a.closed_at=0 AND ($1::text<>'emails' OR a.email=ANY($2::text[]))
 AND ($3::text='' OR a.plan_id=$3) AND ($4::text='' OR ($4='active')=(a.expires>$5))
 AND ($6::text='' OR ($6='repeat')=EXISTS(SELECT 1 FROM orders o WHERE o.account_id=a.id AND o.status='paid' AND o.quote->>'action'='purchase' AND (o.quote->>'final')::bigint>0))
 ORDER BY a.id LIMIT 50001`
	if locked {
		stmt += " FOR SHARE OF a"
	}
	rows, e := tx.Query(q, stmt, b.Scope, b.Emails, b.Plan, b.State, now, b.Buyers)
	if e != nil {
		return r, nil, e
	}
	users, e := pgx.CollectRows(rows, pgx.RowToStructByPos[recipient])
	if e != nil {
		return r, nil, e
	}
	if len(users) > 50000 {
		return r, nil, api.Error{Code: "batch_too_large"}
	}
	ids := make([]string, len(users))
	for i, v := range users {
		ids[i] = v.ID
	}
	if b.TemplateID > 0 {
		stock, e := loadStock(q, tx, b.TemplateID, locked)
		if e != nil {
			return r, nil, e
		}
		t := stock.Template
		want := t.Offer
		if t.Days > 0 {
			want.Until = 253402300799
		}
		if t.Trigger != "manual" || t.Revision != b.Revision || digest(want) != digest(b.Offer) {
			return r, nil, conflict
		}
		if !stock.available(now, len(ids)) {
			return r, nil, api.Error{Code: "coupon_stock"}
		}
		var limited bool
		if e = tx.QueryRow(q, "SELECT EXISTS(SELECT FROM coupons WHERE template_id=$1 AND account_id=ANY($2) GROUP BY account_id HAVING count(*)>=$3)", t.ID, ids, t.PerUser).Scan(&limited); e != nil {
			return r, nil, e
		}
		if limited {
			return r, nil, api.Error{Code: "coupon_limit"}
		}
	}
	mac := hmac.New(sha256.New, s.Key.Seed())
	if err := json.NewEncoder(mac).Encode([]any{"fastcat.coupon.v1", q.staff.ID, b, expires, users}); err != nil {
		return r, nil, err
	}
	return api.BatchReview{Count: len(ids), Requested: len(b.Emails), Expires: expires, Digest: hex.EncodeToString(mac.Sum(nil))}, ids, nil
}
func (s *Server) previewBatch(q *request) (any, error) {
	var b api.CouponBatch
	if q.decode(&b) != nil || normalizeBatch(&b) != nil {
		return nil, bad
	}
	var review api.BatchReview
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		var e error
		review, _, e = s.audience(q, tx, b, min(b.Offer.Until, time.Now().Unix()+300), false)
		return e
	})
	return review, err
}
func (s *Server) issueBatch(q *request) (any, error) {
	var a api.BatchApproval
	if q.decode(&a) != nil || normalizeBatch(&a.Batch) != nil || len(a.Review.Digest) != 64 || a.Review.Count < 1 {
		return nil, bad
	}
	b := a.Batch
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		// Serialize retries per operation, including after a lost HTTP reply.
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(hashtextextended($1,4381))", b.Key); e != nil {
			return e
		}
		var same bool
		e := tx.QueryRow(q, "SELECT author=$2 AND request_hash=$3 FROM coupon_batches WHERE id=$1", b.Key, q.staff.ID, digest(a)).Scan(&same)
		if e == nil {
			if same {
				return nil
			}
			return conflict
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		r, ids, e := s.audience(q, tx, b, a.Review.Expires, true)
		if e != nil {
			return e
		}
		if r != a.Review || b.Scope == "emails" && len(ids) != len(b.Emails) {
			return conflict
		}
		if _, e = tx.Exec(q, `INSERT INTO coupon_batches(id,author,title,created,approved_digest,request_hash,recipients,scope)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, b.Key, q.staff.ID, b.Offer.Title, time.Now().Unix(), r.Digest, digest(a), len(ids), b.Scope); e != nil {
			return e
		}
		now := time.Now().Unix()
		if b.TemplateID > 0 {
			var t api.CouponTemplate
			if e = tx.QueryRow(q, "UPDATE coupon_templates SET issued=issued+$2 WHERE id=$1 RETURNING config", b.TemplateID, len(ids)).Scan(&t); e != nil {
				return e
			}
			b.Offer = couponSnapshot(t, now)
		}
		tag, e := tx.Exec(q, `WITH audience AS MATERIALIZED (SELECT uid,replace(gen_random_uuid()::text,'-','') cid FROM unnest($1::text[]) uid),
    inserted AS (INSERT INTO coupons(id,account_id,data,template_id,event_key,source,awarded_at) SELECT cid,uid,jsonb_set($2::jsonb,'{id}',to_jsonb(cid)),nullif($4::bigint,0),'batch:'||$3,'manual',$5 FROM audience RETURNING id,account_id),
    notified AS (INSERT INTO marketing_events(account_id,topic,reference,title,body,created) SELECT account_id,'coupon',id,'收到优惠券',$2::jsonb->>'title',$5 FROM inserted)
   INSERT INTO coupon_recipients(batch_id,account_id,coupon_id) SELECT $3,account_id,id FROM inserted`, ids, b.Offer, b.Key, b.TemplateID, now)
		if e == nil && tag.RowsAffected() != int64(r.Count) {
			return conflict
		}
		return e
	})
	return api.Result{OK: true}, err
}

const campaignReceipts = `SELECT b.id AS key,b.title,b.recipients AS count,b.created,
 (SELECT count(*) FROM coupon_recipients m JOIN coupons c ON m.coupon_id=c.id WHERE m.batch_id=b.id AND c.used IS NOT NULL) AS redeemed,coalesce((SELECT name FROM staff WHERE id=b.author),b.author) AS author,b.scope,
 (SELECT c.data-'id' FROM coupons c JOIN coupon_recipients r ON c.id=r.coupon_id WHERE r.batch_id=b.id ORDER BY c.id LIMIT 1) AS offer
 FROM coupon_batches b`

func (s *Server) batches(q *request) (any, error) {
	rows, e := s.DB.Query(q, campaignReceipts+" ORDER BY created DESC,key LIMIT 50")
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.BatchReceipt])
}
