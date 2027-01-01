ALTER TABLE accounts ADD COLUMN IF NOT EXISTS balance bigint NOT NULL DEFAULT 0 CHECK(balance>=0);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS commission bigint NOT NULL DEFAULT 0 CHECK(commission>=0);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS member_bp integer NOT NULL DEFAULT 0 CHECK(member_bp BETWEEN 0 AND 10000);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS referral_bp integer NOT NULL DEFAULT 0 CHECK(referral_bp BETWEEN 0 AND 10000);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS all_orders boolean NOT NULL DEFAULT false;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS inviter text REFERENCES accounts;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS invite_code text;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS reset_at bigint NOT NULL DEFAULT 0;
-- The first six bytes of a v4 UUID contain no version or variant bits.
-- Reject the last eight byte values to give all 62 characters equal weight.
CREATE OR REPLACE FUNCTION next_invite_code() RETURNS text LANGUAGE plpgsql VOLATILE AS $$
DECLARE
 alphabet CONSTANT text := 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
 candidate text; entropy bytea; b int;
BEGIN
 LOOP
  candidate := '';
  WHILE length(candidate)<8 LOOP
   entropy := uuid_send(gen_random_uuid());
   FOR i IN 0..5 LOOP
    b := get_byte(entropy,i);
    IF b<248 THEN
     candidate := candidate || substr(alphabet,1+b%62,1);
     EXIT WHEN length(candidate)=8;
    END IF;
   END LOOP;
  END LOOP;
  IF NOT EXISTS (SELECT FROM accounts WHERE invite_code=candidate) THEN
   RETURN candidate;
  END IF;
 END LOOP;
END $$;
ALTER TABLE accounts ALTER COLUMN invite_code SET DEFAULT next_invite_code();
UPDATE accounts SET invite_code=DEFAULT WHERE invite_code IS NULL;
ALTER TABLE accounts ALTER COLUMN invite_code SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS account_invite ON accounts(invite_code);
CREATE INDEX IF NOT EXISTS account_referral ON accounts(inviter);
CREATE TABLE IF NOT EXISTS products (
 plan_id text PRIMARY KEY REFERENCES plans, config jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS orders (
 id text PRIMARY KEY, account_id text NOT NULL REFERENCES accounts, op_key text NOT NULL, request_hash text NOT NULL,
 quote jsonb NOT NULL, status text NOT NULL CHECK(status IN ('pending','paid','cancelled','expired')),
 created bigint NOT NULL, expires bigint NOT NULL, paid bigint, payment_ref text UNIQUE,
 UNIQUE(account_id,op_key)
);
-- Keep old order identifiers stable for receipts, third-party callbacks and imports.
ALTER TABLE orders ADD COLUMN IF NOT EXISTS order_no text;
CREATE UNIQUE INDEX IF NOT EXISTS order_public_number ON orders(order_no);
CREATE INDEX IF NOT EXISTS paid_plan_purchases ON orders(account_id,paid)
 WHERE status='paid' AND quote->>'action'='purchase' AND (quote->>'final')::bigint>0;
CREATE INDEX IF NOT EXISTS pending_receipt_migration ON orders(account_id)
 WHERE order_no IS NULL AND NOT (quote ? 'kind');
CREATE UNIQUE INDEX IF NOT EXISTS order_pending ON orders(account_id) WHERE status='pending';
CREATE INDEX IF NOT EXISTS orders_by_account ON orders(account_id,created DESC);
CREATE INDEX IF NOT EXISTS orders_by_timeout ON orders(expires) WHERE status='pending';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS service_until bigint NOT NULL DEFAULT 0;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS carried_balance bigint NOT NULL DEFAULT 0 CHECK(carried_balance>=0);
CREATE TABLE IF NOT EXISTS order_policy (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL,
 allow_change boolean NOT NULL, credit boolean NOT NULL, method text NOT NULL CHECK(method IN ('combined','time')),
 surplus text NOT NULL CHECK(surplus IN ('wallet','cap')), downgrade boolean NOT NULL, reset_on_renew boolean NOT NULL
);
INSERT INTO order_policy VALUES(true,1,true,true,'combined','wallet',true,false) ON CONFLICT DO NOTHING;
-- Monthly slices belong to a single settled source purchase. A switch
-- reserves these rows at checkout, then consumes or releases them atomically.
CREATE TABLE IF NOT EXISTS order_periods(
 order_id text NOT NULL REFERENCES orders, sequence smallint NOT NULL CHECK(sequence BETWEEN 1 AND 60),
 starts bigint NOT NULL, ends bigint NOT NULL CHECK(ends>starts),
 previous_usage bigint NOT NULL DEFAULT 0 CHECK(previous_usage>=0),
 reserved_by text REFERENCES orders, consumed_by text REFERENCES orders,
 CHECK(reserved_by IS NULL OR consumed_by IS NULL),
 PRIMARY KEY(order_id,sequence)
);
CREATE INDEX IF NOT EXISTS period_reservations ON order_periods(reserved_by) WHERE reserved_by IS NOT NULL;
CREATE INDEX IF NOT EXISTS period_active ON order_periods(order_id,ends) WHERE consumed_by IS NULL;
CREATE TABLE IF NOT EXISTS coupons (
 id text PRIMARY KEY, account_id text NOT NULL REFERENCES accounts, data jsonb NOT NULL,
 reserved text REFERENCES orders, used text REFERENCES orders,
 CHECK(reserved IS NULL OR used IS NULL)
);
CREATE INDEX IF NOT EXISTS account_coupon ON coupons(account_id);
CREATE TABLE IF NOT EXISTS money_ledger (
 seq bigserial PRIMARY KEY, account_id text NOT NULL REFERENCES accounts,
 pocket text NOT NULL CHECK(pocket IN ('balance','commission')), delta bigint NOT NULL CHECK(delta<>0),
 after_value bigint NOT NULL CHECK(after_value>=0), event text NOT NULL, reference text NOT NULL, created bigint NOT NULL,
 UNIQUE(account_id,pocket,event,reference)
);
CREATE INDEX IF NOT EXISTS account_ledger ON money_ledger(account_id,seq DESC);
CREATE TABLE IF NOT EXISTS gifts (
 hash text PRIMARY KEY, amount bigint NOT NULL CHECK(amount>0), expires bigint NOT NULL, owner text REFERENCES accounts
);
-- Look up a customer's redeemed cards in stable order during reconciliation.
-- Outstanding cards have no owner and do not need a second index.
CREATE INDEX IF NOT EXISTS redeemed_gifts_by_owner ON gifts(owner, hash) WHERE owner IS NOT NULL;
CREATE TABLE IF NOT EXISTS withdrawals (
 id text PRIMARY KEY, account_id text NOT NULL REFERENCES accounts, op_key text NOT NULL, request_hash text NOT NULL,
 amount bigint NOT NULL CHECK(amount>0), method text NOT NULL, destination text NOT NULL,
 status text NOT NULL CHECK(status IN ('requested','approved','declined')), created bigint NOT NULL, UNIQUE(account_id,op_key)
);
ALTER TABLE withdrawals ADD COLUMN IF NOT EXISTS decision_at bigint NOT NULL DEFAULT 0;
ALTER TABLE withdrawals ADD COLUMN IF NOT EXISTS reviewer text NOT NULL DEFAULT '';
ALTER TABLE withdrawals ADD COLUMN IF NOT EXISTS reason text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS withdrawal_queue ON withdrawals(status,created,id);
-- An approval from before payment tracking has no event. Its state is unknown.
CREATE TABLE IF NOT EXISTS payout_events (
 withdrawal text NOT NULL REFERENCES withdrawals, revision bigint NOT NULL CHECK(revision>0),
 stage text NOT NULL CHECK(stage IN ('waiting','processing','verify','paid')),
 actor text NOT NULL, note text NOT NULL, receipt text NOT NULL DEFAULT '', recorded bigint NOT NULL,
 PRIMARY KEY(withdrawal,revision), CHECK((stage='paid')=(receipt<>''))
);
CREATE UNIQUE INDEX IF NOT EXISTS unique_payout_receipt ON payout_events(lower(receipt)) WHERE stage='paid';
-- Existing accounts keep their exact previous rates, including explicit zero.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS registered_at bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS direct_invitations ON accounts(inviter,registered_at DESC,id DESC) WHERE inviter IS NOT NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS referral_override boolean NOT NULL DEFAULT true;
CREATE TABLE IF NOT EXISTS referral_policy(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL,
 bp integer NOT NULL CHECK(bp BETWEEN 0 AND 10000), all_orders boolean NOT NULL
);
INSERT INTO referral_policy VALUES(true,1,0,false) ON CONFLICT DO NOTHING;
ALTER TABLE gifts ADD COLUMN IF NOT EXISTS suffix text NOT NULL DEFAULT '';
ALTER TABLE gifts ADD COLUMN IF NOT EXISTS created_by text NOT NULL DEFAULT '';
ALTER TABLE gifts ADD COLUMN IF NOT EXISTS created_at bigint NOT NULL DEFAULT 0;
ALTER TABLE gifts ADD COLUMN IF NOT EXISTS redeemed_at bigint NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS commission_bp integer;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS commission_base bigint;
CREATE INDEX IF NOT EXISTS ledger_by_time ON money_ledger(created DESC, seq DESC);
CREATE TABLE IF NOT EXISTS account_actions (
 account_id text NOT NULL REFERENCES accounts, action text NOT NULL, op_key text NOT NULL, request_hash text NOT NULL, created bigint NOT NULL,
 PRIMARY KEY(account_id,action,op_key)
);

CREATE TABLE IF NOT EXISTS web_sessions (
 digest text PRIMARY KEY,account_id text NOT NULL REFERENCES accounts,public_key bytea NOT NULL,expires bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS qr_sessions (
 id text PRIMARY KEY,name text NOT NULL,check_code text NOT NULL,expires bigint NOT NULL,
 public_key bytea NOT NULL,approver text REFERENCES sessions(digest)
);
CREATE INDEX IF NOT EXISTS qr_expiry ON qr_sessions(expires);

-- Keep the signing identity stable across retries and merchant rotation.
CREATE TABLE IF NOT EXISTS epay_settings (
 revision bigint PRIMARY KEY, enabled boolean NOT NULL, sealed bytea NOT NULL
);
ALTER TABLE epay_settings ADD COLUMN IF NOT EXISTS channel text NOT NULL DEFAULT 'default';
ALTER TABLE epay_settings ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '易支付';
ALTER TABLE epay_settings ADD COLUMN IF NOT EXISTS priority integer NOT NULL DEFAULT 1000;
ALTER TABLE epay_settings ADD COLUMN IF NOT EXISTS updated_at bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS epay_channel_revision ON epay_settings(channel, revision DESC);
CREATE TABLE IF NOT EXISTS epay_last_failure(
 revision bigint PRIMARY KEY REFERENCES epay_settings, occurred bigint NOT NULL, reason text NOT NULL
);
CREATE TABLE IF NOT EXISTS epay_orders (
 order_id text PRIMARY KEY REFERENCES orders, merchant_number text UNIQUE NOT NULL,
 revision bigint NOT NULL REFERENCES epay_settings
);

CREATE TABLE IF NOT EXISTS client_features (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL DEFAULT 1, support boolean NOT NULL DEFAULT true,
 store boolean NOT NULL DEFAULT true, invite boolean NOT NULL DEFAULT true,
 latency text NOT NULL DEFAULT '' CHECK(latency IN ('','number','icon'))
);
ALTER TABLE client_features ADD COLUMN IF NOT EXISTS links jsonb NOT NULL DEFAULT '{}';
INSERT INTO client_features(singleton) VALUES(true) ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS registration_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL,
 enabled boolean NOT NULL, invite boolean NOT NULL, verify boolean NOT NULL,
 plan text REFERENCES plans, days integer NOT NULL CHECK(days BETWEEN 0 AND 3650)
);
ALTER TABLE registration_settings
 ADD COLUMN IF NOT EXISTS block_aliases boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS whitelist_enabled boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS email_domains text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS registration_codes (
 email text PRIMARY KEY, nonce text NOT NULL, expires bigint NOT NULL, attempts integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS orders_by_created_id ON orders(created DESC,id DESC);

CREATE TABLE IF NOT EXISTS client_routing_versions(
 revision bigint PRIMARY KEY, policy jsonb NOT NULL, platform text NOT NULL,
 percent int NOT NULL CHECK(percent BETWEEN 1 AND 100),
 created bigint NOT NULL, actor text NOT NULL);

-- Compressed immutable objects travel with the panel database backup.
CREATE TABLE IF NOT EXISTS rule_objects(
 digest text PRIMARY KEY, body bytea NOT NULL CHECK(octet_length(body) BETWEEN 1 AND 3145728));
CREATE TABLE IF NOT EXISTS rule_catalog(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 settings jsonb NOT NULL DEFAULT '{"check":true,"weekly":true,"notify":true,"day":1,"fetchAt":"04:00","publishAt":"04:30","platform":"","percent":100}',
 candidate jsonb, tags jsonb, checked bigint NOT NULL DEFAULT 0, attempted bigint NOT NULL DEFAULT 0,
 failures int NOT NULL DEFAULT 0, fault text NOT NULL DEFAULT '', warning text NOT NULL DEFAULT '',
 scheduled bigint NOT NULL DEFAULT 0, requested boolean NOT NULL DEFAULT false, busy_until bigint NOT NULL DEFAULT 0);
INSERT INTO rule_catalog(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS rule_releases(
 revision bigint PRIMARY KEY, manifest jsonb NOT NULL, platform text NOT NULL,
 percent integer NOT NULL CHECK(percent BETWEEN 1 AND 100), created bigint NOT NULL,
 kind text NOT NULL, actor text NOT NULL);

CREATE TABLE IF NOT EXISTS rule_receipts(
 device text PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
 desired bigint NOT NULL,revision bigint NOT NULL,state text NOT NULL,seen bigint NOT NULL);

-- Billing continuity survives removal of legacy APIs and credentials.
CREATE TABLE IF NOT EXISTS subscription_calendars (
 account_id text PRIMARY KEY REFERENCES accounts ON DELETE CASCADE,
 method smallint NOT NULL CHECK(method BETWEEN 0 AND 4),
 not_before bigint NOT NULL CHECK(not_before>=0)
);
CREATE OR REPLACE FUNCTION retire_subscription_calendar() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM subscription_calendars WHERE account_id=NEW.id;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER retire_subscription_calendar AFTER UPDATE OF plan_id ON accounts
 FOR EACH ROW WHEN (OLD.plan_id IS DISTINCT FROM NEW.plan_id) EXECUTE FUNCTION retire_subscription_calendar();

-- Account traffic history remains queryable after the old adapter retires.
-- Aggregates are presentation only and must never be charged a second time.
CREATE TABLE IF NOT EXISTS imported_daily_usage(
 account_id text NOT NULL REFERENCES accounts,day date NOT NULL,
 rate_bp bigint NOT NULL CHECK(rate_bp BETWEEN 0 AND 1000000),
 up bigint NOT NULL CHECK(up>=0),down bigint NOT NULL CHECK(down>=0),
 billed bigint NOT NULL CHECK(billed>=0),snapshot boolean NOT NULL,
 PRIMARY KEY(account_id,day,rate_bp,snapshot)
);
