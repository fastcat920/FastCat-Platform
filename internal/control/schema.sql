-- Migrations are applied under a transaction-scoped advisory lock.
CREATE TABLE IF NOT EXISTS plans (
 id text PRIMARY KEY, name text NOT NULL,
 device_limit smallint NOT NULL CHECK (device_limit BETWEEN 1 AND 200),
 quota bigint NOT NULL CHECK (quota > 0)
);
ALTER TABLE plans ADD COLUMN IF NOT EXISTS bandwidth_mbps integer NOT NULL DEFAULT 0 CHECK (bandwidth_mbps BETWEEN 0 AND 100000);
CREATE TABLE IF NOT EXISTS accounts (
 id text PRIMARY KEY, email text UNIQUE NOT NULL, secret bytea NOT NULL,
 plan_id text NOT NULL REFERENCES plans, expires bigint NOT NULL,
 suspended boolean NOT NULL DEFAULT false, used bigint NOT NULL DEFAULT 0 CHECK(used>=0),
 period bigint NOT NULL DEFAULT 1
);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS rekey boolean NOT NULL DEFAULT false;
-- Held values belong to a subscription. Personal overrides take precedence.
ALTER TABLE accounts
 ADD COLUMN IF NOT EXISTS held_groups text[],
 ADD COLUMN IF NOT EXISTS held_quota bigint,
 ADD COLUMN IF NOT EXISTS held_devices smallint,
 ADD COLUMN IF NOT EXISTS held_bandwidth integer,
 ADD COLUMN IF NOT EXISTS custom_quota bigint CHECK(custom_quota BETWEEN 1 AND 9007199254740991),
 ADD COLUMN IF NOT EXISTS custom_devices smallint CHECK(custom_devices BETWEEN 1 AND 200),
 ADD COLUMN IF NOT EXISTS custom_bandwidth integer CHECK(custom_bandwidth BETWEEN 0 AND 100000);
CREATE OR REPLACE VIEW account_plans AS
 SELECT a.id account_id,p.id,p.name,
 coalesce(a.custom_quota,a.held_quota,p.quota) quota,
 coalesce(a.custom_devices,a.held_devices,p.device_limit) device_limit,
 coalesce(a.custom_bandwidth,a.held_bandwidth,p.bandwidth_mbps) bandwidth_mbps,
 p.quota base_quota,p.device_limit base_devices,p.bandwidth_mbps base_bandwidth
 FROM accounts a JOIN plans p ON p.id=a.plan_id;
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

ALTER TABLE devices ADD COLUMN IF NOT EXISTS platform text NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS last_seen bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS by_granted_line ON plan_lines(line_id,plan_id);
CREATE INDEX IF NOT EXISTS active_plan_expiry ON accounts(plan_id,expires) WHERE NOT suspended;

CREATE TABLE IF NOT EXISTS access_groups (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS access_plans (
 group_id text REFERENCES access_groups ON DELETE CASCADE, plan_id text REFERENCES plans,
 PRIMARY KEY(group_id,plan_id)
);
CREATE TABLE IF NOT EXISTS access_lines (
 group_id text REFERENCES access_groups ON DELETE CASCADE, line_id text REFERENCES lines,
 PRIMARY KEY(group_id,line_id)
);
CREATE INDEX IF NOT EXISTS access_plan_lookup ON access_plans(plan_id);
CREATE INDEX IF NOT EXISTS access_line_lookup ON access_lines(line_id);
CREATE OR REPLACE VIEW inherited_plan_lines AS
 SELECT p.plan_id,l.line_id FROM access_plans p JOIN access_lines l USING(group_id);
CREATE OR REPLACE VIEW effective_plan_lines AS
 SELECT plan_id,line_id FROM plan_lines UNION SELECT plan_id,line_id FROM inherited_plan_lines;
ALTER TABLE plans ADD COLUMN IF NOT EXISTS display_rank integer NOT NULL DEFAULT 0;
ALTER TABLE lines ADD COLUMN IF NOT EXISTS display_rank integer NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS account_access (
 account_id text PRIMARY KEY REFERENCES accounts, group_id text NOT NULL REFERENCES access_groups
);
CREATE INDEX IF NOT EXISTS access_member_count ON account_access(group_id);
-- NULL follows the catalog; an empty snapshot intentionally has no inherited groups.
CREATE OR REPLACE VIEW account_plan_groups AS
 SELECT a.id AS account_id,ap.group_id FROM accounts a JOIN access_plans ap ON ap.plan_id=a.plan_id WHERE a.held_groups IS NULL
 UNION ALL SELECT id,unnest(held_groups) FROM accounts WHERE held_groups IS NOT NULL;
CREATE OR REPLACE VIEW authorized_account_lines AS
 SELECT a.id account_id,b.line_id FROM accounts a JOIN plan_lines b ON b.plan_id=a.plan_id
 WHERE NOT EXISTS(SELECT FROM account_access u WHERE u.account_id=a.id)
 UNION SELECT ap.account_id,l.line_id FROM account_plan_groups ap JOIN access_lines l USING(group_id)
 WHERE NOT EXISTS(SELECT FROM account_access u WHERE u.account_id=ap.account_id)
 UNION SELECT u.account_id,l.line_id FROM account_access u JOIN access_lines l USING(group_id);
CREATE TABLE IF NOT EXISTS member_messages(
 id text PRIMARY KEY,account_id text NOT NULL REFERENCES accounts,
 subject text NOT NULL, body text NOT NULL, attempts int NOT NULL DEFAULT 0,
 due timestamptz NOT NULL DEFAULT now(),created timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS member_messages_due ON member_messages(due) WHERE attempts<4;

CREATE TABLE IF NOT EXISTS legacy_client_settings (
 singleton boolean PRIMARY KEY CHECK(singleton),
 revision bigint NOT NULL,
 addresses jsonb NOT NULL
);

-- Management is available before the legacy services are activated. A manual
-- draft names its intended source. Preserve the import FK for snapshot rows.
CREATE TABLE IF NOT EXISTS fcboard_import (
 source text PRIMARY KEY, fingerprint text NOT NULL, captured bigint NOT NULL,
 result jsonb NOT NULL, imported_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE fcboard_import ADD COLUMN IF NOT EXISTS periods_checked boolean NOT NULL DEFAULT false;
ALTER TABLE fcboard_import ADD COLUMN IF NOT EXISTS numbers_applied boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS fcboard_nodes(
 source text NOT NULL,
 legacy_id bigint NOT NULL, definition jsonb NOT NULL,
 rate bigint NOT NULL CHECK(rate BETWEEN 0 AND 1000000), enabled boolean NOT NULL,
 PRIMARY KEY(source,legacy_id)
);
CREATE TABLE IF NOT EXISTS fcboard_node_groups(
 source text NOT NULL, legacy_id bigint NOT NULL, group_id text NOT NULL REFERENCES access_groups,
 PRIMARY KEY(source,legacy_id,group_id), FOREIGN KEY(source,legacy_id) REFERENCES fcboard_nodes
);
CREATE TABLE IF NOT EXISTS fcboard_barriers(
 source text NOT NULL,legacy_id bigint NOT NULL,cut bigint NOT NULL,
 PRIMARY KEY(source,legacy_id), FOREIGN KEY(source,legacy_id) REFERENCES fcboard_nodes
);

ALTER TABLE fcboard_nodes ADD COLUMN IF NOT EXISTS import_source text REFERENCES fcboard_import;
DO $$
BEGIN
 IF EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid='fcboard_nodes'::regclass AND conname='fcboard_nodes_source_fkey') THEN
   UPDATE fcboard_nodes SET import_source=source;
   ALTER TABLE fcboard_nodes DROP CONSTRAINT fcboard_nodes_source_fkey;
 END IF;
END $$;
ALTER TABLE fcboard_nodes ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
ALTER TABLE fcboard_nodes ADD COLUMN IF NOT EXISTS retired_at bigint NOT NULL DEFAULT 0;
ALTER TABLE fcboard_nodes ADD COLUMN IF NOT EXISTS token_hash text NOT NULL DEFAULT '';
ALTER TABLE fcboard_nodes ADD COLUMN IF NOT EXISTS sealed bytea;
CREATE INDEX IF NOT EXISTS fcboard_node_parent ON fcboard_nodes(source,((definition->>'parent')::bigint)) WHERE retired_at=0;
CREATE INDEX IF NOT EXISTS fcboard_group_lookup ON fcboard_node_groups(group_id);
CREATE TABLE IF NOT EXISTS fcboard_node_contact(
 source text NOT NULL, legacy_id bigint NOT NULL, last_config bigint NOT NULL DEFAULT 0,
 last_users bigint NOT NULL DEFAULT 0, last_push bigint NOT NULL DEFAULT 0,
 online bigint NOT NULL DEFAULT 0, sampled bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(source,legacy_id), FOREIGN KEY(source,legacy_id) REFERENCES fcboard_nodes
);
