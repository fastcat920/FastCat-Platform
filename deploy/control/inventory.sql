-- Run in the same read-only snapshot as the archive. Keep row data inside
-- PostgreSQL and group the hashes to bound string_agg on large ledger tables.
SET LOCAL search_path = pg_catalog;
SET LOCAL timezone = 'UTC';
SET LOCAL datestyle = 'ISO, YMD';
SET LOCAL extra_float_digits = 3;
SELECT format($template$
 SELECT json_build_object('table',%L,'rows',coalesce(sum(n),0),
  'sha256',encode(sha256(convert_to(coalesce(string_agg(digest,'' ORDER BY bucket COLLATE "C"),''),'UTF8')),'hex'))
 FROM (
  SELECT left(tag,3) AS bucket,count(*) AS n,
    encode(sha256(convert_to(string_agg(tag,'' ORDER BY tag COLLATE "C"),'UTF8')),'hex') AS digest
  FROM (
   SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') AS tag
   FROM ONLY public.%I t
  ) entries GROUP BY left(tag,3)
 ) buckets
$template$,c.relname,c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE n.nspname='public' AND c.relkind='r'
ORDER BY c.relname COLLATE "C"
\gexec
