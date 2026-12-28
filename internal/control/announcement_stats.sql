-- One statement gives all counters the same snapshot. No user fields or
-- delivery addresses are returned. Only issuance targets form the denominator
-- for the read rate, even if an account becomes eligible after publication.
WITH item AS (
 SELECT id,round,starts FROM announcement_list WHERE id=$1
), generations AS (
 SELECT round FROM item
 UNION SELECT round FROM announcement_runs WHERE article=$1
 UNION SELECT 0 WHERE EXISTS(SELECT FROM announcement_receipts WHERE article=$1 AND round=0)
 OR EXISTS(SELECT FROM announcement_page_views WHERE article=$1 AND round=0)
), releases AS (
 SELECT g.round,coalesce(r.starts,i.starts) AS starts,coalesce(r.issued,0) AS issued,coalesce(r.cancelled,false) AS cancelled,
 coalesce(p.views,0) AS "pageViews"
 FROM generations g CROSS JOIN item i
 LEFT JOIN announcement_runs r ON r.article=i.id AND r.round=g.round
 LEFT JOIN announcement_page_views p ON p.article=i.id AND p.round=g.round
), recipients AS MATERIALIZED (
 SELECT r.round,e.id,e.target,e.processed
 FROM releases r JOIN notification_events e ON e.ref=$1||'/'||r.round::text
 AND e.kind IN ('announcement.normal','announcement.important','announcement.maintenance','announcement.urgent','announcement.marketing')
 AND NOT e.fields @> '{"preview":"yes"}'::jsonb
), activity AS (
 SELECT coalesce(e.round,a.round) AS round,
 count(e.id) AS targets,
 count(*) FILTER (WHERE e.processed=0) AS pending,
 count(*) FILTER (WHERE a.shown>0) AS banners,
 count(*) FILTER (WHERE a.prompted>0) AS prompts,
 count(*) FILTER (WHERE a.received>0) AS received,
 count(*) FILTER (WHERE a.read_at>0) AS readers,
 count(*) FILTER (WHERE a.read_at>0 AND e.id IS NOT NULL) AS "targetReaders",
 count(*) FILTER (WHERE a.opened>0) AS opened,
 count(*) FILTER (WHERE a.opened>0 AND e.id IS NOT NULL) AS "targetOpens",
 count(*) FILTER (WHERE a.opened>0 AND a.first_surface='member') AS "memberOpens",
 count(*) FILTER (WHERE a.opened>0 AND a.first_surface='app') AS "appOpens"
 FROM recipients e FULL JOIN (SELECT * FROM announcement_receipts WHERE article=$1) a
 ON a.round=e.round AND a.account_id=e.target
 GROUP BY 1
), jobs AS MATERIALIZED (
 SELECT e.round,d.channel,d.state,d.code,e.target,d.attempts
 FROM recipients e JOIN notification_messages m ON m.event_id=e.id AND m.recipient=e.target AND m.ann_round=e.round
 JOIN notification_deliveries d ON d.message_id=m.id
), channels AS (
 SELECT round,channel,count(*) AS total,sum(attempts) AS attempts,
 count(*) FILTER (WHERE state='accepted') AS accepted,
 count(DISTINCT target) FILTER (WHERE state='accepted') AS accounts,
 count(*) FILTER (WHERE state IN ('queued','sending')) AS waiting,
 count(*) FILTER (WHERE state='failed') AS failed,
 count(*) FILTER (WHERE state='unknown') AS uncertain,
 count(*) FILTER (WHERE state='skipped') AS skipped
 FROM jobs GROUP BY round,channel
), reasons AS (
 SELECT round,channel,state,code,count(*) AS total
 FROM jobs WHERE state IN ('failed','skipped','unknown')
 GROUP BY round,channel,state,code
), results AS (
 SELECT r.round,to_jsonb(r)||coalesce(to_jsonb(a)-'round','{}'::jsonb)||jsonb_build_object(
 'channels',coalesce((SELECT jsonb_agg(to_jsonb(c)-'round' ORDER BY c.channel) FROM channels c WHERE c.round=r.round),'[]'::jsonb),
 'reasons',coalesce((SELECT jsonb_agg(to_jsonb(x)-'round' ORDER BY x.total DESC,x.channel,x.code) FROM reasons x WHERE x.round=r.round),'[]'::jsonb)
 ) AS stats
 FROM releases r LEFT JOIN activity a ON a.round=r.round
)
SELECT coalesce(jsonb_agg(stats ORDER BY round DESC),'[]'::jsonb) FROM results
