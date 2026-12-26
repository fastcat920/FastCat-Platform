-- Existing staff retain their business permissions. A linked service-only
-- identity never inherits the general employee's customer-management grants.
ALTER TABLE staff ADD COLUMN IF NOT EXISTS seat_only boolean NOT NULL DEFAULT false;
ALTER TABLE notification_duty ADD COLUMN IF NOT EXISTS max_capacity integer NOT NULL DEFAULT 50 CHECK (max_capacity BETWEEN 1 AND 50);
ALTER TABLE notification_duty ADD COLUMN IF NOT EXISTS seat_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE notification_duty ADD COLUMN IF NOT EXISTS supervisor boolean NOT NULL DEFAULT false;
ALTER TABLE notification_duty ADD COLUMN IF NOT EXISTS capabilities text[] NOT NULL DEFAULT '{profile,orders,ai,diagnose,transfer}' CHECK(capabilities <@ ARRAY['profile','orders','ai','diagnose','transfer']::text[]);
CREATE INDEX IF NOT EXISTS active_seat_chats ON support_threads(assigned) WHERE NOT closed;

-- Grants belong to one login, including requests already sent to that
-- device. Password changes, session replacement and logout all retire them.
CREATE INDEX IF NOT EXISTS support_grant_session ON support_permissions(session_digest);
CREATE OR REPLACE FUNCTION revoke_support_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM support_permissions WHERE session_digest=OLD.digest;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER revoke_support_web AFTER DELETE ON web_sessions
 FOR EACH ROW EXECUTE FUNCTION revoke_support_grant();
CREATE OR REPLACE TRIGGER revoke_support_device AFTER UPDATE OF revoked ON sessions
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION revoke_support_grant();
CREATE OR REPLACE TRIGGER revoke_support_device_deleted AFTER DELETE ON sessions
 FOR EACH ROW EXECUTE FUNCTION revoke_support_grant();
