package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"slices"
	"strconv"
	"time"
)

// Poll a small, account-bound digest separately from VPN routing. Business
// transitions such as promotion start/end and coupon expiry are time-based.
// Do not include bytes in use, heartbeat timestamps or other high-rate fields.
func (s *Server) marketingStamp(q *request, now int64) (string, error) {
	var state []byte
	err := s.DB.QueryRow(q, `SELECT jsonb_build_array(
 a.id,a.plan_id,a.expires,a.expires>$2,a.period,a.bonus_bytes,a.member_bp,a.balance,a.commission,a.commission_debt,a.promoter_revision,a.invite_code,
 (SELECT revision FROM referral_policy),(SELECT revision FROM order_policy),
 (SELECT count(*) FROM devices WHERE account_id=a.id AND NOT revoked),
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id),
 (SELECT count(*) FROM accounts c WHERE c.inviter=a.id AND `+validInvitation+`),
 (SELECT max(id) FROM marketing_events WHERE account_id=a.id),
 (SELECT max(read_at) FROM marketing_events WHERE account_id=a.id),
 (SELECT count(*) FROM marketing_events WHERE account_id=a.id AND read_at=0),
 (SELECT jsonb_agg(jsonb_build_array(c.id,c.reserved IS NOT NULL,
 (c.data->>'from')::bigint<=$2,(c.data->>'until')::bigint<=$2,(c.data->>'until')::bigint<=$2+86400::bigint) ORDER BY c.id)
 FROM coupons c WHERE c.account_id=a.id AND c.used IS NULL AND c.voided_at=0),
 (SELECT jsonb_agg(jsonb_build_array(p.id,p.revision,
 a.expires<=($2-coalesce((p.config->'scope'->>'lapsed_days')::bigint,0)*86400)) ORDER BY p.id) FROM promotions p
 WHERE p.config->>'enabled'='true' AND (p.config->>'from')::bigint<=$2 AND (p.config->>'until')::bigint>$2),
 (SELECT jsonb_agg(jsonb_build_array(p.plan_id,p.updated_at,l.name,l.quota,l.device_limit,l.display_rank,
 (SELECT count(*) FROM jsonb_array_elements(p.config->'prices') v WHERE (v->'campaign'->>'from')::bigint<=$2 AND (v->'campaign'->>'until')::bigint>$2)) ORDER BY p.plan_id)
 FROM products p JOIN plans l ON p.plan_id=l.id WHERE p.plan_id=a.plan_id OR p.config->>'visible'='true'),
 (SELECT id FROM orders WHERE account_id=a.id AND status='pending'),
 (SELECT max(seq) FROM money_ledger WHERE account_id=a.id))
 FROM accounts a WHERE a.id=$1 AND NOT suspended AND closed_at=0`, q.account, now).Scan(&state)
	if err != nil {
		return "", err
	}
	return api.Hash(state), nil
}

func (s *Server) marketingVersion(q *request) (any, error) {
	v, e := s.marketingStamp(q, time.Now().Unix())
	return map[string]string{"version": v}, e
}

func (s *Server) markMarketingRead(q *request) (any, error) {
	var v api.MarketingRead
	if q.decode(&v) != nil || len(v.IDs) < 1 || len(v.IDs) > 50 {
		return nil, bad
	}
	_, e := s.DB.Exec(q, `UPDATE marketing_events SET read_at=$3 WHERE account_id=$1 AND id=ANY($2::bigint[]) AND read_at=0`, q.account, v.IDs, time.Now().Unix())
	return api.Result{OK: true}, e
}

func eligibleCampaigns(products []api.CatalogItem, now int64) map[string]api.PeriodEstimate {
	eligible := map[string]api.PeriodEstimate{}
	for _, p := range products {
		if p.Offer == nil {
			continue
		}
		for _, period := range p.Offer.Periods {
			if period.NotifyID == 0 || period.Until <= now {
				continue
			}
			id := strconv.FormatInt(period.NotifyID, 10)
			if _, ok := eligible[id]; !ok {
				eligible[id] = period
			}
		}
	}
	return eligible
}

// Restrict notices to the offers the authenticated customer can actually
// choose. A dismissed campaign stays dismissed across edits and devices.
func (s *Server) loadMarketing(q *request, v *api.WebOverview, now int64) error {
	eligible := eligibleCampaigns(v.Store, now)
	active := make([]string, 0, len(eligible))
	for ref := range eligible {
		active = append(active, ref)
	}
	// Marketing events contain internal references (including gift hashes).
	// Select only the fields intended for the recipient. No public OSS data.
	slices.Sort(active)
	return pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		for _, ref := range active {
			period := eligible[ref]
			if e := marketingEvent(q, tx, q.account, "promotion", ref, period.Campaign, period.Banner, now); e != nil {
				return e
			}
		}
		for _, c := range v.Coupons {
			if c.State == "available" && c.Until > now && c.Until-now <= 86400 && c.Until-c.From > 86400 {
				if e := marketingEvent(q, tx, q.account, "coupon_ending", c.ID, "优惠券将在 24 小时内到期", c.Title, now); e != nil {
					return e
				}
			}
		}
		rows, e := tx.Query(q, `SELECT id,topic,title,body,created,read_at>0,CASE WHEN topic='promotion' THEN reference ELSE '' END,
 count(*) FILTER(WHERE read_at=0) OVER()
 FROM marketing_events m WHERE account_id=$1 AND (topic<>'promotion' OR reference=ANY($2::text[]))
 AND (topic<>'coupon_ending' OR EXISTS(SELECT FROM coupons c WHERE c.id=m.reference AND c.account_id=$1 AND c.used IS NULL AND c.reserved IS NULL AND c.voided_at=0 AND (c.data->>'until')::bigint>$3))
 ORDER BY (read_at=0) DESC,id DESC LIMIT 30`, q.account, active, now)
		if e != nil {
			return e
		}
		v.Marketing.Items, e = pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.MarketingMessage, error) {
			var item api.MarketingMessage
			var ref string
			err := r.Scan(&item.ID, &item.Topic, &item.Title, &item.Body, &item.Time, &item.Read, &ref, &v.Marketing.Unread)
			switch item.Topic {
			case "coupon", "coupon_ending":
				item.Target = "coupons"
			case "promotion":
				offer := eligible[ref]
				item.Title = offer.Campaign
				item.Body = offer.Banner
				item.Target = "store"
			case "gift", "gift_waiting":
				item.Target = "gifts"
			case "reward", "reward_refund", "reward_pending":
				item.Target = "invite"
			default:
				item.Target = "home"
			}
			return item, err
		})
		return e
	})
}
