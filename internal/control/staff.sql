CREATE TABLE IF NOT EXISTS staff (
 id text PRIMARY KEY, email text UNIQUE NOT NULL, name text NOT NULL,
 role text NOT NULL CHECK(role IN ('manager','finance','support','ops','publisher')),
 enabled boolean NOT NULL DEFAULT true, secret bytea NOT NULL
);
-- Preserve the primary role for rolling upgrades. Existing seats require a
-- review before receiving any new grant. Never auto-assign a second job.
ALTER TABLE staff ADD COLUMN IF NOT EXISTS extra_roles text[] NOT NULL DEFAULT '{}'
    CHECK (extra_roles <@ ARRAY['operator','ops','support','publisher','finance']::text[]);
ALTER TABLE staff ADD COLUMN IF NOT EXISTS desk_seen bigint NOT NULL DEFAULT 0;
ALTER TABLE staff ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
ALTER TABLE staff ADD COLUMN IF NOT EXISTS pending_review boolean NOT NULL DEFAULT true;
ALTER TABLE staff ALTER COLUMN pending_review SET DEFAULT false;
DO $$ BEGIN
 IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='staff'::regclass AND conname='staff_primary_job_check') THEN
    ALTER TABLE staff DROP CONSTRAINT IF EXISTS staff_role_check;
    ALTER TABLE staff ADD CONSTRAINT staff_primary_job_check CHECK(role IN ('manager','operator','finance','support','ops','publisher'));
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS staff_sessions (
 digest text PRIMARY KEY, staff_id text NOT NULL REFERENCES staff, public_key bytea NOT NULL, expires bigint NOT NULL
);
ALTER TABLE staff_sessions ADD COLUMN IF NOT EXISTS renew_until bigint NOT NULL DEFAULT 0;
ALTER TABLE staff_sessions ADD COLUMN IF NOT EXISTS desk_app boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS staff_session_owner ON staff_sessions(staff_id);
CREATE TABLE IF NOT EXISTS audit_events (
 id text PRIMARY KEY, occurred timestamptz NOT NULL DEFAULT clock_timestamp(), actor text NOT NULL, role text NOT NULL,
 action text NOT NULL, target text NOT NULL DEFAULT '', outcome text NOT NULL
);
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS task jsonb;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS changes jsonb NOT NULL DEFAULT '[]';
CREATE INDEX IF NOT EXISTS audit_by_date ON audit_events(occurred DESC);

CREATE TABLE IF NOT EXISTS panel_first_login(
 singleton boolean PRIMARY KEY CHECK(singleton),
 retired_at timestamptz NOT NULL DEFAULT now(),
 snapshot text NOT NULL DEFAULT '',
 failed boolean NOT NULL DEFAULT false
);
