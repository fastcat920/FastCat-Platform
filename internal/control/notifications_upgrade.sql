-- Historical delivery projections are read-only from the notification API.
-- Their original queues keep ownership; they are never drafts for re-sending.
CREATE TABLE IF NOT EXISTS notification_upgrade(
 step text PRIMARY KEY, finished bigint NOT NULL DEFAULT extract(epoch FROM now())::bigint
);
CREATE TABLE IF NOT EXISTS notification_legacy(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 source text NOT NULL, fingerprint bytea NOT NULL, kind text NOT NULL,
 member text, state text NOT NULL, attempts integer NOT NULL,
 created bigint NOT NULL, updated bigint NOT NULL, UNIQUE(source,fingerprint)
);
CREATE INDEX IF NOT EXISTS notice_legacy_member ON notification_legacy(member,id DESC);
CREATE INDEX IF NOT EXISTS notice_legacy_source ON notification_legacy(source,id DESC);
CREATE TABLE IF NOT EXISTS notification_import_state(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), cloud_revision bigint NOT NULL DEFAULT -1
);
INSERT INTO notification_import_state(singleton) VALUES(true) ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION notice_fingerprint(k text) RETURNS bytea IMMUTABLE STRICT LANGUAGE SQL AS $$
 SELECT sha256(convert_to(k,'UTF8'))
$$;
-- At migration time only. No new pending jobs, email, external pushes or alerts.
DO $$
BEGIN
 INSERT INTO notification_upgrade(step) VALUES('legacy-v1') ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN RETURN; END IF;

 INSERT INTO notification_legacy(source,fingerprint,kind,member,state,attempts,created,updated)
 SELECT 'mail',notice_fingerprint(id),kind,account_id,CASE WHEN attempts>=4 THEN 'failed' ELSE 'queued' END,attempts,extract(epoch FROM created)::bigint,0
 FROM member_messages ORDER BY created ON CONFLICT DO NOTHING;
 -- A past reminder key is not evidence that the provider accepted a send.
 INSERT INTO notification_legacy(source,fingerprint,kind,member,state,attempts,created,updated)
 SELECT 'mail',notice_fingerprint(kind||'-'||account_id||'-'||cycle),kind,account_id,'unknown',0,0,0
 FROM mail_reminded ON CONFLICT DO NOTHING;
 INSERT INTO notification_legacy(source,fingerprint,kind,member,state,attempts,created,updated)
 SELECT 'push',notice_fingerprint(j.seq::text||'/'||j.binding),CASE WHEN d.channel='staff_apns' THEN 'visitor' ELSE 'reply' END,
 CASE WHEN d.channel='staff_apns' THEN f.account_id ELSE t.account_id END,
 CASE j.state WHEN 'sent' THEN 'accepted' ELSE j.state END,j.attempts,j.created,0
 FROM push_jobs j JOIN push_devices d USING(binding) JOIN support_messages s USING(seq)
 JOIN support_threads t ON t.id=s.thread_id LEFT JOIN staff f ON f.id=d.owner AND d.channel='staff_apns'
 ORDER BY j.created ON CONFLICT DO NOTHING;
 INSERT INTO notification_legacy(source,fingerprint,kind,state,attempts,created,updated)
 SELECT 'webhook',notice_fingerprint(id),topic,CASE state WHEN 'sent' THEN 'accepted' ELSE state END,attempts,created,0
 FROM notices ORDER BY created ON CONFLICT DO NOTHING;

 -- Preserve benefit messages, public copies, original order and read timestamps.
 -- No internal gift references or payment identifiers cross into the new feed.
 INSERT INTO notification_events(kind,ref,target,fields,created,due,processed,outcome)
 SELECT notice_reward_kind(topic),'reward/'||id,account_id,
  jsonb_build_object('reward_id',id::text,'topic',topic),created,created,extract(epoch from now())::bigint,'archive'
 FROM marketing_events ORDER BY id ON CONFLICT DO NOTHING;
 INSERT INTO notification_messages(event_id,recipient,audience,title,body,destination,reward_id,visible,language,created,read_at,received)
 SELECT e.id,r.account_id,'user',r.title,r.body,notice_reward_target(r.topic),r.id,
 CASE r.topic
 WHEN 'promotion' THEN EXISTS(SELECT FROM promotions p WHERE p.id::text=r.reference AND p.config->>'enabled'='true'
 AND (p.config->>'until')::bigint>extract(epoch FROM now()))
 WHEN 'coupon_ending' THEN EXISTS(SELECT FROM coupons c WHERE c.id=r.reference AND c.account_id=r.account_id
 AND used IS NULL AND reserved IS NULL AND voided_at=0 AND (data->>'until')::bigint>extract(epoch FROM now()))
 ELSE true END,'zh',r.created,r.read_at,r.read_at
 FROM marketing_events r JOIN notification_events e ON e.kind=notice_reward_kind(r.topic) AND e.ref='reward/'||r.id AND e.target=r.account_id
 WHERE e.outcome='archive' ORDER BY r.id ON CONFLICT DO NOTHING;
END $$;

-- Tiny status copies let administrators investigate a previously queued send
-- even after the source queue expires. No message bodies, URLs or destination IDs.
CREATE OR REPLACE FUNCTION capture_previous_notice() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE src text; k bytea; topic_name text; owner_id text; outcome text; tries integer; started bigint;
BEGIN
 IF TG_RELID NOT IN ('notices'::regclass, 'member_messages'::regclass, 'push_jobs'::regclass) THEN
  RAISE EXCEPTION 'invalid notification source';
 END IF;
 IF TG_OP='DELETE' THEN
  IF TG_TABLE_NAME='member_messages' THEN
   src:='mail'; k:=notice_fingerprint(OLD.id);
  ELSIF TG_TABLE_NAME='push_jobs' THEN
   src:='push'; k:=notice_fingerprint(OLD.seq::text||'/'||OLD.binding);
  ELSE
   src:='webhook'; k:=notice_fingerprint(OLD.id);
  END IF;
  UPDATE notification_legacy SET state=CASE WHEN state='sending' OR attempts>0 THEN 'unknown' ELSE 'skipped' END,
   updated=extract(epoch FROM now())::bigint
  WHERE source=src AND fingerprint=k AND state IN ('queued','sending');
  RETURN OLD;
 END IF;
 tries:=NEW.attempts;
 IF TG_TABLE_NAME='member_messages' THEN
  src:='mail';k:=notice_fingerprint(NEW.id);topic_name:=NEW.kind;owner_id:=NEW.account_id;
  outcome:=CASE WHEN tries>=4 THEN 'failed' ELSE 'queued' END;
  started:=extract(epoch FROM NEW.created)::bigint;
 ELSIF TG_TABLE_NAME='push_jobs' THEN
  src:='push';k:=notice_fingerprint(NEW.seq::text||'/'||NEW.binding);started:=NEW.created;
  SELECT CASE WHEN d.channel='staff_apns' THEN 'visitor' ELSE 'reply' END,CASE WHEN d.channel='staff_apns' THEN f.account_id ELSE t.account_id END INTO topic_name,owner_id
  FROM push_devices d JOIN support_messages m ON m.seq=NEW.seq JOIN support_threads t ON t.id=m.thread_id
  LEFT JOIN staff f ON f.id=d.owner AND d.channel='staff_apns' WHERE d.binding=NEW.binding;
  outcome:=CASE WHEN NEW.code='CHECK_PROVIDER' THEN 'unknown' ELSE NEW.state END;
 ELSE
  src:='webhook';k:=notice_fingerprint(NEW.id);started:=NEW.created;topic_name:=NEW.topic;outcome:=NEW.state;
 END IF;
 INSERT INTO notification_legacy(source,fingerprint,kind,member,state,attempts,created,updated)
 VALUES(src,k,coalesce(topic_name,'other'),owner_id,CASE outcome WHEN 'sent' THEN 'accepted' ELSE outcome END,tries,started,extract(epoch FROM now())::bigint)
 ON CONFLICT(source,fingerprint) DO UPDATE SET attempts=excluded.attempts,state=excluded.state,updated=excluded.updated
 WHERE notification_legacy.state<>'accepted';
 RETURN NEW;
END $$;
-- The worker may change notices, but must never be able to read or
-- modify the consolidated history directly. Use only the owner's trusted
-- schema for the trigger. Keep temporary objects last even for worker calls.
REVOKE ALL ON FUNCTION capture_previous_notice() FROM PUBLIC;
DO $secure$
BEGIN
 EXECUTE format(
  'ALTER FUNCTION %I.capture_previous_notice() SECURITY DEFINER SET search_path = pg_catalog, %I, pg_temp',
  current_schema(), current_schema());
END $secure$;
CREATE OR REPLACE TRIGGER legacy_notice_mail AFTER INSERT OR UPDATE OF attempts OR DELETE ON member_messages FOR EACH ROW EXECUTE FUNCTION capture_previous_notice();
CREATE OR REPLACE TRIGGER legacy_notice_push AFTER INSERT OR UPDATE OF state,attempts OR DELETE ON push_jobs FOR EACH ROW EXECUTE FUNCTION capture_previous_notice();
CREATE OR REPLACE TRIGGER legacy_notice_webhook AFTER INSERT OR UPDATE OF state,attempts OR DELETE ON notices FOR EACH ROW EXECUTE FUNCTION capture_previous_notice();


-- Old campaign emails store no address, just an account ID. Once it has
-- changed, suppress pending mail rather than redirecting it to a new mailbox.
CREATE OR REPLACE FUNCTION notice_expire_mail_destination() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE notification_legacy SET state='skipped',updated=extract(epoch FROM now())::bigint
 WHERE source='mail' AND member=NEW.id AND state='queued';
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER expire_legacy_mail AFTER UPDATE OF email ON accounts
 FOR EACH ROW WHEN (OLD.email IS DISTINCT FROM NEW.email) EXECUTE FUNCTION notice_expire_mail_destination();
CREATE INDEX IF NOT EXISTS notice_legacy_transmitting ON notification_legacy(updated) WHERE source='mail' AND state='sending';
