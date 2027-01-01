-- $1 inclusive start of local day, $2 exclusive end, $3 granularity, $4 platform.
-- Only expand the 24 bits when looking at one day. Deduplicate once per
-- interval and independently for the entire range, even across platforms.
WITH activity AS (
 SELECT d.account_id,a.device_id,a.day+3600::bigint*h AS at
 FROM device_active_days a
 JOIN devices d ON d.id=a.device_id
 JOIN accounts u ON u.id=d.account_id AND u.closed_at=0 AND u.deleted_at=0
 CROSS JOIN generate_series(0,CASE WHEN $3::bigint=3600 THEN 23 ELSE 0 END) h
 WHERE a.day>=$1::bigint AND a.day<$2::bigint AND ($4='' OR a.platform=$4)
  AND ($3<>3600 OR (a.hours & (1<<h))<>0)
  AND a.day+3600::bigint*h<$2
), active AS (
 SELECT coalesce(at,0) AS at,count(DISTINCT account_id) AS active_users,count(DISTINCT device_id) AS active_devices
 FROM activity GROUP BY GROUPING SETS((),(at))
), sampled AS (
 SELECT coalesce(at,0) AS at,max(peak_users) AS peak_users,max(peak_devices) AS peak_devices,
  max(online_peak_users) AS online_peak_users,max(online_peak_devices) AS online_peak_devices,
  sum(online_samples) AS online_samples,sum(samples) AS samples,sum(incomplete) AS incomplete
 FROM (SELECT $1+((bucket-$1)/$3)*$3 AS at,peak_users,peak_devices,samples,incomplete,online_peak_users,online_peak_devices,online_samples
  FROM device_vpn_hours WHERE bucket>=$1 AND bucket<$2 AND platform=$4) s
 GROUP BY GROUPING SETS((),(at))
), points AS (
 SELECT t.at,coalesce(a.active_users,0) AS active_users,coalesce(a.active_devices,0) AS active_devices,
  coalesce(s.peak_users,0) AS peak_users,coalesce(s.peak_devices,0) AS peak_devices,
  coalesce(s.online_peak_users,0) AS online_peak_users,coalesce(s.online_peak_devices,0) AS online_peak_devices,
  coalesce(s.online_samples,0) AS online_samples,coalesce(s.samples,0) AS samples,coalesce(s.incomplete,0) AS incomplete
 FROM (SELECT generate_series($1,$2-1,$3) AS at UNION ALL SELECT 0) t
 LEFT JOIN active a USING(at) LEFT JOIN sampled s USING(at)
)
SELECT (SELECT to_jsonb(p) FROM points p WHERE p.at=0),
 coalesce(jsonb_agg(p ORDER BY p.at) FILTER(WHERE p.at>0),'[]'::jsonb)
FROM points p
