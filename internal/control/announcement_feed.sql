-- A publication round has a stable identity across edits, restarts and retries.
CREATE TABLE IF NOT EXISTS announcement_runs (
 article text NOT NULL REFERENCES articles, round bigint NOT NULL, starts bigint NOT NULL,
 issued bigint NOT NULL DEFAULT 0, cancelled boolean NOT NULL DEFAULT false,
 PRIMARY KEY(article,round));
CREATE INDEX IF NOT EXISTS announcement_scheduled ON announcement_runs(starts) WHERE issued=0 AND NOT cancelled;
CREATE TABLE IF NOT EXISTS announcement_receipts (
 article text NOT NULL REFERENCES articles, round bigint NOT NULL, account_id text NOT NULL,
 received bigint NOT NULL DEFAULT 0, read_at bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(article,round,account_id));
ALTER TABLE announcement_receipts ADD COLUMN IF NOT EXISTS dismissed boolean NOT NULL DEFAULT false;
ALTER TABLE announcement_receipts ADD COLUMN IF NOT EXISTS opened bigint NOT NULL DEFAULT 0;
ALTER TABLE announcement_receipts ADD COLUMN IF NOT EXISTS first_surface text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS announcement_page_views(
 article text NOT NULL REFERENCES articles, round bigint NOT NULL, views bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(article,round));
ALTER TABLE notification_messages ADD COLUMN IF NOT EXISTS ann_round bigint;
CREATE INDEX IF NOT EXISTS announcement_messages ON notification_messages(resource,ann_round,recipient) WHERE ann_round IS NOT NULL;
-- Presence and build are retained only for active account devices.
CREATE TABLE IF NOT EXISTS announcement_devices(
 device_id text PRIMARY KEY REFERENCES devices ON DELETE CASCADE,
 session_digest text NOT NULL REFERENCES sessions ON DELETE CASCADE,
 endpoint text NOT NULL, platform text NOT NULL, last_seen bigint NOT NULL,
 build bigint NOT NULL DEFAULT 0, version text NOT NULL DEFAULT ''
);
ALTER TABLE announcement_receipts ADD COLUMN IF NOT EXISTS shown bigint NOT NULL DEFAULT 0;
ALTER TABLE announcement_receipts ADD COLUMN IF NOT EXISTS prompted bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS ann_device_seen ON announcement_devices(last_seen);
CREATE INDEX IF NOT EXISTS ann_receipt_stats ON announcement_receipts(article,round,read_at);
-- Explicit account overrides have the same precedence as networkData.
-- Filters within each list are alternatives. Every populated dimension must match.
CREATE OR REPLACE FUNCTION ann_account(p jsonb,uid text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM accounts a
 WHERE a.id=uid AND a.closed_at=0 AND NOT a.suspended
 AND CASE p->>'segment' WHEN 'active' THEN a.expires>ts WHEN 'expired' THEN a.expires>0 AND a.expires<=ts
 WHEN 'new' THEN a.expires=0 ELSE true END
 AND (NOT p?'plans' OR (p->'plans') ? a.plan_id)
 AND (NOT p?'groups' OR EXISTS(SELECT FROM account_access x WHERE x.account_id=a.id AND (p->'groups') ? x.group_id)
 OR (NOT EXISTS(SELECT FROM account_access u WHERE u.account_id=a.id)
 AND EXISTS(SELECT FROM account_plan_groups ap WHERE ap.account_id=a.id AND (p->'groups') ? ap.group_id)))
 AND (NOT p?'nodes' OR EXISTS(SELECT FROM authorized_account_lines l WHERE l.account_id=a.id AND (p->'nodes') ? l.line_id)))
$$;
CREATE OR REPLACE FUNCTION ann_device(p jsonb,uid text,dev text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT (p->>'app')::boolean AND EXISTS(SELECT FROM devices d
 LEFT JOIN announcement_devices a ON a.device_id=d.id
 WHERE d.id=dev AND d.account_id=uid AND NOT d.revoked
 AND EXISTS(SELECT FROM sessions s WHERE s.device_id=d.id AND NOT s.revoked AND s.expires>ts
 AND (NOT (p ?| array['minVersion','maxVersion','minBuild','maxBuild']) OR a.session_digest=s.digest))
 AND (coalesce(jsonb_array_length(p->'platforms'),0)=0 OR p->'platforms' ? coalesce(nullif(d.platform,''),a.platform,''))
 AND (NOT p?'minBuild' OR a.build>0 AND a.build>=(p->>'minBuild')::bigint)
 AND (NOT p?'maxBuild' OR a.build>0 AND a.build<=(p->>'maxBuild')::bigint)
 AND (NOT p?'minVersion' OR a.version<>'' AND string_to_array(a.version,'.')::int[]>=string_to_array(p->>'minVersion','.')::int[])
 AND (NOT p?'maxVersion' OR a.version<>'' AND string_to_array(a.version,'.')::int[]<=string_to_array(p->>'maxVersion','.')::int[]))
$$;
CREATE OR REPLACE FUNCTION ann_recipient(p jsonb, uid text, ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT ((p->>'member')::boolean OR (p->>'app')::boolean AND EXISTS(SELECT FROM devices d WHERE d.account_id=uid AND ann_device(p,uid,d.id,ts))) AND ann_account(p,uid,ts)
$$;
CREATE OR REPLACE FUNCTION ann_can_read(p jsonb, uid text, dev text, ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT ann_account(p,uid,ts) AND CASE WHEN dev='' THEN (p->>'member')::boolean ELSE ann_device(p,uid,dev,ts) END
$$;
-- Use the application clock that determines publication and receipt times.
CREATE OR REPLACE FUNCTION ann_inbox(uid text, dev text, item text, generation bigint, ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT generation IS NULL OR EXISTS(SELECT FROM announcement_list a WHERE a.id=item AND a.round=generation AND a.published
 AND a.starts<=ts AND (a.ends=0 OR a.ends>ts)
 AND ann_can_read(a.policy,uid,dev,ts))
$$;
-- Compatibility for older workers during rolling updates.
CREATE OR REPLACE FUNCTION ann_inbox(uid text, dev text, item text, generation bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT ann_inbox(uid,dev,item,generation,floor(extract(epoch FROM now()))::bigint)
$$;
-- Every client can read a message directly or open the article before the
-- queue catches up. Serialize first view and message creation for one account.
CREATE OR REPLACE FUNCTION ann_seen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.ann_round IS NOT NULL AND NEW.received>0 THEN
 INSERT INTO announcement_receipts(article,round,account_id,received,read_at)
 VALUES(NEW.resource,NEW.ann_round,NEW.recipient,NEW.received,NEW.read_at)
 ON CONFLICT(article,round,account_id) DO UPDATE SET
 read_at=excluded.read_at WHERE announcement_receipts.read_at=0 AND excluded.read_at>0;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER ann_seen AFTER INSERT OR UPDATE OF received,read_at ON notification_messages
 FOR EACH ROW WHEN (NEW.ann_round IS NOT NULL) EXECUTE FUNCTION ann_seen();

-- One candidate per authorized device. A valid provider binding wins over
-- local delivery. Neither staff nor guest push endpoints are eligible.
CREATE OR REPLACE FUNCTION ann_endpoints(p jsonb, uid text, ts bigint)
 RETURNS TABLE(endpoint text,dev text,platform text,seen bigint) LANGUAGE sql STABLE AS $$
 WITH candidates AS (
 SELECT d.id,coalesce(nullif(d.platform,''),a.platform,b.platform,'') os,b.binding target,
 greatest(d.last_seen,a.last_seen,b.last_seen) recent,b.last_seen registered,0 priority
 FROM devices d JOIN sessions s ON s.device_id=d.id
 JOIN push_devices b ON b.session_digest=s.digest
 LEFT JOIN announcement_devices a ON a.device_id=d.id AND s.digest=a.session_digest
 WHERE d.account_id=uid AND NOT d.revoked AND NOT s.revoked AND s.expires>ts
 AND b.enabled AND b.last_seen>ts-2592000 AND b.channel<>'staff_apns'
 AND (b.owner=uid OR EXISTS(SELECT FROM support_threads t WHERE t.id=b.owner AND t.account_id=uid))
 UNION ALL
 SELECT d.id,coalesce(nullif(d.platform,''),a.platform),c.endpoint,greatest(c.last_seen,a.last_seen),c.last_seen,1
 FROM devices d JOIN announcement_devices a ON a.device_id=d.id JOIN sessions s ON s.device_id=d.id AND s.digest=a.session_digest
 JOIN notification_clients c ON c.account_id=uid AND c.endpoint=a.endpoint
 WHERE d.account_id=uid AND NOT d.revoked AND NOT s.revoked AND s.expires>ts AND c.last_seen>ts-90
 ), best AS (
 SELECT DISTINCT ON (id) * FROM candidates
 WHERE ann_can_read(p,uid,id,ts) AND (coalesce(p->>'device','')<>'mobile' OR os IN ('ios','android'))
 ORDER BY id,priority,registered DESC,target
 )
 SELECT target,id,os,recent FROM best ORDER BY recent DESC,(os IN ('ios','android')) DESC,id
$$;
