package control

import (
	"context"
	"github.com/jackc/pgx/v5"
	"log"
	"time"
)

// Fixed business windows use the entitlement's expiration / billing period,
// not the worker's current date. A service restart cannot re-arm a window.
func (s *Server) scanUserNotices(ctx context.Context, now int64) error {
	_, err := s.DB.Exec(ctx, `WITH members AS (
 SELECT a.id,a.expires,a.period,a.used,p.quota+a.bonus_bytes AS total,p.name
 FROM accounts a JOIN account_plans p ON p.account_id=a.id
 WHERE a.closed_at=0 AND NOT a.suspended AND a.expires>0 AND a.expires>$1::bigint-86400
 AND (a.expires<=$1+604800 OR a.used::numeric*100 >= (p.quota+a.bonus_bytes)::numeric*80)
 ), due AS (
 SELECT m.id,t.k,t.tag,m.expires,m.period,m.name,m.total,m.used FROM members m
 CROSS JOIN LATERAL(VALUES
 ('plan.expired',m.expires::text,m.expires<=$1),
 ('plan.expiring',m.expires::text||CASE WHEN m.expires<=$1+86400 THEN '/1' WHEN m.expires<=$1+259200 THEN '/3' ELSE '/7' END,m.expires>$1 AND m.expires<=$1+604800),
 ('traffic.low',m.period::text||CASE WHEN m.used::numeric*100<m.total::numeric*90 THEN '/80' ELSE '' END,m.expires>$1 AND m.used<m.total AND m.used::numeric*100>=m.total::numeric*80),
 ('traffic.empty',m.period::text,m.expires>$1 AND m.used>=m.total)
 ) AS t(k,tag,needed)
 WHERE t.needed AND NOT EXISTS(SELECT FROM notification_events e WHERE e.kind=t.k AND e.target=m.id AND e.ref=t.tag)
 ORDER BY m.id,t.k LIMIT 2500
 )
 INSERT INTO notification_events(kind,ref,target,fields,created,due)
 SELECT k,tag,id,jsonb_build_object('early',CASE WHEN tag LIKE '%/7' OR tag LIKE '%/80' THEN 'yes' ELSE 'no' END,'plan_name',name,'period',period::text,'expires',expires::text,
 'expire_date',to_char(to_timestamp(expires) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI'),
 'remaining_days',greatest(1,ceil((expires-$1)::numeric/86400))::text,
 'remaining_traffic',notice_data_size(total-used)), $1,$1 FROM due ON CONFLICT DO NOTHING`, now)
	return err
}
func userNoticeFresh(ctx context.Context, db channelReader, kind, uid string, data map[string]string, now int64) (bool, error) {
	if data["preview"] == "yes" {
		return true, nil
	}
	switch kind {
	case "client.update":
		var ok bool
		err := db.QueryRow(ctx, "SELECT EXISTS(SELECT 1"+releaseRecipient+")", releaseArgs(data, uid, now)...).Scan(&ok)
		return ok, err
	case "traffic.low", "traffic.empty", "traffic.reset", "plan.expiring", "plan.expired":
		var ok bool
		err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accounts a JOIN account_plans p ON p.account_id=a.id WHERE a.id=$1 AND
 CASE $2::text WHEN 'plan.expiring' THEN a.expires::text=$3 AND a.expires>$5 AND ($6<>'yes' OR a.expires>$5+259200)
 WHEN 'plan.expired' THEN a.expires::text=$3 AND a.expires<=$5
 WHEN 'traffic.low' THEN a.period::text=$4 AND a.expires>$5 AND a.used<p.quota+a.bonus_bytes AND a.used::numeric*100>=(p.quota+a.bonus_bytes)::numeric*CASE WHEN $6='yes' THEN 80 ELSE 90 END AND ($6<>'yes' OR a.used::numeric*100<(p.quota+a.bonus_bytes)::numeric*90)
 WHEN 'traffic.empty' THEN a.period::text=$4 AND a.expires>$5 AND a.used>=p.quota+a.bonus_bytes
 ELSE a.period::text=$4 AND a.expires>$5 END)`, uid, kind, data["expires"], data["period"], now, data["early"]).Scan(&ok)
		return ok, err
	}
	return true, nil
}

// Share the existing unique reminder key with old API replicas. Day three
// is a distinct reminder and only a configured central rule can send it.
func claimReminder(ctx context.Context, tx pgx.Tx, e noticeEvent, uid string) (bool, error) {
	if e.Fields["preview"] == "yes" {
		return true, nil
	}
	kind, cycle := "", ""
	switch e.Kind {
	case "marketing.coupon":
		return e.Fields["legacy_mail"] != "yes", nil
	case "plan.expiring":
		if e.Fields["remaining_days"] != "1" {
			return true, nil
		}
		kind, cycle = "expire", e.Fields["expires"]
	case "traffic.low":
		kind, cycle = "traffic", e.Fields["period"]
	default:
		return true, nil
	}
	result, err := tx.Exec(ctx, `INSERT INTO mail_reminded(account_id,kind,cycle) VALUES($1,$2,$3::text::bigint)
 ON CONFLICT(account_id,kind) DO UPDATE SET cycle=excluded.cycle WHERE mail_reminded.cycle<>excluded.cycle`, uid, kind, cycle)
	return result.RowsAffected() != 0, err
}
func (s *Server) notificationSchedule(ctx context.Context, key string, now, interval int64, scan func(context.Context, int64) error) {
	result, err := s.DB.Exec(ctx, `INSERT INTO notification_schedules(name,next_at) VALUES($1,$2)
 ON CONFLICT(name) DO UPDATE SET next_at=excluded.next_at WHERE notification_schedules.next_at<=$3`, key, now+interval, now)
	if err == nil && result.RowsAffected() > 0 {
		err = s.TrackJob(ctx, "通知/"+key, interval, func() error { return scan(ctx, now) })
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("notification %s schedule unavailable (%T)", key, err)
	}
}
func (s *Server) scheduleNotifications(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		now := time.Now().Unix()
		s.notificationSchedule(ctx, "user", now, 60, s.scanUserNotices)
		s.notificationSchedule(ctx, "daily", now, 60, s.scanDaily)
		s.notificationSchedule(ctx, "legacy-bot", now, 60, s.importPreviousBot)
		s.notificationSchedule(ctx, "client-retention", now, 300, s.expireNoticeClients)
		s.notificationSchedule(ctx, "desk", now, 10, s.scanDeskNotices)
		s.notificationSchedule(ctx, "network", now, 10, s.scanOpsNotices)
		s.notificationSchedule(ctx, "certificates", now, 300, s.scanCertNotices)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
