CREATE TABLE IF NOT EXISTS resource_jobs (
 id text PRIMARY KEY, owner text NOT NULL, op_key text NOT NULL, spec jsonb NOT NULL,
 seal text NOT NULL, deadline bigint NOT NULL, state text NOT NULL DEFAULT 'preview'
 CHECK (state IN ('preview','queued','applying','checking','active','review','expired')),
 external_id text NOT NULL DEFAULT '', agent_id text REFERENCES agents,
 attempts integer NOT NULL DEFAULT 0, reason text NOT NULL DEFAULT '', revision bigint NOT NULL DEFAULT 1,
 updated bigint NOT NULL, due bigint NOT NULL DEFAULT 0, lease text, UNIQUE(owner,op_key)
);
CREATE INDEX IF NOT EXISTS resource_ready ON resource_jobs(due) WHERE state IN ('queued','applying','checking');
CREATE UNIQUE INDEX IF NOT EXISTS resource_name ON resource_jobs
 ((spec->>'provider'),(spec->>'account'),(spec->>'region'),(spec->>'kind'),(spec->>'name'))
 WHERE state NOT IN ('preview','expired');
CREATE UNIQUE INDEX IF NOT EXISTS resource_external ON resource_jobs
 ((spec->>'provider'),(spec->>'account'),(spec->>'region'),(spec->>'kind'),external_id)
 WHERE external_id<>'';
CREATE TABLE IF NOT EXISTS resource_events (
 seq bigserial PRIMARY KEY,job text NOT NULL REFERENCES resource_jobs, state text NOT NULL, at bigint NOT NULL, reason text NOT NULL
);
CREATE TABLE IF NOT EXISTS lab_receipts (
 job text PRIMARY KEY, seal text NOT NULL, monthly bigint NOT NULL, external_id text UNIQUE NOT NULL
);
CREATE TABLE IF NOT EXISTS operation_alerts (
 id text PRIMARY KEY, kind text NOT NULL, object text NOT NULL, level text NOT NULL, opened bigint NOT NULL,
 acknowledged bigint NOT NULL DEFAULT 0, staff_id text, resolved bigint NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS unresolved ON operation_alerts(kind,object) WHERE resolved=0;
CREATE INDEX IF NOT EXISTS event_history ON resource_events(job,seq);
CREATE INDEX IF NOT EXISTS notices_retry ON notices(retry_at) WHERE state IN ('queued','sending');
CREATE UNIQUE INDEX IF NOT EXISTS resource_agent ON resource_jobs(agent_id) WHERE state='active' AND agent_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS mailbox(
 notice_id text PRIMARY KEY REFERENCES notices ON DELETE CASCADE,
 received timestamptz NOT NULL DEFAULT now()
);

-- Metadata and operating costs never participate in the customer ledger.
CREATE TABLE IF NOT EXISTS cloud_directory (
 alias text PRIMARY KEY, vendor text NOT NULL, label text NOT NULL, version bigint NOT NULL, updated bigint NOT NULL);
CREATE TABLE IF NOT EXISTS machine_expenses (
 machine text PRIMARY KEY REFERENCES machines, version bigint NOT NULL, currency text NOT NULL, monthly bigint CHECK(monthly>=0),
 expires bigint NOT NULL, updated bigint NOT NULL);
CREATE TABLE IF NOT EXISTS expense_periods (
 period text PRIMARY KEY, as_of bigint NOT NULL, items jsonb NOT NULL);
CREATE TABLE IF NOT EXISTS asset_changes (
 job text NOT NULL REFERENCES resource_jobs, revision bigint NOT NULL, actor text NOT NULL, changed bigint NOT NULL,
 previous jsonb NOT NULL, proposed jsonb NOT NULL, PRIMARY KEY(job,revision));
CREATE TABLE IF NOT EXISTS mirror_events (
 seq bigserial PRIMARY KEY, job text NOT NULL REFERENCES resource_jobs, deployment text NOT NULL, revision bigint NOT NULL,
 state text NOT NULL, actor text NOT NULL, checked bigint NOT NULL);
CREATE INDEX IF NOT EXISTS mirror_history ON mirror_events(job,deployment,seq DESC);
