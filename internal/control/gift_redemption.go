package control

import (
	"context"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

type giftSource struct {
	id      int64
	hash    string
	owner   string
	until   int64
	legacy  bool
	active  bool
	author  string
	created int64
	preview api.GiftPreview
}

func loadGift(q *request, tx pgx.Tx, code string, now int64) (giftSource, error) {
	var g giftSource
	var err error
	p := &g.preview
	g.legacy = len(code) == 48 || len(code) == 16
	if g.legacy {
		g.hash = api.Hash([]byte(strings.ToLower(code)))
		if len(code) == 16 {
			g.hash = api.Hash([]byte("fcboard/gift/v1\x00" + strings.ToLower(code)))
		}
		p.Name = "余额卡"
		p.Offer.Kind = "balance"
		g.active = true
		err = tx.QueryRow(q, `SELECT amount,suffix,expires,coalesce(owner,'') FROM gifts WHERE hash=$1 FOR UPDATE`, g.hash).Scan(&p.Offer.Amount, &p.Suffix, &g.until, &g.owner)
	} else {
		g.hash = api.Hash([]byte(strings.ToUpper(code)))
		// Serialize with exports and batch changes before locking a single card.
		var batchID int64
		err = tx.QueryRow(q, `SELECT b.id,b.name,b.offer,b.expires,b.enabled AND NOT b.voided,b.author,b.created FROM gift_batches b JOIN gift_batch_cards c ON c.batch_id=b.id WHERE c.hash=$1 FOR SHARE OF b`, g.hash).Scan(&batchID, &p.Name, &p.Offer, &g.until, &g.active, &g.author, &g.created)
		if err == nil {
			err = tx.QueryRow(q, `SELECT id,suffix,coalesce(owner,'') FROM gift_batch_cards WHERE batch_id=$1 AND hash=$2 AND voided_at=0 FOR UPDATE`, batchID, g.hash).Scan(&g.id, &p.Suffix, &g.owner)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return g, pricing.Unavailable
	}
	if err != nil {
		return g, err
	}
	if g.owner != "" && g.owner != q.account || g.owner == "" && (!g.active || g.until <= now) {
		return g, pricing.Unavailable
	}
	return g, nil
}

func checkGiftPlan(q *request, tx pgx.Tx, plan string) (string, string, error) {
	var name, nameEN string
	var slots bool
	e := tx.QueryRow(q, `SELECT name,coalesce((SELECT config->>'name_en' FROM products WHERE plan_id=$1),''),coalesce(nullif(coalesce((SELECT coalesce(custom_devices,CASE WHEN plan_id=$1 THEN held_devices END) FROM accounts WHERE id=$2),device_limit),0)::int,2147483647)>=(SELECT count(*) FROM active_devices WHERE account_id=$2) FROM plans WHERE id=$1`, plan, q.account).Scan(&name, &nameEN, &slots)
	if e == pgx.ErrNoRows {
		return "", "", pricing.Unavailable
	}
	if e != nil {
		return "", "", e
	}
	if !slots {
		return "", "", api.Error{Code: "remove_devices_first"}
	}
	if e = requireCoverage(q, tx, plan); e != nil {
		return "", "", e
	}
	return name, nameEN, nil
}
func prepareGift(q *request, tx pgx.Tx, g *giftSource, now int64) error {
	p := &g.preview
	v := p.Offer
	var current string
	var pending, queued bool
	if e := tx.QueryRow(q, `SELECT a.plan_id,a.expires,
 EXISTS(SELECT FROM orders WHERE account_id=$1 AND status='pending'),
 EXISTS(SELECT FROM gift_batch_cards WHERE owner=$1 AND activated_at=0)
 FROM accounts a WHERE a.id=$1 AND NOT suspended AND closed_at=0`, q.account).Scan(&current, &p.Previous, &pending, &queued); e != nil {
		return e
	}
	p.Mode = v.Kind
	if v.Kind != "balance" && pending {
		return api.Error{Code: "gift_pending_order"}
	}
	switch v.Kind {
	case "balance":
		// A wallet credit does not expire with the customer's current plan.
		p.Until = 0
	case "traffic", "duration":
		if p.Previous <= now {
			return api.Error{Code: "gift_requires_plan"}
		}
		p.Until = withBonus(p.Previous, v.Benefit)
	case "plan":
		var e error
		if p.PlanName, p.PlanNameEN, e = checkGiftPlan(q, tx, v.Plan); e != nil {
			return e
		}
		switch {
		case p.Previous <= now:
			p.Mode = "activate"
		case current == v.Plan:
			p.Mode = "renew"
		default:
			p.Mode = "defer"
		}
		if queued && p.Mode != "renew" {
			return api.Error{Code: "gift_already_scheduled"}
		}
		p.Until = withBonus(max(now, p.Previous), v.Benefit)
	default:
		return bad
	}
	p.Expires = min(g.until, now+300)
	p.Version = digest([]any{"gift-preview-v1", q.account, g.hash, v, current, p.Previous, p.Mode, p.PlanName})
	return nil
}

func (s *Server) previewGift(q *request) (any, error) { return s.processGift(q, true) }
func (s *Server) redeemGift(q *request) (any, error)  { return s.processGift(q, false) }
func (s *Server) processGift(q *request, preview bool) (any, error) {
	var req api.GiftRedeem
	if q.decode(&req) != nil {
		return nil, bad
	}
	req.Code = strings.TrimSpace(req.Code)
	if (len(req.Code) < 20 && !fcGiftCode.MatchString(req.Code)) || len(req.Code) > 64 {
		return nil, bad
	}
	if !s.throttle(q.r, "gift:"+q.account, 40) {
		return nil, api.Error{Code: "retry_later"}
	}
	var g giftSource
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if len(req.Code) != 48 {
			if e := lockPlan(q, tx); e != nil {
				return e
			}
		}
		if e := lockAccount(q, tx, q.account); e != nil {
			return e
		}
		now := time.Now().Unix()
		var err error
		g, err = loadGift(q, tx, req.Code, now)
		if err != nil {
			return err
		}
		if g.owner == q.account {
			if preview {
				return api.Error{Code: "gift_redeemed"}
			}
			return nil
		}
		if err = prepareGift(q, tx, &g, now); err != nil || preview {
			return err
		}
		p := g.preview
		if !g.legacy || len(req.Code) == 16 || req.Expected != "" {
			if req.Expected != p.Version || req.Expires <= now || req.Expires > p.Expires || req.Defer != (p.Mode == "defer") {
				return api.Error{Code: "reconfirm"}
			}
		}
		if g.legacy {
			if _, err = tx.Exec(q, "UPDATE gifts SET owner=$1,redeemed_at=$3 WHERE hash=$2", q.account, g.hash, now); err != nil {
				return err
			}
			// Legacy cards keep the original ledger semantics.
			if err = move(q, tx, q.account, "balance", p.Offer.Amount, "gift", g.hash); err != nil {
				return err
			}
		} else {
			if _, err = tx.Exec(q, `UPDATE gift_batch_cards SET owner=$2,sealed=NULL,redeemed_at=$3,activated_at=CASE WHEN $4::boolean THEN 0::bigint ELSE $3::bigint END WHERE id=$1`, g.id, q.account, now, p.Mode == "defer"); err != nil {
				return err
			}
			switch p.Mode {
			case "balance":
				if _, err = tx.Exec(q, `INSERT INTO gifts(hash,amount,expires,owner,suffix,created_by,created_at,redeemed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, g.hash, p.Offer.Amount, g.until, q.account, p.Suffix, g.author, g.created, now); err != nil {
					return err
				}
				err = moveWithCarry(q, tx, q.account, "balance", p.Offer.Amount, p.Offer.Amount, "gift", g.hash)
			case "activate":
				err = activateGift(q, tx, g.hash, p.Offer, now)
			case "renew", "traffic", "duration":
				err = grantBonus(q, tx, q.account, "gift", g.hash, p.Offer.Benefit, now)
			case "defer":
				return marketingEvent(q, tx, q.account, "gift_waiting", g.hash, "已预约到期切换套餐", p.PlanName, now)
			default:
				return bad
			}
			if err != nil {
				return err
			}
		}
		return marketingEvent(q, tx, q.account, "gift", g.hash, "礼品卡已兑换", p.Name, now)
	})
	if preview {
		return g.preview, e
	}
	return api.Result{OK: true}, e
}

// A gift changes only the entitlement. It never creates a commissionable
// order or an old-plan credit. Paid plan slices stay on their own timeline.
func activateGift(q *request, tx pgx.Tx, hash string, v api.GiftOffer, now int64) error {
	until := withBonus(now, v.Benefit)
	tag, e := tx.Exec(q, `UPDATE accounts SET plan_id=$2,expires=$3,period=period+1,bonus_bytes=`+carryTraffic+`,used=0,reset_at=$4 WHERE id=$1 AND expires<=$5 AND NOT suspended AND closed_at=0`, q.account, v.Plan, until, min(until, shift(now, 1)), now)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return conflict
	}
	if v.Benefit.Bytes > 0 {
		return grantBonus(q, tx, q.account, "gift", hash, api.Bonus{Bytes: v.Benefit.Bytes}, now)
	}
	return applyBenefits(q, tx, q.account, now)
}

// Entitlement changes before activation (including renewal) move the date.
// Already redeemed cards retain their promise after the batch is paused,
// voided or passes its redemption deadline.
func (s *Server) scheduledGifts(ctx context.Context, now int64) error {
	rows, e := s.DB.Query(ctx, `SELECT a.id FROM gift_batch_cards c JOIN accounts a ON a.id=c.owner
 JOIN gift_batches b ON b.id=c.batch_id JOIN plans p ON p.id=b.offer->>'plan'
 WHERE c.owner IS NOT NULL AND c.activated_at=0 AND a.expires<=$1 AND NOT a.suspended AND a.closed_at=0
 AND NOT EXISTS(SELECT FROM orders o WHERE o.account_id=a.id AND o.status='pending')
 AND (SELECT count(*) FROM active_devices d WHERE d.account_id=a.id)<=coalesce(nullif(coalesce(a.custom_devices,CASE WHEN a.plan_id=p.id THEN a.held_devices END,p.device_limit),0)::int,2147483647)
 AND EXISTS(SELECT 1`+enabledBinding+`)
 ORDER BY a.expires,a.id LIMIT 250`, now)
	if e != nil {
		return e
	}
	users, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return e
	}
	for _, uid := range users {
		q := &request{Context: ctx, account: uid}
		e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if e := lockPlan(q, tx); e != nil {
				return e
			}
			if e := lockAccount(q, tx, uid); e != nil {
				return e
			}
			var hash, name string
			var v api.GiftOffer
			err := tx.QueryRow(ctx, `SELECT c.hash,b.name,b.offer FROM gift_batch_cards c JOIN accounts a ON a.id=c.owner JOIN gift_batches b ON b.id=c.batch_id
 WHERE c.owner=$1 AND c.activated_at=0 AND a.expires<=$2 AND NOT a.suspended AND a.closed_at=0
 AND NOT EXISTS(SELECT FROM orders WHERE account_id=$1 AND status='pending') FOR UPDATE OF c`, uid, now).Scan(&hash, &name, &v)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if _, _, err = checkGiftPlan(q, tx, v.Plan); err != nil {
				var missing *missingCoverage
				if errors.As(err, &missing) || errors.Is(err, api.Error{Code: "remove_devices_first"}) {
					return nil
				}
				return err
			}
			if err = activateGift(q, tx, hash, v, now); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE gift_batch_cards SET activated_at=$1 WHERE hash=$2", now, hash); err != nil {
				return err
			}
			return marketingEvent(ctx, tx, uid, "gift", hash, "预约套餐已生效", name, now)
		})
		if e != nil {
			return e
		}
	}
	return nil
}
