-- Atomic outbox. Producers only put stable business keys and a small, public
-- projection of each event here. No request bodies, credentials or addresses.
CREATE TABLE IF NOT EXISTS notification_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind text NOT NULL, ref text NOT NULL, target text NOT NULL DEFAULT '',
 fields jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(fields)='object'),
 created bigint NOT NULL DEFAULT extract(epoch FROM now())::bigint,
 due bigint NOT NULL DEFAULT extract(epoch FROM now())::bigint,
 processed bigint NOT NULL DEFAULT 0, outcome text NOT NULL DEFAULT '',
 UNIQUE(kind,ref,target)
);
CREATE INDEX IF NOT EXISTS notification_outbox ON notification_events(due,id) WHERE processed=0;
CREATE TABLE IF NOT EXISTS notification_rules (
 kind text PRIMARY KEY, revision bigint NOT NULL, config jsonb NOT NULL, updated bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS notification_templates (
 kind text NOT NULL, channel text NOT NULL, language text NOT NULL,
 title text NOT NULL, body text NOT NULL, revision bigint NOT NULL, updated bigint NOT NULL,
 PRIMARY KEY(kind,channel,language)
);
CREATE TABLE IF NOT EXISTS notification_preferences (
 account_id text PRIMARY KEY, revision bigint NOT NULL, config jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS notification_bindings (
 account_id text PRIMARY KEY, bot bigint NOT NULL, chat text NOT NULL, linked bigint NOT NULL,
 UNIQUE(bot,chat)
);
CREATE TABLE IF NOT EXISTS notification_messages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, event_id bigint NOT NULL REFERENCES notification_events,
 recipient text NOT NULL, audience text NOT NULL CHECK(audience IN ('user','support','admin')),
 title text NOT NULL, body text NOT NULL, destination text NOT NULL, resource text NOT NULL DEFAULT '',
 visible boolean NOT NULL, language text NOT NULL, created bigint NOT NULL,
 received bigint NOT NULL DEFAULT 0, read_at bigint NOT NULL DEFAULT 0,
 UNIQUE(event_id,recipient)
);
CREATE INDEX IF NOT EXISTS notification_inbox ON notification_messages(recipient,id DESC) WHERE visible;
CREATE INDEX IF NOT EXISTS notification_unread ON notification_messages(recipient,audience) WHERE visible AND read_at=0;
CREATE TABLE IF NOT EXISTS notification_deliveries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 message_id bigint NOT NULL REFERENCES notification_messages,
 channel text NOT NULL CHECK(channel IN ('inbox','mail','telegram','push')),
 endpoint text NOT NULL DEFAULT '', position smallint NOT NULL DEFAULT 0, mode text NOT NULL,
 state text NOT NULL CHECK(state IN ('queued','sending','accepted','failed','skipped','unknown')),
 due bigint NOT NULL, attempts integer NOT NULL DEFAULT 0, lease text NOT NULL DEFAULT '',
 code text NOT NULL DEFAULT '', updated bigint NOT NULL, retries integer NOT NULL DEFAULT 0,
 UNIQUE(message_id,channel,endpoint)
);
ALTER TABLE notification_deliveries ADD COLUMN IF NOT EXISTS address_tag text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS notification_channel_due ON notification_deliveries(channel,due,id) WHERE state IN ('queued','sending');
CREATE INDEX IF NOT EXISTS notification_scheduled ON notification_deliveries(due,id) WHERE state IN ('queued','sending');
CREATE INDEX IF NOT EXISTS notification_by_state ON notification_deliveries(state,id DESC);
CREATE TABLE IF NOT EXISTS notification_attempts (
 delivery_id bigint NOT NULL REFERENCES notification_deliveries, attempt integer NOT NULL,
 started bigint NOT NULL, finished bigint NOT NULL DEFAULT 0, state text NOT NULL, code text NOT NULL DEFAULT '',
 PRIMARY KEY(delivery_id,attempt)
);
CREATE TABLE IF NOT EXISTS notification_schedules (
 name text PRIMARY KEY, next_at bigint NOT NULL
);
CREATE OR REPLACE FUNCTION notify_enqueue(k text, source_key text, dest text, payload jsonb, ts bigint DEFAULT extract(epoch FROM now())::bigint, delay_seconds integer DEFAULT 0)
RETURNS void LANGUAGE SQL AS $$
 INSERT INTO notification_events(kind,ref,target,fields,created,due) VALUES(k,source_key,dest,payload,ts,ts+delay_seconds)
 ON CONFLICT(kind,ref,target) DO NOTHING
$$;

ALTER TABLE push_devices ADD COLUMN IF NOT EXISTS platform text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS notification_clients(
 endpoint text PRIMARY KEY,account_id text NOT NULL,last_seen bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS notification_client_account ON notification_clients(account_id,last_seen);
CREATE INDEX IF NOT EXISTS notification_client_due ON notification_deliveries(endpoint,due) WHERE state IN ('queued','sending');

-- Cancel only pending work. An in-flight provider request cannot be recalled.
CREATE OR REPLACE FUNCTION notice_cancel_read() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE notification_deliveries d SET state='skipped',code='READ',updated=NEW.read_at
 WHERE d.message_id=NEW.id AND d.channel<>'inbox' AND d.state='queued'
 AND (d.mode IN ('priority','unread') OR EXISTS(
 SELECT FROM notification_events e WHERE e.id=NEW.event_id AND (e.kind='support.reply' OR e.kind LIKE 'announcement.%')));
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER notice_cancel_read AFTER UPDATE OF read_at ON notification_messages
 FOR EACH ROW WHEN (OLD.read_at=0 AND NEW.read_at>0) EXECUTE FUNCTION notice_cancel_read();

-- Preserve pre-split choices once, including existing opt-outs.
INSERT INTO notification_preferences(account_id,revision,config)
 SELECT 'work/'||p.account_id,p.revision,p.config FROM notification_preferences p
 WHERE EXISTS(SELECT FROM staff s WHERE s.account_id=p.account_id)
 AND NOT EXISTS(SELECT FROM notification_schedules WHERE name='work-preferences-v1')
 ON CONFLICT DO NOTHING;
INSERT INTO notification_schedules(name,next_at) VALUES('work-preferences-v1',0) ON CONFLICT DO NOTHING;
