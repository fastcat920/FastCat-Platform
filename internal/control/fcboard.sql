-- Installed only when the isolated FCBoard adapter is configured.
CREATE TABLE IF NOT EXISTS fcboard_users (
 source text NOT NULL REFERENCES fcboard_import,
 legacy_id bigint NOT NULL CHECK (legacy_id > 0),
 account_id text UNIQUE NOT NULL REFERENCES accounts,
 legacy_uuid text UNIQUE, subscription_digest text UNIQUE,
 PRIMARY KEY(source, legacy_id)
);
-- Only the canonical, independently verified, unexpired session list may
-- populate this table. No raw legacy bearer, JWT signing key or cached profile.
CREATE TABLE IF NOT EXISTS fcboard_sessions (
 digest text PRIMARY KEY CHECK (length(digest)=64),
 account_id text NOT NULL REFERENCES fcboard_users(account_id),
 expires bigint NOT NULL, revoked boolean NOT NULL DEFAULT false,
 exchanged_at bigint, device_ref text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS fcboard_session_owner ON fcboard_sessions(account_id);
CREATE OR REPLACE FUNCTION fcboard_expire_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.suspended OR NEW.closed_at>0 OR OLD.email<>NEW.email OR
   (OLD.secret<>NEW.secret AND NOT (OLD.rekey AND NOT NEW.rekey AND OLD.management_revision=NEW.management_revision)) THEN
   UPDATE fcboard_sessions SET revoked=true WHERE account_id=NEW.id AND NOT revoked;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fcboard_expire_identity AFTER UPDATE OF email,secret,suspended,closed_at
 ON accounts FOR EACH ROW EXECUTE FUNCTION fcboard_expire_identity();

CREATE TABLE IF NOT EXISTS fcboard_groups(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,
 group_id text NOT NULL UNIQUE REFERENCES access_groups,
 PRIMARY KEY(source,legacy_id)
);
CREATE TABLE IF NOT EXISTS fcboard_plans(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,
 plan_id text NOT NULL UNIQUE REFERENCES plans, original jsonb NOT NULL,
 PRIMARY KEY(source,legacy_id)
);
CREATE TABLE IF NOT EXISTS fcboard_entitlements(
 account_id text PRIMARY KEY REFERENCES fcboard_users(account_id),
 original jsonb NOT NULL, opening_upload bigint NOT NULL,
 opening_download bigint NOT NULL, opening_next_reset bigint NOT NULL,
 permanent boolean NOT NULL
);

CREATE TABLE IF NOT EXISTS fcboard_orders(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,
 order_id text NOT NULL UNIQUE REFERENCES orders, original jsonb NOT NULL,
 payment_id bigint NOT NULL, reference text NOT NULL,
 charged bigint NOT NULL CHECK(charged>=0), credited boolean NOT NULL,
 PRIMARY KEY(source,legacy_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS fcboard_provider_receipt ON fcboard_orders(source,payment_id,reference)
 WHERE payment_id>0 AND reference<>'';
-- Historical evidence only. The old owner may no longer exist.
CREATE TABLE IF NOT EXISTS fcboard_ledger_archive(
 source text NOT NULL REFERENCES fcboard_import, legacy_user bigint NOT NULL,
 pocket text NOT NULL CHECK (pocket IN ('balance','commission')), legacy_id bigint NOT NULL,
 source_key text NOT NULL, original jsonb NOT NULL,
 PRIMARY KEY(source,pocket,legacy_id), UNIQUE(source,pocket,source_key)
);
CREATE INDEX IF NOT EXISTS fcboard_archive_owner ON fcboard_ledger_archive(source,legacy_user);
CREATE TABLE IF NOT EXISTS fcboard_postings(
 source text NOT NULL REFERENCES fcboard_import, account_id text NOT NULL REFERENCES accounts,
 pocket text NOT NULL, legacy_id bigint NOT NULL, source_key text NOT NULL, original jsonb NOT NULL,
 PRIMARY KEY(source,pocket,legacy_id), UNIQUE(source,pocket,source_key)
);
CREATE TABLE IF NOT EXISTS fcboard_payment_checks(
 source text NOT NULL REFERENCES fcboard_import, payment_id bigint NOT NULL,
 order_number text NOT NULL, receipt_hash text NOT NULL,
 received bigint NOT NULL, outcome text NOT NULL,
 PRIMARY KEY(source,payment_id,order_number,receipt_hash)
);
ALTER TABLE fcboard_sessions ADD COLUMN IF NOT EXISTS subscription_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS fcboard_session_link ON fcboard_sessions(subscription_hash) WHERE subscription_hash IS NOT NULL;
CREATE OR REPLACE VIEW fcboard_authorized_nodes AS
 SELECT DISTINCT g.source,g.legacy_id,u.account_id FROM fcboard_node_groups g
 JOIN fcboard_users u ON u.source=g.source
 JOIN (SELECT ap.account_id,ap.group_id FROM account_plan_groups ap
       WHERE NOT EXISTS(SELECT FROM account_access a WHERE a.account_id=ap.account_id)
       UNION ALL SELECT account_id,group_id FROM account_access) rights
 ON u.account_id=rights.account_id AND g.group_id=rights.group_id;
-- One authorization per serving node and account, even when a user is
-- entitled to several entry children or several matching access groups.
CREATE OR REPLACE VIEW fcboard_served_accounts AS
 SELECT DISTINCT k.source,root.legacy_id,k.account_id
 FROM fcboard_authorized_nodes k
 JOIN fcboard_nodes n ON n.source=k.source AND n.legacy_id=k.legacy_id
 JOIN fcboard_nodes root ON root.source=k.source
   AND root.legacy_id=coalesce(nullif((n.definition->>'parent')::bigint,0),n.legacy_id)
 WHERE n.enabled AND n.retired_at=0 AND NOT coalesce((n.definition->>'hidden')::boolean,false)
   AND root.enabled AND root.retired_at=0 AND (root.definition->>'parent')::bigint=0;
CREATE TABLE IF NOT EXISTS fcboard_counters(
 account_id text NOT NULL REFERENCES fcboard_users(account_id),
 period bigint NOT NULL, upstream bigint NOT NULL CHECK(upstream>=0),
 downstream bigint NOT NULL CHECK(downstream>=0),
 PRIMARY KEY(account_id,period)
);

CREATE TABLE IF NOT EXISTS fcboard_batches(
 source text NOT NULL,legacy_id bigint NOT NULL,batch text NOT NULL,
 fingerprint text NOT NULL,received bigint NOT NULL,opening boolean NOT NULL,
 PRIMARY KEY(source,legacy_id,batch), FOREIGN KEY(source,legacy_id) REFERENCES fcboard_barriers
);
ALTER TABLE fcboard_batches ADD COLUMN IF NOT EXISTS quarantined boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS fcboard_admissions(
 source text NOT NULL,legacy_id bigint NOT NULL,
 account_id text NOT NULL REFERENCES fcboard_users(account_id),period bigint NOT NULL,
 admitted_at bigint NOT NULL, PRIMARY KEY(source,legacy_id,account_id),
 FOREIGN KEY(source,legacy_id) REFERENCES fcboard_barriers
);
CREATE TABLE IF NOT EXISTS fcboard_usage(
 source text NOT NULL,legacy_id bigint NOT NULL,batch text NOT NULL,
 account_id text NOT NULL REFERENCES fcboard_users(account_id),period bigint NOT NULL,
 up bigint NOT NULL,down bigint NOT NULL,billed_up bigint NOT NULL,billed_down bigint NOT NULL,
 PRIMARY KEY(source,legacy_id,batch,account_id),
 FOREIGN KEY(source,legacy_id,batch) REFERENCES fcboard_batches
);
CREATE TABLE IF NOT EXISTS fcboard_alive(
 source text NOT NULL,legacy_id bigint NOT NULL,account_id text NOT NULL REFERENCES fcboard_users(account_id),
 ip_count int NOT NULL,sampled bigint NOT NULL,PRIMARY KEY(source,legacy_id,account_id),
 FOREIGN KEY(source,legacy_id) REFERENCES fcboard_barriers
);

-- Old clients have no FCP signing key. A distinct, non-signing reservation and
-- a non-token session identifier let the existing roster and limits count it.
CREATE TABLE IF NOT EXISTS fcboard_gateway_devices(
 device_id text PRIMARY KEY REFERENCES devices,
 account_id text NOT NULL REFERENCES fcboard_users(account_id), legacy_id text UNIQUE NOT NULL,
 device_hash text NOT NULL, created bigint NOT NULL, UNIQUE(account_id,device_hash)
);
ALTER TABLE fcboard_sessions ADD COLUMN IF NOT EXISTS gateway boolean NOT NULL DEFAULT false;
ALTER TABLE fcboard_sessions ADD COLUMN IF NOT EXISTS gateway_sub text;
CREATE UNIQUE INDEX IF NOT EXISTS fcboard_gateway_sub ON fcboard_sessions(gateway_sub) WHERE gateway_sub IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS fcboard_gateway_single ON fcboard_sessions(device_ref) WHERE gateway AND NOT revoked;
CREATE OR REPLACE FUNCTION fcboard_revoke_slot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE sessions SET revoked=true WHERE digest='fc-dg:'||NEW.digest AND NOT revoked;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fcboard_revoke_slot AFTER UPDATE OF revoked ON fcboard_sessions
 FOR EACH ROW WHEN (NEW.gateway AND NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION fcboard_revoke_slot();
CREATE OR REPLACE FUNCTION fcboard_revoke_gateway() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE fcboard_sessions SET revoked=true WHERE digest=substr(NEW.digest,7) AND gateway AND NOT revoked;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fcboard_revoke_gateway AFTER UPDATE OF revoked ON sessions
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked AND left(NEW.digest,6)='fc-dg:') EXECUTE FUNCTION fcboard_revoke_gateway();
-- Never migrate pending QR requests. A fresh challenge lasts two minutes.
CREATE TABLE IF NOT EXISTS fcboard_qr(
 id text PRIMARY KEY, poll_hash text UNIQUE NOT NULL, expires bigint NOT NULL,
 ack boolean NOT NULL, delivery text NOT NULL, target jsonb NOT NULL, state text NOT NULL,
 issuer text, issued boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS fcboard_qr_expiry ON fcboard_qr(expires);

CREATE TABLE IF NOT EXISTS fcboard_invites(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,account_id text NOT NULL REFERENCES fcboard_users(account_id),
 code text UNIQUE NOT NULL,canonical text NOT NULL, active boolean NOT NULL,original jsonb NOT NULL,
 PRIMARY KEY(source,legacy_id)
);
-- Reserve all imported codes. A later rotation invalidates every old alias.
CREATE OR REPLACE FUNCTION fcboard_check_alias() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT FROM fcboard_invites WHERE code=NEW.invite_code) THEN
   RAISE EXCEPTION 'legacy invitation reserved' USING ERRCODE='23505';
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fcboard_check_alias BEFORE INSERT OR UPDATE OF invite_code ON accounts
 FOR EACH ROW EXECUTE FUNCTION fcboard_check_alias();
CREATE TABLE IF NOT EXISTS fcboard_benefits(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL, account_id text NOT NULL REFERENCES accounts,
 kind text NOT NULL, original jsonb NOT NULL,PRIMARY KEY(source,kind,legacy_id)
);
CREATE INDEX IF NOT EXISTS fcboard_benefits_owner ON fcboard_benefits(account_id,kind,legacy_id);
CREATE TABLE IF NOT EXISTS fcboard_cards(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL, code_digest text UNIQUE NOT NULL,
 original jsonb NOT NULL, carried boolean NOT NULL,PRIMARY KEY(source,legacy_id)
);
CREATE TABLE IF NOT EXISTS fcboard_articles(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,kind text NOT NULL, article_id text NOT NULL UNIQUE REFERENCES articles,
 original jsonb NOT NULL, PRIMARY KEY(source,kind,legacy_id)
);
CREATE TABLE IF NOT EXISTS fcboard_tickets(
 source text NOT NULL REFERENCES fcboard_import, legacy_id bigint NOT NULL,account_id text NOT NULL REFERENCES accounts,
 thread_id text NOT NULL REFERENCES support_threads,round_no bigint NOT NULL,original jsonb NOT NULL,
 PRIMARY KEY(source,legacy_id),UNIQUE(thread_id,round_no)
);
-- Immutable decision record. Do not constrain future edits in the native panel.
CREATE TABLE IF NOT EXISTS fcboard_line_decisions (
 source text NOT NULL REFERENCES fcboard_import,legacy_id bigint NOT NULL,
 reviewed jsonb NOT NULL,PRIMARY KEY(source,legacy_id),
 FOREIGN KEY(source,legacy_id) REFERENCES fcboard_groups
);

-- Historical referrals can reference accounts removed before the export.
CREATE TABLE IF NOT EXISTS fcboard_referral_archive(
 source text NOT NULL REFERENCES fcboard_import, kind text NOT NULL,
 legacy_id bigint NOT NULL, original jsonb NOT NULL, PRIMARY KEY(source,kind,legacy_id)
);
