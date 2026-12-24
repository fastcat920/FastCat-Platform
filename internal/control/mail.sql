CREATE TABLE IF NOT EXISTS mail_channel(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL DEFAULT 0,
 enabled boolean NOT NULL DEFAULT false,
 settings jsonb NOT NULL DEFAULT '{}',
 secret bytea,
 tested_at bigint NOT NULL DEFAULT 0,
 test_ok boolean NOT NULL DEFAULT false
);
INSERT INTO mail_channel(singleton) VALUES(true) ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS mail_reminded(
 account_id text NOT NULL REFERENCES accounts ON DELETE CASCADE,
 kind text NOT NULL,
 cycle bigint NOT NULL,
 PRIMARY KEY(account_id,kind)
);
ALTER TABLE member_messages ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'manual';
CREATE OR REPLACE FUNCTION fastcat_coupon_mail() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT FROM notification_rules WHERE kind='marketing.coupon') AND EXISTS(SELECT FROM mail_channel WHERE enabled AND settings->>'coupon'='true')
 AND NEW.used IS NULL AND NEW.reserved IS NULL THEN
 INSERT INTO member_messages(id,account_id,subject,body,kind)
 SELECT 'coupon-'||NEW.id, NEW.account_id,'优惠券到账提醒',
 '您收到一张优惠券「'||coalesce(nullif(NEW.data->>'title',''),'优惠券')||'」，请在会员中心查看使用条件。','coupon'
 FROM accounts WHERE id=NEW.account_id AND NOT suspended AND closed_at=0
 ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS fastcat_mail_coupon ON coupons;
CREATE TRIGGER fastcat_mail_coupon AFTER INSERT ON coupons FOR EACH ROW EXECUTE FUNCTION fastcat_coupon_mail();
