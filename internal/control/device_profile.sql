
CREATE TABLE IF NOT EXISTS device_profiles(
 device_id text PRIMARY KEY REFERENCES devices ON DELETE CASCADE,
 session_digest text NOT NULL REFERENCES sessions ON DELETE CASCADE,
 os_version text NOT NULL DEFAULT '', platform text NOT NULL DEFAULT '',
 version text NOT NULL DEFAULT '', build bigint NOT NULL DEFAULT 0, seen bigint NOT NULL
);
ALTER TABLE device_profiles ADD COLUMN IF NOT EXISTS network jsonb;
ALTER TABLE device_profiles ADD COLUMN IF NOT EXISTS located_at bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS device_grants_by_expiry ON grants(session_digest,expires);
CREATE OR REPLACE FUNCTION forget_device_profile() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM device_profiles WHERE device_id=NEW.id;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER forget_revoked_profile AFTER UPDATE OF revoked ON devices
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION forget_device_profile();
CREATE INDEX IF NOT EXISTS devices_by_account ON devices(account_id,id) WHERE NOT revoked;
CREATE INDEX IF NOT EXISTS device_sessions_latest ON sessions(device_id,revoked,expires DESC);
-- Slots expire with their login even if the app was killed without logging out.
ALTER TABLE devices ADD COLUMN IF NOT EXISTS removed_at bigint NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS removed_by text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS foreground boolean NOT NULL DEFAULT false;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS presence_at bigint NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS presence_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS vpn_seen bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS device_owner_key ON devices(account_id,public_key);
CREATE OR REPLACE VIEW active_devices AS
 SELECT d.id,d.account_id FROM devices d WHERE NOT d.revoked AND EXISTS(
  SELECT FROM sessions s WHERE s.device_id=d.id AND NOT s.revoked AND s.expires>extract(epoch FROM now())
 );
-- Leave historical grants intact for late metering. Revoked sessions cannot
-- authorize another connection, or keep a previous authorization alive.
CREATE OR REPLACE FUNCTION expire_session_grants() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE grants SET expires=floor(extract(epoch FROM now()))::bigint
 WHERE session_digest=NEW.digest AND expires>extract(epoch FROM now());
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER expire_revoked_grants AFTER UPDATE OF revoked ON sessions
 FOR EACH ROW WHEN (NEW.revoked AND NOT OLD.revoked) EXECUTE FUNCTION expire_session_grants();
ALTER TABLE agent_status ADD COLUMN IF NOT EXISTS active_grants text[];
CREATE OR REPLACE VIEW device_vpn AS
 SELECT g.session_digest,
  CASE WHEN bool_or(coalesce(st.healthy AND st.applied=st.desired
      AND st.seen>now()-interval '60 seconds' AND g.id=ANY(st.active_grants),false)) THEN 'online'
   WHEN bool_or(st.active_grants IS NULL OR st.seen IS NULL OR NOT st.healthy OR st.applied<>st.desired
      OR st.seen<=now()-interval '60 seconds') THEN 'unknown'
   ELSE 'offline' END AS vpn_state,
  max(floor(extract(epoch FROM st.seen))::bigint) FILTER (WHERE st.healthy AND st.applied=st.desired
    AND st.seen>now()-interval '60 seconds' AND g.id=ANY(st.active_grants)) AS seen
 FROM grants g
 JOIN sessions s ON s.digest=g.session_digest AND NOT s.revoked AND s.expires>floor(extract(epoch FROM now()))::bigint
 JOIN devices d ON d.id=s.device_id AND NOT d.revoked
 JOIN accounts a ON a.id=d.account_id AND NOT a.suspended AND a.closed_at=0 AND a.period=g.period AND a.expires>floor(extract(epoch FROM now()))::bigint
 JOIN account_plans p ON p.account_id=a.id AND a.used<(p.quota+a.bonus_bytes)
 JOIN agents ag ON ag.id=g.agent_id AND ag.enabled AND ag.retired_at IS NULL
 JOIN lines l ON l.id=g.line_id AND l.enabled AND l.retired_at IS NULL AND l.agent_id=g.agent_id
 LEFT JOIN agent_status st ON st.agent_id=g.agent_id
 WHERE g.expires>floor(extract(epoch FROM now()))::bigint
 GROUP BY g.session_digest;
CREATE INDEX IF NOT EXISTS grants_active_window ON grants(expires,session_digest);
CREATE OR REPLACE VIEW device_summary AS
SELECT d.id,d.name,d.account_id,
 coalesce(nullif(p.platform,''),nullif(d.platform,''),a.platform,'') platform,
 greatest(d.last_seen,a.last_seen,p.seen) AS activity,
 CASE WHEN d.revoked OR s.digest IS NULL OR s.revoked THEN 'signed_out'
      WHEN s.expires<=extract(epoch FROM now()) THEN 'expired' ELSE 'active' END AS session_state,
 coalesce(nullif(p.version,''),a.version,'') AS version,coalesce(nullif(p.build,0),a.build,0) AS build,
 coalesce(p.os_version,'') AS os_version,
 coalesce(p.network->>'label','') AS location,coalesce(p.network->>'label_en','') AS location_en,
 coalesce(p.network->>'isp','') AS isp,coalesce(p.network->>'isp_en','') AS isp_en,
 coalesce(p.located_at,0) AS located_at,coalesce(p.network->>'country','') AS country,
 coalesce(p.network->>'region','') AS region,coalesce(p.network->>'city','') AS city,
 coalesce(v.vpn_state,'offline') AS vpn_state,
 CASE WHEN NOT live.valid THEN 'removed'
      -- FCBoard strict policy sends a heartbeat every 120–300 seconds.
      WHEN v.vpn_state='online' OR (s.foreground AND s.presence_at>extract(epoch FROM now())-
        CASE WHEN s.digest LIKE 'fc-dg:%' THEN 360 ELSE 120 END) THEN 'online'
      ELSE 'offline' END AS device_state,
 CASE WHEN live.valid THEN 0
      WHEN d.removed_at>0 THEN d.removed_at
      WHEN NOT d.revoked AND NOT s.revoked AND s.expires>0 THEN s.expires
      ELSE d.last_seen END AS removed_at,
 greatest(0,s.presence_at,s.vpn_seen,v.seen) AS last_online,
 CASE WHEN live.valid THEN s.expires ELSE 0 END AS session_until,
 CASE WHEN live.valid THEN '' WHEN d.removed_by<>'' THEN d.removed_by
      WHEN NOT d.revoked AND NOT s.revoked THEN 'expired' ELSE '' END AS removed_by
FROM devices d LEFT JOIN LATERAL (
 SELECT digest,revoked,expires,foreground,presence_at,vpn_seen FROM sessions WHERE device_id=d.id
 ORDER BY revoked,expires DESC LIMIT 1
) s ON true
CROSS JOIN LATERAL (SELECT NOT d.revoked AND s.digest IS NOT NULL AND NOT s.revoked
 AND s.expires>extract(epoch FROM now()) AS valid) live
LEFT JOIN device_vpn v ON v.session_digest=s.digest
LEFT JOIN device_profiles p ON live.valid AND p.device_id=d.id AND p.session_digest=s.digest
LEFT JOIN announcement_devices a ON live.valid AND a.device_id=d.id AND a.session_digest=s.digest;

-- Share one rolling history boundary across member, operator and statistics
-- views. Expiration changes availability without a cleanup job.
CREATE OR REPLACE VIEW device_roster AS
 SELECT * FROM device_summary
 WHERE device_state<>'removed' OR removed_at>extract(epoch FROM now()-interval '90 days');
