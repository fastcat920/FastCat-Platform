-- Private scheduler settings. The default never sends a new external campaign.
CREATE TABLE IF NOT EXISTS notification_automation(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL DEFAULT 0,
 offers boolean NOT NULL DEFAULT false,
 daily boolean NOT NULL DEFAULT true,
 minute int NOT NULL DEFAULT 540 CHECK(minute BETWEEN 0 AND 1439),
 utc_offset int NOT NULL DEFAULT 480 CHECK(utc_offset BETWEEN -720 AND 840),
 large_amount bigint NOT NULL DEFAULT 50000 CHECK(large_amount>=0),
 next_member text NOT NULL DEFAULT '',
 last_report text NOT NULL DEFAULT '', last_scan bigint NOT NULL DEFAULT 0
);
INSERT INTO notification_automation(singleton) VALUES(true) ON CONFLICT DO NOTHING;

-- A public surrogate is the only reference to a legacy benefit. In particular
-- never copy gift card digests, order secrets or invitation codes to messages.
ALTER TABLE notification_messages ADD COLUMN IF NOT EXISTS reward_id bigint;
CREATE UNIQUE INDEX IF NOT EXISTS notification_reward_read ON notification_messages(reward_id) WHERE reward_id IS NOT NULL;
CREATE OR REPLACE FUNCTION notice_reward_kind(topic text) RETURNS text IMMUTABLE LANGUAGE SQL AS $$
 SELECT CASE topic
  WHEN 'coupon' THEN 'marketing.coupon'
  WHEN 'coupon_ending' THEN 'marketing.expiry'
  WHEN 'promotion' THEN 'marketing.promotion'
  WHEN 'gift' THEN 'marketing.gift'
  WHEN 'reward' THEN 'marketing.referral'
  ELSE 'marketing.update' END
$$;
CREATE OR REPLACE FUNCTION notice_reward_target(topic text) RETURNS text IMMUTABLE LANGUAGE SQL AS $$
 SELECT CASE
  WHEN topic IN ('coupon','coupon_ending','coupon_void') THEN 'coupons'
  WHEN topic IN ('gift','gift_waiting') THEN 'gifts'
  WHEN topic IN ('reward','reward_pending','reward_refund') THEN 'invite'
  WHEN topic='promotion' THEN 'store' ELSE 'home' END
$$;
CREATE OR REPLACE FUNCTION notice_legacy_reward() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE fields jsonb;
BEGIN
 fields:=jsonb_build_object('reward_id',NEW.id::text,'topic',NEW.topic);
 CASE
 WHEN NEW.topic IN ('coupon','coupon_ending') THEN
   fields:=fields||jsonb_build_object('coupon_name',coalesce(nullif(NEW.body,''),'优惠券'),
     'expire_date',(SELECT to_char(to_timestamp((data->>'until')::bigint) AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD HH24:MI') FROM coupons WHERE id=NEW.reference AND account_id=NEW.account_id));
   IF NEW.topic='coupon' AND (EXISTS(SELECT FROM member_messages WHERE id='coupon-'||NEW.reference)
    OR (NOT EXISTS(SELECT FROM notification_rules WHERE kind='marketing.coupon') AND EXISTS(SELECT FROM mail_channel WHERE enabled AND settings->>'coupon'='true'))) THEN
     fields:=fields||'{"legacy_mail":"yes"}'::jsonb;
   END IF;
 WHEN NEW.topic='promotion' THEN
   fields:=fields||jsonb_build_object('campaign_name',NEW.title);
 ELSE
   fields:=fields||jsonb_build_object('subject',NEW.title,'detail',NEW.body);
 END CASE;
 PERFORM notify_enqueue(notice_reward_kind(NEW.topic),'reward/'||NEW.id,NEW.account_id,fields,NEW.created);
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER notify_reward AFTER INSERT ON marketing_events FOR EACH ROW EXECUTE FUNCTION notice_legacy_reward();

CREATE OR REPLACE FUNCTION notice_legacy_read() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE notification_messages SET read_at=NEW.read_at, received=CASE WHEN received=0 THEN NEW.read_at ELSE received END
 WHERE reward_id=NEW.id AND recipient=NEW.account_id AND read_at=0;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER notify_reward_read AFTER UPDATE OF read_at ON marketing_events
 FOR EACH ROW WHEN (NEW.read_at>0 AND OLD.read_at=0) EXECUTE FUNCTION notice_legacy_read();

CREATE OR REPLACE FUNCTION notice_finance() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE paid_amount numeric; limit_amount bigint;
BEGIN
 CASE TG_TABLE_NAME
 WHEN 'orders' THEN
  IF NEW.status='paid' AND OLD.status<>'paid' THEN
   SELECT large_amount INTO limit_amount FROM notification_automation WHERE singleton;
   paid_amount:=coalesce((NEW.quote->>'payable')::numeric,0);
   IF limit_amount>0 AND paid_amount>=limit_amount THEN
    PERFORM notify_enqueue('business.payment',NEW.id,'',jsonb_build_object('amount','¥'||round(paid_amount/100,2)::text,'resource',NEW.id));
   END IF;
  END IF;
 WHEN 'refunds' THEN
  PERFORM notify_enqueue('business.refund',NEW.reference,'',jsonb_build_object('amount','¥'||round(NEW.amount::numeric/100,2)::text,'resource',NEW.order_id));
 WHEN 'withdrawals' THEN
  IF NEW.status='requested' THEN
   PERFORM notify_enqueue('business.withdrawal',NEW.id,'',jsonb_build_object('resource',NEW.id));
  END IF;
 END CASE;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER notify_business_payment AFTER UPDATE OF status ON orders FOR EACH ROW EXECUTE FUNCTION notice_finance();
CREATE OR REPLACE TRIGGER notify_business_refund AFTER INSERT ON refunds FOR EACH ROW EXECUTE FUNCTION notice_finance();
CREATE OR REPLACE TRIGGER notify_business_withdrawal AFTER INSERT ON withdrawals FOR EACH ROW EXECUTE FUNCTION notice_finance();
CREATE INDEX IF NOT EXISTS notice_daily_receipts ON orders(paid) WHERE status='paid';

