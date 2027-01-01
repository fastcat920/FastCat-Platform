
-- Registration indicates protocol support only. The alias is never reused
-- for a new login on the same phone, including after logout/re-enrolment.
CREATE TABLE IF NOT EXISTS assist_endpoints(
 target text PRIMARY KEY, login text NOT NULL UNIQUE REFERENCES sessions(digest) ON DELETE CASCADE,
 seen bigint NOT NULL
);
CREATE TABLE IF NOT EXISTS assist_grants(
 id text PRIMARY KEY, thread_id text NOT NULL REFERENCES support_threads ON DELETE CASCADE,
 round_no bigint NOT NULL, target text NOT NULL, principal text NOT NULL,
 actor text NOT NULL CHECK(actor IN ('ai','staff')), name text NOT NULL,
 scope text NOT NULL CHECK(scope IN ('basic','deep','repair')), operation text NOT NULL DEFAULT '',
 op_key text NOT NULL, created bigint NOT NULL, expires bigint NOT NULL,
 state text NOT NULL CHECK(state IN ('pending','later','granted','used','declined','revoked','expired','cancelled')),
 changed_by text NOT NULL, UNIQUE(thread_id,round_no,principal,op_key),
 CHECK((scope='repair')=(operation<>''))
);
CREATE UNIQUE INDEX IF NOT EXISTS assist_open_target ON assist_grants(thread_id,target,scope)
 WHERE state IN ('pending','later','granted');
CREATE INDEX IF NOT EXISTS assist_active_expiry ON assist_grants(expires) WHERE state IN ('pending','later','granted');
CREATE INDEX IF NOT EXISTS assist_grant_thread ON assist_grants(thread_id,round_no,created DESC);
CREATE TABLE IF NOT EXISTS assist_events(
 seq bigserial PRIMARY KEY, request_id text NOT NULL REFERENCES assist_grants ON DELETE CASCADE,
 event text NOT NULL, actor text NOT NULL, happened bigint NOT NULL DEFAULT floor(extract(epoch FROM clock_timestamp()))
);
CREATE INDEX IF NOT EXISTS assist_grant_events ON assist_events(request_id, seq);
CREATE OR REPLACE FUNCTION assist_record() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.state IS DISTINCT FROM OLD.state THEN
  INSERT INTO assist_events(request_id,event,actor) VALUES(NEW.id,NEW.state,NEW.changed_by);
 END IF;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_changed AFTER INSERT OR UPDATE ON assist_grants
 FOR EACH ROW EXECUTE FUNCTION assist_record();
CREATE OR REPLACE TRIGGER assist_wake AFTER INSERT OR UPDATE ON assist_grants
 FOR EACH ROW EXECUTE FUNCTION fcp_chat_child_changed();
CREATE OR REPLACE FUNCTION assist_stop_thread() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE thread_id=NEW.id
  AND state IN ('pending','later','granted');
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_stop AFTER UPDATE ON support_threads FOR EACH ROW
 WHEN (NEW.assigned IS DISTINCT FROM OLD.assigned OR NEW.round_no<>OLD.round_no OR NEW.closed AND NOT OLD.closed
  OR OLD.ai_active AND NOT NEW.ai_active OR NEW.account_id IS DISTINCT FROM OLD.account_id)
 EXECUTE FUNCTION assist_stop_thread();


CREATE TABLE IF NOT EXISTS assist_tasks(
 id text PRIMARY KEY,thread_id text NOT NULL REFERENCES support_threads ON DELETE CASCADE,
 request_id text NOT NULL REFERENCES assist_grants ON DELETE CASCADE,
 op_key text NOT NULL,created bigint NOT NULL,started bigint NOT NULL DEFAULT 0,finished bigint NOT NULL DEFAULT 0,
 lease_end bigint NOT NULL DEFAULT 0,ticket text NOT NULL DEFAULT '',attempts integer NOT NULL DEFAULT 0,
 state text NOT NULL CHECK(state IN ('queued','running','done','failed','cancelled','timeout','unconfirmed','rolled_back')),
 UNIQUE(request_id,op_key)
);
CREATE UNIQUE INDEX IF NOT EXISTS assist_busy ON assist_tasks(request_id) WHERE state IN ('queued','running');
CREATE INDEX IF NOT EXISTS assist_task_thread ON assist_tasks(thread_id,created DESC);
CREATE OR REPLACE FUNCTION assist_task_record() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.state IS DISTINCT FROM OLD.state THEN
  INSERT INTO assist_events(request_id,event,actor) VALUES(NEW.request_id,NEW.state,
   CASE WHEN NEW.state IN ('cancelled','timeout','unconfirmed') THEN 'system'
    WHEN NEW.state='queued' THEN (SELECT principal FROM assist_grants WHERE id=NEW.request_id)
    ELSE 'device' END);
 END IF;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_task_changed AFTER INSERT OR UPDATE ON assist_tasks
 FOR EACH ROW EXECUTE FUNCTION assist_task_record();
CREATE OR REPLACE TRIGGER assist_task_wake AFTER INSERT OR UPDATE OF state ON assist_tasks
 FOR EACH ROW EXECUTE FUNCTION fcp_chat_child_changed();
CREATE OR REPLACE FUNCTION assist_stop_tasks() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_tasks SET state=CASE WHEN state='running' AND NEW.scope='repair' THEN 'unconfirmed' ELSE 'cancelled' END,
  finished=floor(extract(epoch FROM clock_timestamp())),ticket=''
 WHERE request_id=NEW.id AND state IN ('queued','running');
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_stop_tasks AFTER UPDATE OF state ON assist_grants FOR EACH ROW
 WHEN (OLD.state='granted' AND NEW.state<>'granted') EXECUTE FUNCTION assist_stop_tasks();
ALTER TABLE assist_tasks ADD COLUMN IF NOT EXISTS report jsonb;
CREATE INDEX IF NOT EXISTS assist_report_purge ON assist_tasks(finished) WHERE report IS NOT NULL;
CREATE TABLE IF NOT EXISTS assist_policy(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL DEFAULT 1,
 enabled boolean NOT NULL DEFAULT true,
 ai boolean NOT NULL DEFAULT true,
 deep boolean NOT NULL DEFAULT true,
 repair boolean NOT NULL DEFAULT true,
 log_days integer NOT NULL DEFAULT 7 CHECK(log_days BETWEEN 1 AND 7),
 report_days integer NOT NULL DEFAULT 30 CHECK(report_days BETWEEN log_days AND 30),
 audit_days integer NOT NULL DEFAULT 180 CHECK(audit_days BETWEEN report_days AND 180)
);
INSERT INTO assist_policy(singleton) VALUES(true) ON CONFLICT DO NOTHING;
ALTER TABLE assist_grants ADD COLUMN IF NOT EXISTS agent_id text NOT NULL DEFAULT '';
ALTER TABLE assist_grants ADD COLUMN IF NOT EXISTS agent_revision bigint NOT NULL DEFAULT 0;
ALTER TABLE assist_grants ADD COLUMN IF NOT EXISTS policy_revision bigint NOT NULL DEFAULT 0;
ALTER TABLE assist_tasks ADD COLUMN IF NOT EXISTS finding jsonb;
-- Owned by the panel; an untrusted report cannot specify a line id.
ALTER TABLE assist_tasks ADD COLUMN IF NOT EXISTS related_line text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS assist_recent ON assist_tasks(finished DESC) WHERE finding IS NOT NULL;

-- Revocation is durable. Temporarily re-enabling an operator, a device or
-- a model must not resurrect a previously permitted task.
CREATE OR REPLACE VIEW assist_allowed_staff AS
 SELECT s.id FROM staff s LEFT JOIN notification_duty n ON n.staff_id=s.id LEFT JOIN accounts a ON a.id=s.account_id
 WHERE s.enabled AND coalesce(n.seat_enabled,true)
 AND (s.role IN ('manager','support') OR 'support'=ANY(s.extra_roles))
 AND (s.role='manager' OR coalesce('diagnose'=ANY(n.capabilities),true))
 AND (a.id IS NULL OR NOT a.suspended AND a.closed_at=0);

CREATE OR REPLACE FUNCTION assist_stop_endpoint() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE target=OLD.target
 AND state IN ('pending','later','granted');
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_lost_endpoint AFTER DELETE ON assist_endpoints
 FOR EACH ROW EXECUTE FUNCTION assist_stop_endpoint();
CREATE OR REPLACE FUNCTION assist_revoke_device() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='sessions' THEN
  DELETE FROM assist_endpoints WHERE login=OLD.digest;
 ELSE
  DELETE FROM assist_endpoints WHERE login IN(SELECT digest FROM sessions WHERE device_id=OLD.id);
 END IF;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_logout AFTER UPDATE OF revoked ON sessions
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION assist_revoke_device();
CREATE OR REPLACE TRIGGER assist_device_revoked AFTER UPDATE OF revoked ON devices
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION assist_revoke_device();

CREATE OR REPLACE FUNCTION assist_revoke_seat() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE seat text;
BEGIN
 IF TG_TABLE_NAME='notification_duty' THEN seat:=NEW.staff_id; ELSE seat:=NEW.id; END IF;
 IF NOT EXISTS(SELECT FROM assist_allowed_staff WHERE id=seat) THEN
  UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE actor='staff' AND principal=seat AND state IN ('pending','later','granted');
 END IF;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_operator_updated AFTER UPDATE OF enabled,role,extra_roles,account_id ON staff
 FOR EACH ROW EXECUTE FUNCTION assist_revoke_seat();
CREATE OR REPLACE TRIGGER assist_seat_updated AFTER INSERT OR UPDATE OF capabilities,seat_enabled ON notification_duty
 FOR EACH ROW EXECUTE FUNCTION assist_revoke_seat();
CREATE OR REPLACE FUNCTION assist_revoke_agent() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE actor='ai' AND agent_id=OLD.id
 AND state IN ('pending','later','granted');
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_agent_changed AFTER UPDATE OF revision,enabled,business OR DELETE ON support_ai_agents
 FOR EACH ROW EXECUTE FUNCTION assist_revoke_agent();
CREATE OR REPLACE FUNCTION assist_revoke_policy() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_grants SET state='cancelled',changed_by='system' WHERE actor='ai' AND policy_revision<>NEW.revision
 AND state IN ('pending','later','granted');
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_desk_policy AFTER UPDATE OF revision ON desk_policy
 FOR EACH ROW WHEN (OLD.revision IS DISTINCT FROM NEW.revision) EXECUTE FUNCTION assist_revoke_policy();

CREATE OR REPLACE FUNCTION assist_revoke_account() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE assist_grants SET state='cancelled',changed_by='system'
 WHERE state IN ('pending','later','granted') AND
 (thread_id IN (SELECT id FROM support_threads WHERE account_id=NEW.id) OR
  actor='staff' AND principal IN (SELECT id FROM staff WHERE account_id=NEW.id));
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER assist_blocked_account AFTER UPDATE OF suspended,closed_at ON accounts
 FOR EACH ROW WHEN (NEW.suspended AND NOT OLD.suspended OR NEW.closed_at>0 AND OLD.closed_at=0)
 EXECUTE FUNCTION assist_revoke_account();

CREATE INDEX IF NOT EXISTS assist_open_login ON assist_grants(target) WHERE state IN ('pending','later','granted');
CREATE INDEX IF NOT EXISTS assist_unsettled ON assist_tasks(thread_id,lease_end,created) WHERE state IN ('queued','running');


-- Read-only visibility bounds for already expired data. Changing a policy
-- never purges records. Physical retention stays on the periodic sweep.
ALTER TABLE assist_policy ADD COLUMN IF NOT EXISTS log_visible_from bigint NOT NULL DEFAULT 0;
ALTER TABLE assist_policy ADD COLUMN IF NOT EXISTS report_visible_from bigint NOT NULL DEFAULT 0;
ALTER TABLE assist_policy ADD COLUMN IF NOT EXISTS audit_visible_from bigint NOT NULL DEFAULT 0;
