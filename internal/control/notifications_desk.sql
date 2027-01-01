CREATE TABLE IF NOT EXISTS notification_duty (
 staff_id text PRIMARY KEY REFERENCES staff ON DELETE CASCADE, mode text NOT NULL DEFAULT 'auto',
 start_min integer NOT NULL DEFAULT 540,end_min integer NOT NULL DEFAULT 1080,
 auto_assign boolean NOT NULL DEFAULT false, capacity integer NOT NULL DEFAULT 5,
 last_assigned bigint NOT NULL DEFAULT 0, revision bigint NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS notification_waiting (
 thread_id text PRIMARY KEY REFERENCES support_threads ON DELETE CASCADE, first_seq bigint NOT NULL,
 waiting_since bigint NOT NULL, latest_seq bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS notification_wait_order ON notification_waiting(waiting_since,thread_id);
CREATE TABLE IF NOT EXISTS notification_presence (
 session_digest text PRIMARY KEY,thread_id text NOT NULL REFERENCES support_threads ON DELETE CASCADE,
 recipient text NOT NULL, until_at bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS notification_view ON notification_presence(thread_id,recipient,until_at);
CREATE OR REPLACE FUNCTION notification_on_duty(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM staff s JOIN accounts a ON a.id=s.account_id LEFT JOIN notification_duty d ON s.id=d.staff_id
 CROSS JOIN LATERAL (SELECT ((ts+28800)%86400)/60 AS minute) t
 WHERE s.id=who AND s.enabled AND NOT a.suspended AND a.closed_at=0 AND (s.role='manager' OR (s.employee AND s.role='support'))
 AND CASE coalesce(d.mode,'auto')
 WHEN 'off' THEN false WHEN 'on' THEN true
 WHEN 'schedule' THEN CASE WHEN d.start_min<d.end_min THEN t.minute>=d.start_min AND t.minute<d.end_min ELSE t.minute>=d.start_min OR t.minute<d.end_min END
 ELSE s.desk_seen>ts-90 OR EXISTS(SELECT FROM push_devices p JOIN staff_sessions x ON x.digest=p.session_digest WHERE x.staff_id=s.id AND x.expires>ts AND p.enabled AND p.owner=s.id AND p.channel='staff_apns' AND p.last_seen>ts-2592000)
 END)
$$;
CREATE OR REPLACE FUNCTION notification_viewing(who text,thread text,ts bigint,for_staff boolean) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM notification_presence v WHERE v.recipient=who AND v.thread_id=thread AND v.until_at>ts AND (
 (NOT for_staff AND EXISTS(SELECT FROM sessions x JOIN devices d ON d.id=x.device_id WHERE x.digest=v.session_digest AND NOT x.revoked AND NOT d.revoked AND x.expires>ts AND d.account_id=who))
 OR (for_staff AND EXISTS(SELECT FROM staff_sessions x JOIN staff s ON x.staff_id=s.id WHERE x.digest=v.session_digest AND x.expires>ts AND s.account_id=who AND s.enabled))
 OR (NOT for_staff AND EXISTS(SELECT FROM web_sessions w WHERE w.account_id=who AND w.digest=v.session_digest AND w.expires>ts))
 OR (NOT for_staff AND EXISTS(SELECT FROM support_threads t WHERE t.id=thread AND t.guest_digest=v.session_digest AND t.guest_until>ts AND who='guest/'||thread))))
 OR EXISTS(SELECT FROM push_devices p LEFT JOIN staff s ON s.id=p.owner WHERE p.enabled AND p.active_thread=thread AND p.visible_until>ts
 AND ((for_staff AND p.channel='staff_apns' AND s.account_id=who AND EXISTS(SELECT FROM staff_sessions x WHERE x.digest=p.session_digest AND x.staff_id=s.id AND x.expires>ts))
 OR (NOT for_staff AND p.channel<>'staff_apns' AND EXISTS(SELECT FROM support_threads t WHERE t.id=thread AND (t.account_id=who OR (t.guest_digest=p.session_digest AND who='guest/'||thread))
 AND (t.id=p.owner OR p.owner=who)))))
$$;

-- During rolling updates an older process only supplies an account. For a
-- dual-role account the most recent sender determines the opposite receiver.
CREATE OR REPLACE FUNCTION notification_viewing(who text,thread text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT notification_viewing(who,thread,ts,CASE
   WHEN who='guest/'||thread THEN false
   WHEN NOT EXISTS(SELECT FROM support_threads t WHERE t.id=thread AND t.account_id=who) THEN true
   WHEN NOT EXISTS(SELECT FROM staff s WHERE s.account_id=who AND s.enabled) THEN false
   ELSE coalesce((SELECT NOT m.from_staff FROM support_messages m
                  WHERE m.thread_id=thread ORDER BY m.seq DESC LIMIT 1),false)
 END)
$$;
CREATE OR REPLACE FUNCTION fastcat_conversation_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE actor_id text; latest_msg bigint;
BEGIN
 IF NEW.closed OR NEW.assigned IS DISTINCT FROM OLD.assigned THEN
  UPDATE notification_messages SET visible=false WHERE resource=NEW.id AND audience='support' AND visible;
  DELETE FROM notification_presence WHERE thread_id=NEW.id AND recipient IN(SELECT account_id FROM staff WHERE id=OLD.assigned);
 END IF;
 IF NEW.closed THEN
  DELETE FROM notification_waiting WHERE thread_id=NEW.id;
  RETURN NEW;
 END IF;
 IF NEW.assigned IS DISTINCT FROM OLD.assigned THEN
  SELECT latest_seq INTO latest_msg FROM notification_waiting WHERE thread_id=NEW.id;
  IF latest_msg IS NOT NULL THEN
   IF NEW.assigned IS NULL THEN
    PERFORM notify_enqueue('desk.new',NEW.id||'/'||txid_current(),'',
     jsonb_build_object('seq',latest_msg::text,'resource',NEW.id));
   ELSE
    SELECT account_id INTO actor_id FROM staff WHERE id=NEW.assigned;
    IF actor_id IS NOT NULL THEN
     PERFORM notify_enqueue('desk.assignment',NEW.id||'/'||txid_current(),actor_id,jsonb_build_object('seq',latest_msg::text,'resource',NEW.id));
    END IF;
   END IF;
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_conversation_changed AFTER UPDATE OF assigned,closed ON support_threads FOR EACH ROW EXECUTE FUNCTION fastcat_conversation_changed();
CREATE INDEX IF NOT EXISTS notification_by_conversation ON notification_messages(resource,recipient) WHERE visible AND resource<>'';
