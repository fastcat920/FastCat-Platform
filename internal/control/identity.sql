ALTER TABLE accounts ADD COLUMN IF NOT EXISTS management_revision bigint NOT NULL DEFAULT 1;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS closed_at bigint NOT NULL DEFAULT 0;
-- Deletion keeps the account key for financial and audit history.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS deleted_at bigint NOT NULL DEFAULT 0
 CHECK (deleted_at=0 OR (closed_at>0 AND suspended));
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS avatar bytea CHECK(octet_length(avatar)<=65536);
CREATE INDEX IF NOT EXISTS usage_received ON usage_batches(received_at);
CREATE INDEX IF NOT EXISTS registrations_for_user ON devices(account_id,revoked);
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS reason text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS identity_challenges (
 account_id text NOT NULL REFERENCES accounts, purpose text NOT NULL CHECK (purpose IN ('reset','email')),
 recipient text NOT NULL, nonce text NOT NULL UNIQUE, issued bigint NOT NULL, expires bigint NOT NULL,
 attempts smallint NOT NULL DEFAULT 0, deliveries smallint NOT NULL DEFAULT 0, due bigint NOT NULL, delivered boolean NOT NULL DEFAULT false,
 PRIMARY KEY (account_id,purpose)
);
CREATE INDEX IF NOT EXISTS verification_due ON identity_challenges(due) WHERE NOT delivered;
CREATE TABLE IF NOT EXISTS verification_limits (
 digest text PRIMARY KEY, last_sent bigint NOT NULL, window_start bigint NOT NULL, sends smallint NOT NULL
);

CREATE OR REPLACE FUNCTION account_change_plan() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.held_groups=NULL; NEW.held_quota=NULL; NEW.held_devices=NULL; NEW.held_bandwidth=NULL;
 NEW.management_revision=OLD.management_revision+1;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS clear_previous_plan ON accounts;
CREATE TRIGGER clear_previous_plan BEFORE UPDATE OF plan_id ON accounts
 FOR EACH ROW WHEN (OLD.plan_id IS DISTINCT FROM NEW.plan_id) EXECUTE FUNCTION account_change_plan();
