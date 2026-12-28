-- A browser tab and a Desk scene report independently. Ending a conversation
-- or losing focus on one device must not mark the entire seat offline.
CREATE TABLE IF NOT EXISTS notification_desk_presence (
 session_digest text NOT NULL REFERENCES staff_sessions(digest) ON DELETE CASCADE,
 view_id text NOT NULL, sequence_no bigint NOT NULL, visible boolean NOT NULL,
 until_at bigint NOT NULL, PRIMARY KEY(session_digest,view_id)
);
CREATE INDEX IF NOT EXISTS notification_desk_expiry ON notification_desk_presence(until_at);

CREATE OR REPLACE FUNCTION notification_foreground(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM staff_sessions x JOIN notification_desk_presence v ON v.session_digest=x.digest
 WHERE x.staff_id=who AND x.expires>ts AND v.visible AND v.until_at>ts)
$$;

CREATE OR REPLACE FUNCTION notification_pushable(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM push_devices p JOIN staff_sessions x ON x.digest=p.session_digest
 WHERE x.staff_id=who AND x.expires>ts AND p.enabled AND p.owner=who
 AND p.channel='staff_apns' AND p.last_seen>ts-2592000)
$$;

CREATE OR REPLACE FUNCTION notification_desk_eligible(who text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM staff s JOIN accounts a ON a.id=s.account_id LEFT JOIN notification_duty d ON s.id=d.staff_id
 WHERE s.id=who AND s.enabled AND NOT a.suspended AND a.closed_at=0
 AND (s.role='manager' OR (s.employee AND s.role='support')) AND coalesce(d.seat_enabled,true))
$$;

CREATE OR REPLACE FUNCTION notification_on_duty(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT notification_desk_eligible(who) AND CASE coalesce(d.mode,'auto')
 WHEN 'busy' THEN false WHEN 'off' THEN false WHEN 'on' THEN true
 WHEN 'schedule' THEN CASE WHEN d.start_min<d.end_min THEN t.minute>=d.start_min AND t.minute<d.end_min
 ELSE t.minute>=d.start_min OR t.minute<d.end_min END
 ELSE notification_foreground(who,ts) END
 FROM (SELECT ((ts+28800)%86400)/60 AS minute) t LEFT JOIN notification_duty d ON d.staff_id=who
$$;

-- Busy seats retain the normal response window on existing chats only.
CREATE OR REPLACE FUNCTION notification_servicing(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT notification_on_duty(who,ts) OR (notification_desk_eligible(who)
 AND EXISTS(SELECT FROM notification_duty WHERE staff_id=who AND mode='busy'))
$$;

-- Auto mode still receives APNs in the background, but an enabled token
-- alone cannot enter the assignment pool or suppress the offline escalation.
CREATE OR REPLACE FUNCTION notification_desk_receiving(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT notification_servicing(who,ts) OR (
   NOT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=who AND d.mode<>'auto')
   AND notification_desk_eligible(who) AND notification_pushable(who,ts))
$$;

CREATE OR REPLACE FUNCTION notification_available(who text,ts bigint) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM notification_duty d WHERE d.staff_id=who AND d.auto_assign
 AND notification_on_duty(who,ts) AND (SELECT count(*) FROM support_threads t
 WHERE t.assigned=who AND NOT t.closed AND ((t.account_id IS NULL AND t.guest_until>ts)
 OR EXISTS(SELECT FROM accounts a WHERE a.id=t.account_id AND NOT a.suspended AND a.closed_at=0)))<least(d.capacity,d.max_capacity))
$$;
