-- Environment configuration is the fallback, never a source of credentials to copy to the DB.
CREATE TABLE IF NOT EXISTS push_channels (
 channel text PRIMARY KEY CHECK(channel IN ('staff_apns','user_apns','user_fcm')),
 revision bigint NOT NULL DEFAULT 0, overridden boolean NOT NULL DEFAULT false,
 enabled boolean NOT NULL DEFAULT true, sealed bytea, updated bigint NOT NULL DEFAULT 0,
 testing_until bigint NOT NULL DEFAULT 0, tested_at bigint NOT NULL DEFAULT 0, test_code text NOT NULL DEFAULT ''
);
INSERT INTO push_channels(channel) VALUES ('staff_apns'),('user_apns'),('user_fcm') ON CONFLICT DO NOTHING;

-- A change of account, token or session issues a new binding. The old queue
-- is removed by the foreign key so it can never target the next account.
CREATE TABLE IF NOT EXISTS push_devices (
 binding text PRIMARY KEY, installation text UNIQUE NOT NULL, token_digest text UNIQUE NOT NULL,
 channel text NOT NULL REFERENCES push_channels, owner text NOT NULL, session_digest text NOT NULL,
 sealed bytea NOT NULL, environment text NOT NULL CHECK(environment IN ('production','sandbox')),
 language text NOT NULL, enabled boolean NOT NULL, last_seen bigint NOT NULL,
 active_thread text NOT NULL DEFAULT '', visible_until bigint NOT NULL DEFAULT 0
);
-- An older installation, or a new binding without an explicit preference,
-- must continue receiving content-free alerts.
ALTER TABLE push_devices ADD COLUMN IF NOT EXISTS chat_preview boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS push_recipient ON push_devices(owner,channel) WHERE enabled;
CREATE INDEX IF NOT EXISTS push_session ON push_devices(session_digest);
CREATE INDEX IF NOT EXISTS push_staff ON push_devices(channel) WHERE enabled AND channel='staff_apns';

CREATE TABLE IF NOT EXISTS push_jobs (
 seq bigint NOT NULL REFERENCES support_messages(seq) ON DELETE CASCADE,
 binding text NOT NULL REFERENCES push_devices(binding) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','sending','sent','failed','skipped')),
 attempts integer NOT NULL DEFAULT 0, due bigint NOT NULL, lease text, code text NOT NULL DEFAULT '',
 created bigint NOT NULL, PRIMARY KEY(seq,binding)
);
CREATE INDEX IF NOT EXISTS push_due ON push_jobs(due,seq) WHERE state IN ('queued','sending');
CREATE INDEX IF NOT EXISTS push_retention ON push_jobs(created);
ALTER TABLE push_jobs ADD COLUMN IF NOT EXISTS assist_grant text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS push_assist_pending ON push_jobs(assist_grant) WHERE assist_grant<>'' AND state='queued';
