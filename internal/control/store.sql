ALTER TABLE accounts ADD COLUMN IF NOT EXISTS balance bigint NOT NULL DEFAULT 0 CHECK(balance>=0);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS commission bigint NOT NULL DEFAULT 0 CHECK(commission>=0);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS member_bp integer NOT NULL DEFAULT 0 CHECK(member_bp BETWEEN 0 AND 10000);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS referral_bp integer NOT NULL DEFAULT 0 CHECK(referral_bp BETWEEN 0 AND 10000);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS all_orders boolean NOT NULL DEFAULT false;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS inviter text REFERENCES accounts;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS invite_code text;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS reset_at bigint NOT NULL DEFAULT 0;
ALTER TABLE accounts ALTER COLUMN invite_code SET DEFAULT substr(replace(gen_random_uuid()::text,'-',''),1,12);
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
CREATE UNIQUE INDEX IF NOT EXISTS order_pending ON orders(account_id) WHERE status='pending';
CREATE INDEX IF NOT EXISTS orders_by_account ON orders(account_id,created DESC);
CREATE INDEX IF NOT EXISTS orders_by_timeout ON orders(expires) WHERE status='pending';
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
CREATE TABLE IF NOT EXISTS epay_orders (
 order_id text PRIMARY KEY REFERENCES orders, merchant_number text UNIQUE NOT NULL,
 revision bigint NOT NULL REFERENCES epay_settings
);

CREATE TABLE IF NOT EXISTS registration_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL,
 enabled boolean NOT NULL, invite boolean NOT NULL, verify boolean NOT NULL,
 plan text REFERENCES plans, days integer NOT NULL CHECK(days BETWEEN 0 AND 3650)
);
CREATE TABLE IF NOT EXISTS registration_codes (
 email text PRIMARY KEY, nonce text NOT NULL, expires bigint NOT NULL, attempts integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS orders_by_created_id ON orders(created DESC,id DESC);
