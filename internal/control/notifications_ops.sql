-- Separate observation state from delivery history. Only explicit healthy
-- samples resolve alarms. A retired resource is closed without a recovery.
CREATE TABLE IF NOT EXISTS notification_ops (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL DEFAULT 0,
 config jsonb NOT NULL DEFAULT '{}'
);
INSERT INTO notification_ops(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS notification_incidents (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 source text NOT NULL, kind text NOT NULL, subject text NOT NULL, name text NOT NULL,
 resource text NOT NULL, opened bigint NOT NULL, raised bigint NOT NULL DEFAULT 0,
 recovering bigint NOT NULL DEFAULT 0, closed bigint NOT NULL DEFAULT 0,
 recovered boolean NOT NULL DEFAULT false, observed bigint NOT NULL
);
ALTER TABLE notification_incidents ADD COLUMN IF NOT EXISTS acknowledged bigint NOT NULL DEFAULT 0;
ALTER TABLE notification_incidents ADD COLUMN IF NOT EXISTS staff_id text;
CREATE INDEX IF NOT EXISTS incidents_link ON notification_incidents(kind,resource,opened) WHERE raised>0;
CREATE INDEX IF NOT EXISTS event_by_reference ON notification_events(ref);
CREATE UNIQUE INDEX IF NOT EXISTS notification_incident_active ON notification_incidents(source,kind,subject) WHERE closed=0;

CREATE OR REPLACE FUNCTION notify_task_failure() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE label text;
BEGIN
 IF NEW.state='failed' AND (TG_OP='INSERT' OR OLD.state IS DISTINCT FROM NEW.state) THEN
  IF TG_TABLE_NAME='maintenance_tasks' THEN
   SELECT name INTO label FROM machines WHERE id=NEW.host_id;
  ELSE
   SELECT name INTO label FROM lines WHERE id=NEW.line_id;
   label:=coalesce(nullif(label,''),NEW.plan->'input'->>'name','节点部署');
  END IF;
  PERFORM notify_enqueue('ops.upgrade',TG_TABLE_NAME||'/'||NEW.id,'',
   jsonb_build_object('resource',NEW.id,'resource_name',coalesce(label,'服务器维护')));
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS notify_task_failure ON maintenance_tasks;
CREATE TRIGGER notify_task_failure AFTER INSERT OR UPDATE OF state ON maintenance_tasks FOR EACH ROW EXECUTE FUNCTION notify_task_failure();
DROP TRIGGER IF EXISTS notify_route_failure ON route_jobs;
CREATE TRIGGER notify_route_failure AFTER INSERT OR UPDATE OF state ON route_jobs FOR EACH ROW EXECUTE FUNCTION notify_task_failure();

