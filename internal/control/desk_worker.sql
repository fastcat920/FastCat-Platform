-- Keep only references to the latest pending customer question. The chat
-- transcript is the sole source of text, including after a worker restart.
CREATE TABLE IF NOT EXISTS desk_ai_jobs (
 thread_id text PRIMARY KEY REFERENCES support_threads(id) ON DELETE CASCADE,
 seq bigint NOT NULL REFERENCES support_messages(seq) ON DELETE CASCADE,
 round_no bigint NOT NULL, agent_id text NOT NULL, policy_revision bigint NOT NULL,
 queued_at bigint NOT NULL, deadline bigint NOT NULL,
 lease text NOT NULL DEFAULT '', lease_until bigint NOT NULL DEFAULT 0
);
ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS ready_at timestamptz NOT NULL DEFAULT '-infinity';
CREATE INDEX IF NOT EXISTS desk_ai_due ON desk_ai_jobs(lease_until,queued_at);

ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS burst_start timestamptz NOT NULL DEFAULT now();
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS ai_handback_seq bigint NOT NULL DEFAULT 0;

-- Follow-ups queued while an overdue batch is already running.
ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS pending_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS pending_at timestamptz;
ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS prior_reply bigint NOT NULL DEFAULT 0;
ALTER TABLE desk_ai_jobs ADD COLUMN IF NOT EXISTS prior_question bigint NOT NULL DEFAULT 0;
