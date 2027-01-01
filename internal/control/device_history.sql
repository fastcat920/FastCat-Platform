-- One activity bitmap per local day and device, not a request or IP log.
-- Each bit represents an hour in UTC+8. The device's owner is immutable.
CREATE TABLE IF NOT EXISTS device_active_days (
 day bigint NOT NULL,
 device_id text NOT NULL REFERENCES devices ON DELETE CASCADE,
 platform text NOT NULL,
 hours integer NOT NULL CHECK (hours BETWEEN 1 AND 16777215),
 PRIMARY KEY(day,device_id,platform)
);
CREATE INDEX IF NOT EXISTS device_activity_owner ON device_active_days(device_id);
CREATE OR REPLACE FUNCTION remember_device_hour() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 local_hour bigint := (NEW.seen+28800)/3600;
 os text := NEW.platform;
BEGIN
 IF TG_OP='UPDATE' AND OLD.seen/3600=NEW.seen/3600 AND OLD.platform=NEW.platform THEN
  RETURN NEW;
 END IF;
 IF os='' THEN
  SELECT coalesce(nullif(platform,''),'unknown') INTO os FROM devices WHERE id=NEW.device_id;
 END IF;
 INSERT INTO device_active_days AS a(day,device_id,platform,hours)
 VALUES((local_hour/24)*86400-28800,NEW.device_id,os,1 << (local_hour%24)::int)
 ON CONFLICT(day,device_id,platform) DO UPDATE SET hours=a.hours|excluded.hours
 WHERE (a.hours & excluded.hours)=0;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER remember_device_hour AFTER INSERT OR UPDATE OF seen,platform ON device_profiles
 FOR EACH ROW EXECUTE FUNCTION remember_device_hour();

-- Only counts are kept for concurrent connections. The empty platform is an
-- independent cross-platform distinct count, never a sum of the other rows.
CREATE TABLE IF NOT EXISTS device_vpn_hours (
 bucket bigint NOT NULL,
 platform text NOT NULL,
 peak_users bigint NOT NULL, peak_devices bigint NOT NULL,
 samples integer NOT NULL, incomplete integer NOT NULL, last_minute bigint NOT NULL,
 PRIMARY KEY(bucket,platform)
);

-- Prior samples contain VPN counts only. Do not interpret a missing
-- foreground measurement as zero or rewrite old VPN peaks.
ALTER TABLE device_vpn_hours ADD COLUMN IF NOT EXISTS online_peak_users bigint NOT NULL DEFAULT 0;
ALTER TABLE device_vpn_hours ADD COLUMN IF NOT EXISTS online_peak_devices bigint NOT NULL DEFAULT 0;
ALTER TABLE device_vpn_hours ADD COLUMN IF NOT EXISTS online_samples integer NOT NULL DEFAULT 0;
