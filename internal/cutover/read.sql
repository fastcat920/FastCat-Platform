-- Produce a deterministic per-customer business record. No verifier,
-- active session, customer private key, payout destination, grant or API key.
WITH selected AS (
 SELECT a.* FROM accounts a JOIN handover_members m ON m.account_id=a.id
 WHERE m.batch=$1 AND ($2=0 OR m.wave=$2)
), entries AS (
 SELECT account_id,pocket,delta,after_value,event,reference,created,seq,
   sum(delta) OVER(PARTITION BY account_id,pocket ORDER BY seq) running
 FROM money_ledger JOIN selected a ON a.id=account_id
), money AS (
 SELECT account_id, coalesce(sum(delta) FILTER(WHERE pocket='balance'),0) wallet,
 coalesce(sum(delta) FILTER(WHERE pocket='commission'),0) commission,
 bool_and(running=after_value) valid,
 jsonb_agg(jsonb_build_array(pocket,delta,after_value,event,reference,created) ORDER BY seq) detail
 FROM entries GROUP BY account_id
), refunds_by_order AS (
 SELECT o.account_id,o.id AS order_id,o.status,o.quote->>'action' AS kind,
   (o.quote->>'payable')::bigint AS payable,o.payment_ref,
   r.reference,r.created,r.amount,r.state,r.reviewed_at,
   sum(r.amount) OVER(PARTITION BY o.id) AS returned
 FROM refunds r JOIN orders o ON o.id=r.order_id JOIN selected a ON a.id=o.account_id
), decisions AS (
 SELECT account_id, bool_or(state='review') pending,
   bool_and(status='paid' AND payment_ref IS NOT NULL AND payment_ref NOT LIKE 'internal-%'
     AND payable IS NOT NULL AND returned<=payable
     AND (state='review' OR (state='preserved' AND kind<>'deposit')
       OR (state IN ('debited','absorbed') AND kind='deposit'))) valid,
   jsonb_agg(jsonb_build_array(order_id,reference,amount,state,created,coalesce(reviewed_at,0))
    ORDER BY reference COLLATE "C") detail
 FROM refunds_by_order GROUP BY account_id
), campaigns AS (
 SELECT r.account_id,bool_and(c.account_id=r.account_id AND b.recipients=counts.sent) valid,
   jsonb_agg(jsonb_build_array(r.coupon_id,r.batch_id,b.created)
    ORDER BY r.coupon_id COLLATE "C") detail
 FROM coupon_recipients r JOIN selected a ON r.account_id=a.id
 JOIN coupons c ON c.id=r.coupon_id JOIN coupon_batches b ON r.batch_id=b.id
 JOIN (SELECT batch_id,count(*) sent FROM coupon_recipients GROUP BY batch_id) counts USING(batch_id)
 GROUP BY r.account_id
), tickets AS (
 SELECT t.account_id,bool_or(k.resolved IS NULL) pending,
   jsonb_agg(jsonb_build_array(k.id,k.topic,k.urgent,k.opened,k.resolved)
    ORDER BY k.seq) detail
 FROM support_tickets k JOIN support_threads t ON t.id=k.thread_id JOIN selected a ON t.account_id=a.id
 GROUP BY t.account_id
), expected_entries AS (
 SELECT o.account_id,t.pocket,t.event,o.id AS reference,t.amount
 FROM orders o JOIN selected a ON a.id=o.account_id
 CROSS JOIN LATERAL (VALUES
  ('balance','order',-(quote->>'balance')::bigint),
  ('balance','release',CASE WHEN status IN ('expired','cancelled') THEN (quote->>'balance')::bigint END),
  ('balance','deposit',CASE WHEN status='paid' AND quote->>'action'='deposit' THEN (quote->>'final')::bigint END)
 ) AS t(pocket,event,amount) WHERE amount<>0
 UNION ALL
 SELECT w.account_id,'commission',t.event,w.id,t.amount
 FROM withdrawals w JOIN selected a ON a.id=w.account_id
 CROSS JOIN LATERAL (VALUES ('withdraw',-w.amount),('withdrawal_return',CASE WHEN status='declined' THEN w.amount END))
 AS t(event,amount) WHERE t.amount IS NOT NULL
 UNION ALL SELECT account_id,'balance','refund',reference,-amount FROM refunds_by_order WHERE state='debited'
 UNION ALL SELECT owner,'balance','gift',hash,amount FROM gifts JOIN selected a ON a.id=owner
 UNION ALL SELECT account_id,'balance','transfer',reference,-delta FROM entries
   WHERE pocket='commission' AND event='transfer' AND delta<0
), inconsistent AS (
 SELECT DISTINCT coalesce(x.account_id,y.account_id) account_id
 FROM expected_entries x FULL JOIN (
   SELECT * FROM entries WHERE event NOT IN ('referral','opening')
     AND NOT (event='transfer' AND pocket='commission' AND delta<0)
 ) y USING(account_id,pocket,event,reference)
 WHERE x.amount IS DISTINCT FROM y.delta
 UNION SELECT e.account_id FROM entries e
 LEFT JOIN orders o ON e.reference=o.id AND o.status='paid' AND o.quote->>'action'='purchase'
 LEFT JOIN accounts buyer ON buyer.id=o.account_id
 WHERE e.event='referral' AND (buyer.inviter IS DISTINCT FROM e.account_id OR e.pocket<>'commission'
    OR e.delta<=0 OR e.delta>(o.quote->>'final')::bigint)
), usage_rows AS (
 -- Each grant retains its rate when a line changes. Old unpriced rows use 1x.
 SELECT d.account_id,g.period,b.agent_id,b.batch_id,b.up,b.down,g.rate_bp,
   coalesce(b.billed,b.up+b.down) charge,(b.up::numeric+b.down)*g.rate_bp AS units,
   b.billed IS NOT NULL OR g.rate_bp=10000 AS priced
 FROM usage_batches b JOIN grants g ON g.id=b.grant_id JOIN sessions s ON s.digest=g.session_digest
 JOIN devices d ON d.id=s.device_id JOIN selected a ON a.id=d.account_id
), term_usage AS (
 SELECT account_id,period,sum(units) units,sum(charge) charged,
   bool_and(priced AND charge BETWEEN div(units,10000) AND div(units+9999,10000)) plausible
 FROM usage_rows GROUP BY account_id,period
), carry AS (
 SELECT c.account_id,c.period,c.fraction FROM usage_carry c JOIN selected a ON a.id=c.account_id
), traffic AS (
 SELECT account_id,coalesce(sum(charged) FILTER(WHERE period=a.current_period),0) current_used,
   bool_and(term.plausible IS TRUE AND term.charged=div(term.units,10000)
    AND mod(term.units,10000)=coalesce(c.fraction,0)) valid,
   jsonb_agg(jsonb_build_array(period,c.fraction) ORDER BY period) FILTER(WHERE c.fraction>0) residue
 FROM term_usage term FULL JOIN carry c USING(account_id,period)
 JOIN (SELECT id,period AS current_period FROM selected) a ON a.id=coalesce(term.account_id,c.account_id)
 GROUP BY account_id
), samples AS (
 SELECT account_id,
   jsonb_agg(jsonb_build_array(period,agent_id,batch_id,up,down) ORDER BY agent_id,batch_id) detail,
   jsonb_agg(jsonb_build_array(period,agent_id,batch_id,rate_bp,charge) ORDER BY agent_id,batch_id)
     FILTER(WHERE rate_bp<>10000) rated
 FROM usage_rows GROUP BY account_id
)
SELECT m.old_id,m.account_id,m.owner,m.baseline,m.wave,
 coalesce(money.valid,true) AND coalesce(money.wallet,0)=a.balance AND coalesce(money.commission,0)=a.commission
 AND coalesce(traffic.valid,true) AND coalesce(decisions.valid,true) AND coalesce(campaigns.valid,true)
 AND a.period>=m.old_period AND (CASE WHEN a.period=m.old_period THEN m.old_usage ELSE 0 END)+coalesce(traffic.current_used,0)=a.used
 AND m.identity_hash=encode(sha256(convert_to(a.email,'UTF8')),'hex')
 AND NOT EXISTS(SELECT 1 FROM inconsistent i WHERE i.account_id=a.id)
 AND a.suspended=(m.disabled OR m.owner NOT IN ('live','retired'))
 AND NOT EXISTS(SELECT 1 FROM coupons c WHERE c.account_id=a.id AND c.used IS NOT NULL AND NOT EXISTS
  (SELECT 1 FROM orders o WHERE o.account_id=a.id AND o.id=c.used AND o.status='paid' AND o.quote->>'coupon_id'=c.id))
 AND NOT EXISTS(SELECT 1 FROM orders o WHERE o.account_id=a.id AND o.status='paid' AND (o.paid IS NULL OR
   (coalesce(o.quote->>'coupon_id','')<>'' AND NOT EXISTS(SELECT 1 FROM coupons c WHERE c.id=o.quote->>'coupon_id' AND c.used=o.id AND c.account_id=a.id)) OR
   (o.quote->>'payable')::bigint+(o.quote->>'balance')::bigint<>(o.quote->>'final')::bigint OR
   (o.quote->>'final')::bigint+(o.quote->>'member')::bigint+(o.quote->>'activity')::bigint+(o.quote->>'coupon')::bigint<>(o.quote->>'original')::bigint))
 AS balanced,
 coalesce(decisions.pending,false) OR coalesce(tickets.pending,false) OR
 EXISTS(SELECT 1 FROM orders o WHERE o.account_id=a.id AND o.status='pending') OR
 EXISTS(SELECT 1 FROM withdrawals w WHERE w.account_id=a.id AND w.status='requested') OR
 EXISTS(SELECT 1 FROM coupons c WHERE c.account_id=a.id AND c.reserved IS NOT NULL) AS pending,
 EXISTS(SELECT 1 FROM plan_lines l JOIN available_lines good ON good.id=l.line_id WHERE l.plan_id=a.plan_id) AS has_line,
 jsonb_build_object('old',m.old_id,'account',m.account_id,'plan',a.plan_id,'quota',p.quota,'limit',p.device_limit,
 'expires',a.expires,'reset_at',a.reset_at,'period',a.period,'used',a.used,'balance',a.balance,'commission',a.commission,
 'member_bp',a.member_bp,'referral_bp',a.referral_bp,'all_orders',a.all_orders,'inviter',coalesce(a.inviter,''),
 'invite_code',a.invite_code,'disabled',m.disabled,'inventory',m.inventory,'ledger',money.detail,'traffic',samples.detail,
 'orders',(SELECT jsonb_agg(jsonb_build_array(id,quote,status,created,expires,coalesce(paid,0)) ORDER BY id) FROM orders o WHERE o.account_id=a.id),
 'coupons',(SELECT jsonb_agg(jsonb_build_array(data,coalesce(used,'')) ORDER BY id) FROM coupons c WHERE c.account_id=a.id),
 'withdrawals',(SELECT jsonb_agg(jsonb_build_array(id,amount,method,status,created) ORDER BY id) FROM withdrawals w WHERE w.account_id=a.id),
 'gifts',(SELECT jsonb_agg(jsonb_build_array(hash,amount,expires) ORDER BY hash) FROM gifts WHERE owner=a.id),
 'history',(SELECT jsonb_agg(jsonb_build_array(from_staff,body,h.created,coalesce(f.mime,''),coalesce(replace(encode(f.bytes,'base64'),chr(10),''),'')) ORDER BY h.seq)
   FROM support_threads t JOIN support_messages h ON h.thread_id=t.id LEFT JOIN support_images f ON f.id=h.file_id WHERE t.account_id=a.id)
 )
 -- Preserve v1 fingerprints for rows without extensions. New records include
 -- business decisions and content, never staff identities or login credentials.
 || CASE WHEN decisions.detail IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('refunds',decisions.detail) END
 || CASE WHEN campaigns.detail IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('campaigns',campaigns.detail) END
 || CASE WHEN tickets.detail IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('tickets',tickets.detail) END
 || CASE WHEN samples.rated IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('metering',samples.rated) END
 || CASE WHEN traffic.residue IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('carry',traffic.residue) END
 || CASE WHEN a.avatar IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('avatar',replace(encode(a.avatar,'base64'),chr(10),'')) END
FROM selected a JOIN plans p ON p.id=a.plan_id JOIN handover_members m ON a.id=m.account_id
LEFT JOIN money ON money.account_id=a.id LEFT JOIN traffic ON traffic.account_id=a.id
LEFT JOIN samples ON samples.account_id=a.id LEFT JOIN decisions ON decisions.account_id=a.id
LEFT JOIN campaigns ON campaigns.account_id=a.id LEFT JOIN tickets ON tickets.account_id=a.id
ORDER BY m.old_id COLLATE "C"
