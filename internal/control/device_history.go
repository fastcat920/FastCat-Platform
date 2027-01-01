package control

import (
	"context"
	_ "embed"
	"log"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

//go:embed device_history.sql
var deviceHistorySchema string

//go:embed device_trends.sql
var deviceTrendsSQL string

var deviceZone = time.FixedZone("UTC+8", 8*3600)

const deviceHistoryDays = 90

func deviceDay(t time.Time) time.Time {
	y, m, d := t.In(deviceZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, deviceZone)
}

func trendBounds(f api.DeviceTrendQuery, now time.Time) (from, end time.Time, ok bool) {
	today := deviceDay(now)
	end = today.AddDate(0, 0, 1)
	if f.Period != "custom" && (f.From != "" || f.Until != "") {
		return
	}
	switch f.Period {
	case "today":
		from = today
	case "yesterday":
		from, end = today.AddDate(0, 0, -1), today
	case "7d":
		from = end.AddDate(0, 0, -7)
	case "30d":
		from = end.AddDate(0, 0, -30)
	case "custom":
		start, e1 := time.ParseInLocation("2006-01-02", f.From, deviceZone)
		last, e2 := time.ParseInLocation("2006-01-02", f.Until, deviceZone)
		if e1 != nil || e2 != nil || last.Before(start) || last.After(today) || start.Before(end.AddDate(0, 0, -deviceHistoryDays)) {
			return
		}
		from, end = start, last.AddDate(0, 0, 1)
	default:
		return
	}
	return from, end, true
}

func (s *Server) deviceTrends(q *request) (any, error) {
	var f api.DeviceTrendQuery
	if q.decode(&f) != nil || !devicePlatformFilter(f.Platform) {
		return nil, bad
	}
	now := time.Now()
	from, end, ok := trendBounds(f, now)
	if !ok {
		return nil, bad
	}
	step := int64(86400)
	out := api.DeviceTrends{Hourly: end.Sub(from) == 24*time.Hour}
	if out.Hourly {
		step = 3600
	}
	ctx, cancel := context.WithTimeout(q, 8*time.Second)
	defer cancel()
	// Exclude future hours of today. A missing sample is not a measured zero.
	err := s.DB.QueryRow(ctx, deviceTrendsSQL, from.Unix(), min(end.Unix(), now.Unix()+1), step, f.Platform).Scan(&out.Total, &out.Points)
	return out, err
}

const collectDevicePeaks = `WITH per_platform AS MATERIALIZED (
 SELECT coalesce(nullif(d.platform,''),'unknown') AS platform,d.id,d.account_id,d.vpn_state,d.device_state,d.last_online
 FROM device_summary d
 JOIN accounts a ON a.id=d.account_id AND a.closed_at=0 AND a.deleted_at=0
 WHERE d.device_state='online' OR d.vpn_state='unknown'
), remembered AS (
 UPDATE sessions s SET vpn_seen=d.last_online FROM per_platform d
 WHERE d.vpn_state='online' AND s.device_id=d.id AND s.vpn_seen<d.last_online
 AND NOT s.revoked AND s.expires>extract(epoch FROM now())
), counts AS (
 SELECT coalesce(platform,'') AS platform,
  count(DISTINCT account_id) FILTER(WHERE vpn_state='online') AS users,
  count(*) FILTER(WHERE vpn_state='online') AS devices,
  count(DISTINCT account_id) FILTER(WHERE device_state='online') AS online_users,
  count(*) FILTER(WHERE device_state='online') AS online_devices,
  coalesce(bool_or(vpn_state='unknown'),false)::int AS incomplete
 FROM per_platform GROUP BY GROUPING SETS((),(platform))
)
INSERT INTO device_vpn_hours AS h(bucket,platform,peak_users,peak_devices,samples,incomplete,last_minute,
 online_peak_users,online_peak_devices,online_samples)
SELECT $1,p.platform,coalesce(c.users,0),coalesce(c.devices,0),1,coalesce(c.incomplete,0),$2,
 coalesce(c.online_users,0),coalesce(c.online_devices,0),1
FROM (VALUES(''),('ios'),('tvos'),('macos'),('android'),('windows'),('linux'),('unknown')) p(platform)
LEFT JOIN counts c USING(platform)
ON CONFLICT(bucket,platform) DO UPDATE SET
 peak_users=greatest(h.peak_users,excluded.peak_users),peak_devices=greatest(h.peak_devices,excluded.peak_devices),
 online_peak_users=greatest(h.online_peak_users,excluded.online_peak_users),
 online_peak_devices=greatest(h.online_peak_devices,excluded.online_peak_devices),
 online_samples=h.online_samples+1,
 samples=h.samples+1,incomplete=h.incomplete+excluded.incomplete,last_minute=excluded.last_minute
WHERE h.last_minute<excluded.last_minute`

// Expire registrations without deleting their metering identity. Only a signed
// presence event or a confirmed tunnel extends activity. Legacy sessions use
// last_seen until their first presence event. A background poll is not a login.
// Skip rows held by login or revocation. A concurrent panel catches up next minute.
// Never restart the history window for a session that already expired earlier.
const expireOfflineRegistrations = `
WITH stale AS MATERIALIZED (
 SELECT d.id,s.digest,a.last_online+2592000 AS removed
 FROM sessions s JOIN devices d ON d.id=s.device_id
 CROSS JOIN LATERAL (SELECT greatest(coalesce(nullif(s.presence_at,0),d.last_seen),s.vpn_seen) AS last_online) a
 WHERE NOT d.revoked AND NOT s.revoked AND a.last_online>0
 AND s.expires>=a.last_online+2592000 AND a.last_online<extract(epoch FROM now()-interval '30 days')
 AND NOT EXISTS (SELECT FROM sessions other WHERE other.device_id=d.id AND NOT other.revoked AND other.digest<>s.digest AND other.expires>extract(epoch FROM now()))
 AND NOT EXISTS (SELECT FROM device_vpn v WHERE v.session_digest=s.digest AND v.vpn_state='online')
 LIMIT 200 FOR UPDATE OF d,s SKIP LOCKED
), retired AS (
 UPDATE devices d SET revoked=true,removed_at=stale.removed,removed_by='idle'
 FROM stale WHERE d.id=stale.id RETURNING stale.digest
), released AS (
 UPDATE sessions s SET revoked=true FROM retired WHERE s.digest=retired.digest RETURNING s.digest
)
DELETE FROM support_permissions WHERE session_digest IN (SELECT digest FROM released)`

// SampleDeviceStats is safe to run from multiple panel replicas. The database
// clock, transaction lock and last_minute prevent counting the same poll twice.
func (s *Server) SampleDeviceStats(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var now time.Time
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT now(),pg_try_advisory_xact_lock(76100541)").Scan(&now, &locked); err != nil || !locked {
			return err
		}
		bucket, minute := now.Unix()/3600*3600, now.Unix()/60
		var previous int64
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT last_minute FROM device_vpn_hours WHERE bucket=$1 AND platform=''),0)`, bucket).Scan(&previous); err != nil || previous >= minute {
			return err
		}
		if _, err := tx.Exec(ctx, expireOfflineRegistrations); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, collectDevicePeaks, bucket, minute); err != nil {
			return err
		}
		if previous == 0 {
			since := deviceDay(now).AddDate(0, 0, 1-deviceHistoryDays).Unix()
			if _, err := tx.Exec(ctx, `DELETE FROM device_vpn_hours WHERE bucket<$1`, since); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM device_active_days WHERE day<$1`, since)
			return err
		}
		return nil
	})
}

func (s *Server) RunDeviceStats(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		job, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := s.SampleDeviceStats(job)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("device statistics sample unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
