CREATE TABLE IF NOT EXISTS staff (
 id text PRIMARY KEY, email text UNIQUE NOT NULL, name text NOT NULL,
 role text NOT NULL CHECK(role IN ('manager','finance','support','ops','publisher')),
 enabled boolean NOT NULL DEFAULT true, secret bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS staff_sessions (
 digest text PRIMARY KEY, staff_id text NOT NULL REFERENCES staff, public_key bytea NOT NULL, expires bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS staff_session_owner ON staff_sessions(staff_id);
CREATE TABLE IF NOT EXISTS audit_events (
 id text PRIMARY KEY, occurred timestamptz NOT NULL DEFAULT clock_timestamp(), actor text NOT NULL, role text NOT NULL,
 action text NOT NULL, target text NOT NULL DEFAULT '', outcome text NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_by_date ON audit_events(occurred DESC);
