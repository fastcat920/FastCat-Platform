package control

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed notifications_business.sql
var businessNotificationSchema string

type automationSettings struct {
	Revision    int64 `json:"revision"`
	Offers      bool  `json:"offers"`
	Daily       bool  `json:"daily"`
	Minute      int   `json:"minute"`
	Offset      int   `json:"offset"`
	LargeAmount int64 `json:"largeAmount"`
}

func automationConfig(ctx context.Context, db channelReader) (a automationSettings, err error) {
	err = db.QueryRow(ctx, "SELECT revision,offers,daily,minute,utc_offset,large_amount FROM notification_automation WHERE singleton").Scan(&a.Revision, &a.Offers, &a.Daily, &a.Minute, &a.Offset, &a.LargeAmount)
	return
}
func (s *Server) changeAutomation(q *request) (any, error) {
	var a automationSettings
	if q.decode(&a) != nil || a.Revision < 0 || a.Minute < 0 || a.Minute > 1439 || a.Offset < -720 || a.Offset > 840 || a.LargeAmount < 0 || a.LargeAmount > 1000000000000 {
		return nil, bad
	}
	res, err := s.DB.Exec(q, `UPDATE notification_automation SET offers=$2,daily=$3,minute=$4,utc_offset=$5,large_amount=$6,
 next_member=CASE WHEN $2 IS DISTINCT FROM offers THEN '' ELSE next_member END,revision=revision+1 WHERE singleton AND revision=$1`, a.Revision, a.Offers, a.Daily, a.Minute, a.Offset, a.LargeAmount)
	if err == nil && res.RowsAffected() != 1 {
		return nil, conflict
	}
	return true, err
}
func (s *Server) automation(q *request) (any, error) {
	a, err := automationConfig(q, s.DB)
	if err != nil {
		return nil, err
	}
	var report string
	var scanned int64
	if err = s.DB.QueryRow(q, "SELECT last_report,last_scan FROM notification_automation WHERE singleton").Scan(&report, &scanned); err != nil {
		return nil, err
	}
	end, _ := reportDay(time.Now().Unix(), a)
	fields, err := dailyReport(q, s.DB, end)
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": a, "preview": fields, "lastReport": report, "lastScan": scanned}, nil
}
func reportDay(now int64, a automationSettings) (time.Time, bool) {
	t := time.Unix(now, 0).In(time.FixedZone("report", a.Offset*60))
	end := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	return end, !t.Before(end.Add(time.Duration(a.Minute) * time.Minute))
}

// Receipts are settled external payments. Do not count wallet deductions
// twice or subtract a refund from the original sale's accounting day.
func dailyReport(ctx context.Context, db channelReader, end time.Time) (map[string]string, error) {
	start := end.AddDate(0, 0, -1)
	var fields map[string]string
	err := db.QueryRow(ctx, `WITH paid AS (
 SELECT account_id,coalesce((quote->>'payable')::bigint,0) AS amount,quote->>'kind' AS kind
 FROM orders WHERE status='paid' AND paid>=$1::bigint AND paid<$2::bigint
 )
 SELECT jsonb_build_object(
 'new_users',(SELECT count(*) FROM accounts WHERE registered_at>=$1 AND registered_at<$2)::text,
 'payers',count(DISTINCT account_id) FILTER(WHERE amount>0)::text,
 'amount','¥'||round(coalesce(sum(amount),0)/100,2)::text,
 'refunds','¥'||round((SELECT coalesce(sum(amount),0) FROM refunds WHERE created>=$1 AND created<$2)/100,2)::text,
 'orders',count(*)::text,
 'tickets',(SELECT count(*) FROM support_threads WHERE created>=to_timestamp($1) AND created<to_timestamp($2))::text,
 'traffic',(SELECT notice_data_size(coalesce(sum(coalesce(billed,up+down)),0)::bigint) FROM usage_batches WHERE received_at>=to_timestamp($1) AND received_at<to_timestamp($2))
 ) FROM paid`, start.Unix(), end.Unix()).Scan(&fields)
	if err != nil {
		return nil, err
	}
	fields["date"] = start.Format("2006-01-02")
	fields["summary"] = fmt.Sprintf("已支付 %s 笔，计费流量 %s，新会话 %s 个。", fields["orders"], fields["traffic"], fields["tickets"])
	return fields, nil
}
func (s *Server) scanDaily(ctx context.Context, now int64) error {
	a, err := automationConfig(ctx, s.DB)
	if err != nil || !a.Daily {
		return err
	}
	end, due := reportDay(now, a)
	if !due {
		return nil
	}
	date := end.AddDate(0, 0, -1).Format("2006-01-02")
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE notification_automation SET last_report=$2 WHERE singleton AND revision=$1 AND daily AND last_report<$2", a.Revision, date)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		fields, err := dailyReport(ctx, tx, end)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `SELECT notify_enqueue('business.daily',$1,'',$2,$3)`, date, fields, now)
		return err
	})
}

// All checks, including stock, device limits, upgrades and discounts, use
// exactly the offers shown in the authenticated store. No checkout is made.
func eligibleOffers(ctx context.Context, tx pgx.Tx, uid string, now int64) (map[string]api.PeriodEstimate, error) {
	q := &request{Context: ctx, account: uid}
	var products []api.CatalogItem
	if err := fillPersonalCatalog(q, tx, nil, now, &products); err != nil {
		return nil, err
	}
	return eligibleCampaigns(products, now), nil
}
func (s *Server) scanOffers(ctx context.Context, now int64) error {
	var enabled bool
	var revision int64
	var cursor string
	err := s.DB.QueryRow(ctx, "SELECT offers,next_member,revision FROM notification_automation WHERE singleton").Scan(&enabled, &cursor, &revision)
	if err != nil || !enabled {
		return err
	}
	// Keep the event uniqueness key shared with legacy clients visiting the
	// store concurrently. Used, locked and short-lived vouchers are omitted.
	_, err = s.DB.Exec(ctx, `INSERT INTO marketing_events(account_id,topic,reference,title,body,created)
 SELECT c.account_id,'coupon_ending',c.id,'优惠券将在 24 小时内到期',coalesce(c.data->>'title','优惠券'),$1::bigint FROM coupons c JOIN accounts a ON a.id=c.account_id
 WHERE NOT a.suspended AND a.closed_at=0 AND c.used IS NULL AND c.reserved IS NULL AND c.voided_at=0
 AND (c.data->>'from')::bigint<=$1 AND (c.data->>'until')::bigint>$1 AND (c.data->>'until')::bigint<=$1+86400
 AND (c.data->>'until')::bigint-(c.data->>'from')::bigint>86400
 AND NOT EXISTS(SELECT FROM marketing_events m WHERE m.account_id=c.account_id AND m.topic='coupon_ending' AND m.reference=c.id)
 ORDER BY c.id LIMIT 1000 ON CONFLICT DO NOTHING`, now)
	if err != nil {
		return err
	}
	rows, err := s.DB.Query(ctx, `SELECT a.id FROM accounts a WHERE NOT a.suspended AND a.closed_at=0 AND a.id>$1 AND EXISTS(
 SELECT FROM promotions p WHERE p.config->>'enabled'='true' AND p.config->>'notify'='true'
 AND (p.config->>'from')::bigint<=$2::bigint AND (p.config->>'until')::bigint>$2
 AND NOT EXISTS(SELECT FROM marketing_events m WHERE m.account_id=a.id AND m.topic='promotion' AND m.reference=p.id::text))
 ORDER BY a.id LIMIT 100`, cursor, now)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	next := ""
	for _, id := range ids {
		err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			offers, err := eligibleOffers(ctx, tx, id, now)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			for ref, p := range offers {
				if err := marketingEvent(ctx, tx, id, "promotion", ref, p.Campaign, p.Banner, now); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		next = id
	}
	if len(ids) < 100 {
		next = ""
	}
	_, err = s.DB.Exec(ctx, "UPDATE notification_automation SET next_member=$1,last_scan=$2 WHERE singleton AND revision=$3 AND next_member=$4 AND offers", next, now, revision, cursor)
	return err
}

func (s *Server) currentReward(ctx context.Context, tx pgx.Tx, uid string, data map[string]string, now int64, read *int64) (bool, error) {
	if data["reward_id"] == "" || data["preview"] == "yes" {
		return true, nil
	}
	id, err := strconv.ParseInt(data["reward_id"], 10, 64)
	if err != nil || id < 1 {
		return false, nil
	}
	var topic, ref string
	// Take the same lock as both receipt APIs before creating the projection.
	sql := `SELECT topic,reference,read_at FROM marketing_events WHERE id=$1 AND account_id=$2`
	if read != nil {
		sql += " FOR UPDATE"
	} else {
		read = new(int64)
	}
	err = tx.QueryRow(ctx, sql, id, uid).Scan(&topic, &ref, read)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch topic {
	case "promotion":
		offers, err := eligibleOffers(ctx, tx, uid, now)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		_, ok := offers[ref]
		return ok, err
	case "coupon", "coupon_ending":
		var ok bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM coupons WHERE id=$1 AND account_id=$2 AND reserved IS NULL AND used IS NULL AND voided_at=0 AND (data->>'until')::bigint>$3)`, ref, uid, now).Scan(&ok)
		return ok, err
	}
	return true, nil
}
func (s *Server) businessFresh(ctx context.Context, j noticeJob, now int64) (bool, error) {
	if j.fields["preview"] == "yes" {
		return true, nil
	}
	if j.kind == "business.withdrawal" {
		var pending bool
		err := s.DB.QueryRow(ctx, "SELECT EXISTS(SELECT FROM withdrawals WHERE id=$1 AND status='requested')", j.fields["resource"]).Scan(&pending)
		return pending, err
	}
	if j.fields["reward_id"] == "" {
		return true, nil
	}
	var ok bool
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		ok, err = s.currentReward(ctx, tx, j.uid, j.fields, now, nil)
		return err
	})
	return ok, err
}

func (s *Server) scheduleOffers(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		now := time.Now().Unix()
		s.notificationSchedule(ctx, "offers", now, 15, s.scanOffers)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
