-- Migrations are applied under a transaction-scoped advisory lock.
CREATE TABLE IF NOT EXISTS plans (
 id text PRIMARY KEY, name text NOT NULL,
 device_limit smallint NOT NULL CHECK (device_limit BETWEEN 1 AND 200),
 quota bigint NOT NULL CHECK (quota > 0)
);
CREATE TABLE IF NOT EXISTS accounts (
 id text PRIMARY KEY, email text UNIQUE NOT NULL, secret bytea NOT NULL,
 plan_id text NOT NULL REFERENCES plans, expires bigint NOT NULL,
 suspended boolean NOT NULL DEFAULT false, used bigint NOT NULL DEFAULT 0 CHECK(used>=0),
 period bigint NOT NULL DEFAULT 1
);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS rekey boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS devices (
 id text PRIMARY KEY, account_id text NOT NULL REFERENCES accounts,
 name text NOT NULL, public_key bytea NOT NULL, revoked boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX IF NOT EXISTS device_active ON devices(account_id,public_key) WHERE NOT revoked;
CREATE TABLE IF NOT EXISTS sessions (
 digest text PRIMARY KEY, device_id text NOT NULL REFERENCES devices,
 expires bigint NOT NULL, revoked boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS sessions_device ON sessions(device_id);
CREATE TABLE IF NOT EXISTS nonces (
 id text PRIMARY KEY, expires bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS nonces_expiry ON nonces(expires);
CREATE TABLE IF NOT EXISTS agents (
 id text PRIMARY KEY, secret_hash text NOT NULL, enabled boolean NOT NULL DEFAULT true
);
CREATE TABLE IF NOT EXISTS lines (
 id text PRIMARY KEY, name text NOT NULL, address text NOT NULL, server_name text NOT NULL,
 agent_id text NOT NULL REFERENCES agents, enabled boolean NOT NULL DEFAULT true
);
CREATE TABLE IF NOT EXISTS plan_lines (
 plan_id text NOT NULL REFERENCES plans, line_id text NOT NULL REFERENCES lines, PRIMARY KEY(plan_id,line_id)
);
CREATE TABLE IF NOT EXISTS grants (
 id text PRIMARY KEY, session_digest text NOT NULL REFERENCES sessions,
 line_id text NOT NULL REFERENCES lines, agent_id text NOT NULL REFERENCES agents,
 expires bigint NOT NULL, period bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS grants_expiry ON grants(agent_id, expires);
CREATE INDEX IF NOT EXISTS grants_session ON grants(session_digest);
CREATE TABLE IF NOT EXISTS usage_batches (
 agent_id text NOT NULL REFERENCES agents, batch_id text NOT NULL,
 grant_id text NOT NULL REFERENCES grants, up bigint NOT NULL CHECK(up>=0), down bigint NOT NULL CHECK(down>=0),
 received_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY(agent_id,batch_id)
);
CREATE INDEX IF NOT EXISTS usage_by_grant ON usage_batches(grant_id);
