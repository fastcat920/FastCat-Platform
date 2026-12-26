-- Installed only in the offline destination by the migration command.
CREATE TABLE IF NOT EXISTS handovers(
 batch text PRIMARY KEY, digest text NOT NULL UNIQUE, captured bigint NOT NULL,
 waves integer NOT NULL, baseline jsonb NOT NULL, previous text NOT NULL DEFAULT '',
 created timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS handover_map(
 kind text NOT NULL, original text NOT NULL, current_id text NOT NULL, batch text NOT NULL REFERENCES handovers,
 PRIMARY KEY(kind,original)
);
CREATE INDEX IF NOT EXISTS handover_map_batch ON handover_map(batch,kind);
CREATE TABLE IF NOT EXISTS handover_members(
 account_id text PRIMARY KEY REFERENCES accounts, batch text NOT NULL REFERENCES handovers,
 wave integer NOT NULL CHECK(wave>0), old_id text NOT NULL UNIQUE, disabled boolean NOT NULL,
 old_period bigint NOT NULL, old_usage bigint NOT NULL, inventory jsonb NOT NULL,
 owner text NOT NULL DEFAULT 'held' CHECK(owner IN ('held','live','paused','returned','retired')),
 identity_hash text NOT NULL, baseline text NOT NULL, receipt text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS handover_cohort ON handover_members(batch,wave,account_id);
CREATE TABLE IF NOT EXISTS handover_events(
 seq bigserial PRIMARY KEY, batch text NOT NULL REFERENCES handovers, wave integer NOT NULL,
 operation text NOT NULL, digest text NOT NULL, previous text NOT NULL, seal text UNIQUE NOT NULL,
 created timestamptz NOT NULL DEFAULT clock_timestamp()
);
-- A maintenance window can overlap in-flight requests. Authentication alone
-- cannot stop a request which was authorized before a transfer. Check the
-- write under a row lock and fence the old and new copy independently.
CREATE OR REPLACE FUNCTION handover_guard() RETURNS trigger LANGUAGE plpgsql AS $body$
DECLARE
 r record;
 uid text;
 who text;
 prior text;
 inspect_new boolean := TG_OP='INSERT';
BEGIN
 -- Check both owners when changing a foreign key. Cleanup of expired
 -- sessions/challenges is intentionally allowed on a paused installation.
 LOOP
  IF inspect_new THEN r:=NEW; ELSE r:=OLD; END IF;
  IF TG_TABLE_NAME='accounts' THEN
    uid:=r.id;
  ELSIF TG_TABLE_NAME IN ('support_messages','support_tickets','support_permissions') THEN
    SELECT account_id INTO uid FROM support_threads WHERE id=r.thread_id;
  ELSIF TG_TABLE_NAME='support_images' THEN
    SELECT t.account_id INTO uid FROM support_messages h JOIN support_threads t ON t.id=h.thread_id WHERE h.file_id=r.id;
  ELSIF TG_TABLE_NAME='ticket_actions' THEN
    SELECT t.account_id INTO uid FROM support_tickets k JOIN support_threads t ON t.id=k.thread_id WHERE k.id=r.ticket;
  ELSIF TG_TABLE_NAME='refunds' THEN
    SELECT account_id INTO uid FROM orders WHERE id=r.order_id;
  ELSIF TG_TABLE_NAME='grants' THEN
    SELECT d.account_id INTO uid FROM sessions s JOIN devices d ON d.id=s.device_id WHERE s.digest=r.session_digest;
  ELSIF TG_TABLE_NAME='usage_batches' THEN
    SELECT d.account_id INTO uid FROM grants g JOIN sessions s ON s.digest=g.session_digest JOIN devices d ON d.id=s.device_id WHERE g.id=r.grant_id;
  ELSIF TG_TABLE_NAME='qr_sessions' THEN
    SELECT d.account_id INTO uid FROM sessions s JOIN devices d ON d.id=s.device_id WHERE s.digest=r.approver;
  ELSIF TG_TABLE_NAME='sessions' THEN
    SELECT account_id INTO uid FROM devices WHERE id=r.device_id;
  ELSIF TG_TABLE_NAME='gifts' THEN
    uid:=r.owner;
  ELSE
    uid:=r.account_id;
  END IF;
  IF uid IS NOT NULL AND uid IS DISTINCT FROM prior THEN
    SELECT owner INTO who FROM handover_members WHERE account_id=uid FOR SHARE;
    IF FOUND AND who NOT IN ('live','retired') THEN
      RAISE EXCEPTION 'inactive writer' USING ERRCODE='FC001';
    END IF;
    prior:=uid;
  END IF;
  EXIT WHEN inspect_new OR TG_OP<>'UPDATE';
  inspect_new:=true;
 END LOOP;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END $body$;
DO $guards$
DECLARE
 target text;
BEGIN
 FOREACH target IN ARRAY ARRAY['accounts','orders','withdrawals','coupons','gifts','money_ledger','account_actions',
    'devices','sessions','web_sessions','grants','usage_batches','support_messages','support_threads',
    'refunds','coupon_recipients','usage_carry','support_tickets','ticket_actions','support_images',
    'identity_challenges','support_permissions','qr_sessions']
 LOOP
  IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid=target::regclass AND tgname='handover_writer') THEN
   EXECUTE format('CREATE TRIGGER handover_writer BEFORE %s ON %I FOR EACH ROW EXECUTE FUNCTION handover_guard()',
       CASE WHEN target='accounts' THEN 'UPDATE' ELSE 'INSERT OR UPDATE' END, target);
  END IF;
  IF target NOT IN ('web_sessions','support_permissions','identity_challenges','qr_sessions')
     AND NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid=target::regclass AND tgname='handover_delete') THEN
   EXECUTE format('CREATE TRIGGER handover_delete BEFORE DELETE ON %I FOR EACH ROW EXECUTE FUNCTION handover_guard()',target);
  END IF;
 END LOOP;
END $guards$;
