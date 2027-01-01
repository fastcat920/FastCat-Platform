-- One MVCC snapshot for counters, distribution and drill-down. A location or
-- carrier belongs to just one representative device per account, even when
-- that account uses several different platforms and access networks.
WITH available AS (
 SELECT d.*,a.member_no,a.email,
  (d.session_state='active' AND d.activity>extract(epoch FROM now())-300) AS recent,
  coalesce(nullif(split_part(d.location,' · ',1),''),'未识别') AS country_name
 FROM device_roster d JOIN accounts a ON a.id=d.account_id
 WHERE a.closed_at=0 AND a.deleted_at=0
 AND (d.device_state='removed')=($4='removed')
 AND ($7='' OR d.vpn_state=$7)
 AND ($3='' OR coalesce(nullif(d.platform,''),'unknown')=$3)
 AND ($5='' OR strpos(lower(a.email),lower($5))>0 OR a.member_no::text=$5
   OR strpos(lower(d.name),lower($5))>0 OR lower(right(d.id,8))=lower($5)
   OR strpos(lower(d.location),lower($5))>0 OR strpos(lower(d.isp),lower($5))>0
   OR strpos(lower(d.version),lower($5))>0)
), classified AS (
 SELECT a.*,
  CASE $1
   WHEN 'version' THEN coalesce(nullif(platform,''),'unknown')||'/'||version||'/'||build::text
   WHEN 'platform' THEN coalesce(nullif(platform,''),'unknown')
   WHEN 'country' THEN country_name
   WHEN 'region' THEN country_name||CASE WHEN region='' OR region=country_name THEN '' ELSE ' · '||region END
   WHEN 'isp' THEN coalesce(nullif(isp,''),'未识别')
   ELSE '' END AS bucket,
  CASE WHEN $1 IN ('country','region','isp') THEN
    row_number() OVER(PARTITION BY account_id ORDER BY activity DESC,located_at DESC,id)
   ELSE 1 END AS priority
 FROM available a WHERE $4 IN ('','signed_in') OR ($4='active' AND recent) OR device_state=$4
), selected AS MATERIALIZED (
 SELECT * FROM classified WHERE priority=1 AND ($2='' OR bucket=$2)
), distribution AS (
 SELECT bucket AS key,
  CASE WHEN $1 IN ('platform','version') THEN min(platform) ELSE '' END AS platform,
  CASE WHEN $1='version' THEN min(version) ELSE '' END AS version,
  CASE WHEN $1='version' THEN min(build) ELSE 0 END AS build,
  count(*) AS devices,count(DISTINCT account_id) AS users,
  count(DISTINCT account_id) FILTER(WHERE recent) AS active_users,
  count(DISTINCT account_id) FILTER(WHERE device_state='online') AS online_users,
  count(*) FILTER(WHERE device_state='online') AS online_devices,
  count(DISTINCT account_id) FILTER(WHERE vpn_state='online') AS vpn_users,
  count(*) FILTER(WHERE vpn_state='online') AS vpn_devices
 FROM selected WHERE $1<>'devices' AND $2='' GROUP BY bucket
), breakdown AS (
 SELECT * FROM distribution ORDER BY users DESC,devices DESC,key LIMIT 30 OFFSET $6
), page AS (
 SELECT right(id,8) AS ref,member_no,email,name,platform,os_version,version,build,
  location,isp,located_at,session_state,vpn_state,activity AS last_seen,
  device_state AS state,removed_at,last_online
 FROM selected WHERE $1='devices' OR $2<>'' ORDER BY device_state='online' DESC,removed_at DESC,last_online DESC,activity DESC,id LIMIT 30 OFFSET $6
)
SELECT extract(epoch FROM now())::bigint,count(DISTINCT account_id),count(*),
 count(*) FILTER(WHERE session_state='active'),
 count(DISTINCT account_id) FILTER(WHERE recent),
 count(DISTINCT account_id) FILTER(WHERE device_state='online'),
 count(*) FILTER(WHERE device_state='online'),
 count(DISTINCT account_id) FILTER(WHERE vpn_state='online'),
 count(*) FILTER(WHERE vpn_state='online'),count(*) FILTER(WHERE vpn_state='unknown'),
 count(*) FILTER(WHERE location<>''),
 CASE WHEN $1='devices' OR $2<>'' THEN count(*) ELSE (SELECT count(*) FROM distribution) END,
 coalesce((SELECT jsonb_agg(b ORDER BY b.users DESC,b.devices DESC,b.key) FROM breakdown b),'[]'::jsonb),
 coalesce((SELECT jsonb_agg(p) FROM page p),'[]'::jsonb)
FROM selected
