#!/bin/sh
# Runs as postgres in a fresh container without network, secrets or mounts.
set -eu
umask 077
export HOME=/tmp PGHOST=/tmp PGUSER=postgres PGDATABASE=postgres
initdb -D /tmp/data -U postgres --no-sync --locale=C -E UTF8 -A trust >/dev/null
pg_ctl -D /tmp/data -o "-c listen_addresses= -k /tmp" -l /tmp/run.log -w start >/dev/null
trap 'pg_ctl -D /tmp/data -m fast -w stop >/dev/null' EXIT
psql -Xq -v ON_ERROR_STOP=1 -c 'CREATE ROLE fcp_app NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; GRANT CREATE,USAGE ON SCHEMA public TO fcp_app;'
if ! pg_restore --exit-on-error --single-transaction --no-owner --no-privileges --role=fcp_app -d postgres >/tmp/restore.log 2>&1;then
 echo 'Private restore failed. Verify PostgreSQL major version and tmpfs capacity.' >&2
 exit 1
fi
psql -XqtA -v ON_ERROR_STOP=1 <<'SQL'
BEGIN READ ONLY;
SET ROLE fcp_app;
DO $$
BEGIN
 IF EXISTS (
  WITH flow AS (
   SELECT after_value, sum(delta) OVER(PARTITION BY account_id,pocket ORDER BY seq) expected
   FROM money_ledger)
  SELECT FROM flow WHERE expected<>after_value
 ) OR EXISTS (
  WITH totals AS (
   SELECT account_id,pocket,sum(delta) total FROM money_ledger GROUP BY account_id,pocket)
  SELECT FROM accounts a CROSS JOIN LATERAL (VALUES ('balance',a.balance),('commission',a.commission)) v(pocket,amount)
  LEFT JOIN totals t ON t.account_id=a.id AND t.pocket=v.pocket WHERE v.amount<>coalesce(t.total,0)
 ) THEN RAISE EXCEPTION 'wallet mismatch'; END IF;
 IF EXISTS (
  SELECT FROM refunds r JOIN orders o ON r.order_id=o.id GROUP BY o.id
  HAVING o.status<>'paid' OR (o.quote->>'payable') IS NULL OR sum(r.amount)>(o.quote->>'payable')::bigint
 ) THEN RAISE EXCEPTION 'refund mismatch'; END IF;
 IF EXISTS (
  SELECT FROM coupon_batches b LEFT JOIN coupon_recipients r ON r.batch_id=b.id
  LEFT JOIN coupons c ON c.id=r.coupon_id AND r.account_id=c.account_id GROUP BY b.id
  HAVING count(c.id)<>b.recipients
 ) THEN RAISE EXCEPTION 'recipient mismatch'; END IF;
END $$;
SELECT json_build_object('accounts',(SELECT count(*) FROM accounts),
 'orders',(SELECT count(*) FROM orders),'ledger',(SELECT count(*) FROM money_ledger),
 'releases',(SELECT count(*) FROM release_history),'batches',(SELECT count(*) FROM usage_batches),
 'tickets',(SELECT count(*) FROM support_tickets),'jobs',(SELECT count(*) FROM resource_jobs),
 'audit',(SELECT count(*) FROM audit_events),
 'plan_lines',(SELECT count(*) FROM plan_lines),
 'lines',(SELECT count(*) FROM lines),
 'assets',(SELECT count(*) FROM resource_jobs),
 'devices',(SELECT count(*) FROM devices),
 'balance_cents',(SELECT coalesce(sum(balance),0) FROM accounts),
 'commission_cents',(SELECT coalesce(sum(commission),0) FROM accounts),
 'traffic_bytes',(SELECT coalesce(sum(up+down),0) FROM usage_batches));
COMMIT;
SQL
# Use the identical query used when exporting the source snapshot.
{ printf 'BEGIN READ ONLY;\n%s\nCOMMIT;\n' "$FCP_INVENTORY_SQL"; } | psql -XqtA -v ON_ERROR_STOP=1
