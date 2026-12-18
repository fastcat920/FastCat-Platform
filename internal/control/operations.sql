ALTER TABLE agents ADD COLUMN IF NOT EXISTS scope text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS revisions (
 agent_id text NOT NULL REFERENCES agents, rev bigint NOT NULL CHECK(rev>0), spec jsonb NOT NULL,
 created timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(agent_id,rev)
);
CREATE TABLE IF NOT EXISTS agent_status (
 agent_id text PRIMARY KEY REFERENCES agents, desired bigint NOT NULL DEFAULT 0, applied bigint NOT NULL DEFAULT 0,
 healthy boolean NOT NULL DEFAULT false, reason text NOT NULL DEFAULT 'pending', seen timestamptz
);
CREATE TABLE IF NOT EXISTS line_paths (
 line_id text PRIMARY KEY REFERENCES lines, group_id text NOT NULL
);
CREATE TABLE IF NOT EXISTS path_hops (
 line_id text NOT NULL REFERENCES line_paths, agent_id text NOT NULL REFERENCES agents, pos integer NOT NULL,
 PRIMARY KEY(line_id,pos), UNIQUE(line_id,agent_id)
);
ALTER TABLE path_hops ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 0;
ALTER TABLE lines ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
ALTER TABLE lines ADD COLUMN IF NOT EXISTS rate_bp integer NOT NULL DEFAULT 10000 CHECK(rate_bp BETWEEN 100 AND 100000);
ALTER TABLE grants ADD COLUMN IF NOT EXISTS rate_bp integer NOT NULL DEFAULT 10000 CHECK(rate_bp BETWEEN 100 AND 100000);
ALTER TABLE usage_batches ADD COLUMN IF NOT EXISTS billed bigint CHECK(billed>=0);
CREATE TABLE IF NOT EXISTS usage_carry (
 account_id text NOT NULL REFERENCES accounts, period bigint NOT NULL, fraction integer NOT NULL DEFAULT 0 CHECK(fraction>=0 AND fraction<10000),
 PRIMARY KEY(account_id,period)
);
CREATE INDEX IF NOT EXISTS grants_line_expiry ON grants(line_id,expires);
-- Keep foreign keys intact for historical usage while closing the old identity.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS retired_at timestamptz CHECK (retired_at IS NULL OR NOT enabled);
ALTER TABLE lines ADD COLUMN IF NOT EXISTS retired_at timestamptz CHECK (retired_at IS NULL OR NOT enabled);
CREATE OR REPLACE VIEW legacy_available_lines AS
 SELECT l.* FROM lines l JOIN agents ag ON l.agent_id=ag.id WHERE l.enabled AND ag.enabled
 AND (ag.scope='' OR EXISTS (SELECT 1 FROM path_hops h WHERE h.line_id=l.id AND h.agent_id=ag.id))
 AND NOT EXISTS (
 SELECT 1 FROM path_hops h JOIN agents a ON h.agent_id=a.id LEFT JOIN agent_status s ON a.id=s.agent_id
 WHERE h.line_id=l.id AND
 (NOT a.enabled OR s.agent_id IS NULL OR s.desired<>h.revision OR NOT s.healthy OR s.applied<>s.desired OR s.seen IS NULL OR s.seen<now()-interval '30 seconds')
 );

CREATE TABLE IF NOT EXISTS host_enrollments (
 id text PRIMARY KEY, scope text NOT NULL, digest text NOT NULL UNIQUE, expires bigint NOT NULL
);
ALTER TABLE host_enrollments ADD COLUMN IF NOT EXISTS quick jsonb;
