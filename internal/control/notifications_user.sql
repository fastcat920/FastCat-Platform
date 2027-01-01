ALTER TABLE notification_bindings ADD COLUMN IF NOT EXISTS identity_id bigint NOT NULL DEFAULT 0;
-- User actions are emitted only on new transitions, never on historical reads.
CREATE TABLE IF NOT EXISTS notification_service_bot(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 identity_id bigint NOT NULL DEFAULT 0, bot bigint NOT NULL DEFAULT 0, username text NOT NULL DEFAULT '', revision bigint NOT NULL DEFAULT 0,
 cursor_id bigint NOT NULL DEFAULT 0, next_poll bigint NOT NULL DEFAULT 0,
 last_ok bigint NOT NULL DEFAULT 0, issue text NOT NULL DEFAULT ''
);
INSERT INTO notification_service_bot(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS notification_link_tokens(
 digest text PRIMARY KEY, account_id text UNIQUE NOT NULL, bot bigint NOT NULL,
 expires bigint NOT NULL, session_digest text NOT NULL
);
CREATE OR REPLACE FUNCTION fastcat_device_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' AND NOT NEW.revoked THEN
  PERFORM notify_enqueue('account.device',NEW.id,NEW.account_id,jsonb_build_object('resource',NEW.id));
 ELSIF TG_OP='UPDATE' AND NEW.revoked AND NOT OLD.revoked THEN
  PERFORM notify_enqueue('account.revoked',NEW.id,NEW.account_id,jsonb_build_object('resource',NEW.id));
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_device_notice AFTER INSERT OR UPDATE OF revoked ON devices FOR EACH ROW EXECUTE FUNCTION fastcat_device_notice();

CREATE OR REPLACE FUNCTION notice_data_size(bytes bigint) RETURNS text LANGUAGE SQL IMMUTABLE AS $$
 SELECT CASE WHEN bytes>=1073741824 THEN round(bytes::numeric/1073741824,2)::text||' GB'
 WHEN bytes>=1048576 THEN round(bytes::numeric/1048576,2)::text||' MB'
 WHEN bytes>=1024 THEN round(bytes::numeric/1024,2)::text||' KB' ELSE greatest(bytes,0)::text||' B' END
$$;
CREATE OR REPLACE FUNCTION fastcat_account_notice() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE display_name text; remaining bigint;
BEGIN
 IF NEW.email IS DISTINCT FROM OLD.email OR NEW.secret IS DISTINCT FROM OLD.secret OR NEW.closed_at>0 OR NEW.suspended THEN
  DELETE FROM notification_link_tokens WHERE account_id=NEW.id;
 END IF;
 IF NEW.closed_at>0 THEN
  DELETE FROM notification_bindings WHERE account_id=NEW.id;
  RETURN NEW;
 END IF;
 IF NEW.email IS DISTINCT FROM OLD.email OR NEW.secret IS DISTINCT FROM OLD.secret THEN
  PERFORM notify_enqueue('account.security',txid_current()::text,NEW.id,'{}');
 END IF;
 IF NEW.plan_id IS DISTINCT FROM OLD.plan_id AND NEW.expires>0 THEN
  SELECT name INTO display_name FROM plans WHERE id=NEW.plan_id;
  PERFORM notify_enqueue('plan.changed',txid_current()::text,NEW.id,jsonb_build_object(
   'purchase_tx',txid_current()::text,'plan_name',display_name,'expire_date',to_char(to_timestamp(NEW.expires) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI')));
 ELSIF NEW.period>OLD.period AND NEW.used=0 AND NEW.expires>0 THEN
  SELECT coalesce(NEW.custom_quota,NEW.held_quota,quota)+NEW.bonus_bytes INTO remaining FROM plans WHERE id=NEW.plan_id;
  PERFORM notify_enqueue('traffic.reset',NEW.period::text,NEW.id,jsonb_build_object('purchase_tx',txid_current()::text,'remaining_traffic',notice_data_size(remaining),'period',NEW.period::text));
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_account_notice AFTER UPDATE OF secret,email,period,plan_id,suspended,closed_at ON accounts FOR EACH ROW EXECUTE FUNCTION fastcat_account_notice();
CREATE OR REPLACE FUNCTION fastcat_rights_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.account_id IS NOT NULL AND OLD.account_id IS NOT NULL AND (NEW.enabled,NEW.role,NEW.employee) IS DISTINCT FROM (OLD.enabled,OLD.role,OLD.employee) THEN
  PERFORM notify_enqueue('account.rights',txid_current()::text,NEW.account_id,'{}');
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_rights_notice AFTER UPDATE OF enabled,role,employee ON staff FOR EACH ROW EXECUTE FUNCTION fastcat_rights_notice();
CREATE OR REPLACE FUNCTION fastcat_payment_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.status='paid' AND OLD.status<>'paid' THEN
  PERFORM notify_enqueue('order.paid',NEW.id,NEW.account_id,jsonb_build_object(
   'purchase_tx',txid_current()::text,'order_no',coalesce(NEW.order_no,NEW.id),'resource',NEW.id,
   'amount','¥'||round(coalesce((NEW.quote->>'final')::numeric,0)/100,2)::text));
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_payment_notice AFTER UPDATE OF status ON orders FOR EACH ROW EXECUTE FUNCTION fastcat_payment_notice();
CREATE OR REPLACE FUNCTION fastcat_refund_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM notify_enqueue('order.refund',NEW.reference,o.account_id,jsonb_build_object(
   'order_no',coalesce(o.order_no,o.id),'resource',o.id,'amount','¥'||round(NEW.amount::numeric/100,2)::text)) FROM orders o WHERE o.id=NEW.order_id;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER fastcat_refund_notice AFTER INSERT ON refunds FOR EACH ROW EXECUTE FUNCTION fastcat_refund_notice();


CREATE INDEX IF NOT EXISTS notification_order_tx ON notification_events(target,(fields->>'purchase_tx')) WHERE kind='order.paid';
