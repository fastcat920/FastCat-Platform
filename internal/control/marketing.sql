ALTER TABLE accounts ADD COLUMN IF NOT EXISTS bonus_bytes bigint NOT NULL DEFAULT 0 CHECK(bonus_bytes>=0);
CREATE TABLE IF NOT EXISTS benefit_grants (
 id bigserial PRIMARY KEY, account_id text NOT NULL REFERENCES accounts,
 source text NOT NULL, reference text NOT NULL, benefit jsonb NOT NULL,
 created bigint NOT NULL, applied bigint, previous_until bigint, resulting_until bigint,
 UNIQUE(account_id,source,reference)
);
CREATE INDEX IF NOT EXISTS benefit_pending ON benefit_grants(account_id,id) WHERE applied IS NULL;
CREATE TABLE IF NOT EXISTS marketing_events(
 id bigserial PRIMARY KEY, account_id text NOT NULL REFERENCES accounts,
 topic text NOT NULL, reference text NOT NULL, title text NOT NULL, body text NOT NULL,
 created bigint NOT NULL, UNIQUE(account_id,topic,reference)
);
CREATE INDEX IF NOT EXISTS marketing_inbox ON marketing_events(account_id,id DESC);

CREATE TABLE IF NOT EXISTS coupon_templates(
 id bigserial PRIMARY KEY,revision bigint NOT NULL DEFAULT 1,
 config jsonb NOT NULL, enabled_at bigint NOT NULL,
 issued integer NOT NULL DEFAULT 0 CHECK(issued>=0)
);
CREATE UNIQUE INDEX IF NOT EXISTS coupon_claim_code ON coupon_templates((config->>'code')) WHERE config->>'code'<>'';
ALTER TABLE coupons ADD COLUMN IF NOT EXISTS template_id bigint REFERENCES coupon_templates;
ALTER TABLE coupons ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT '';
ALTER TABLE coupons ADD COLUMN IF NOT EXISTS event_key text NOT NULL DEFAULT '';
ALTER TABLE coupons ADD COLUMN IF NOT EXISTS awarded_at bigint NOT NULL DEFAULT 0;
ALTER TABLE coupons ADD COLUMN IF NOT EXISTS voided_at bigint NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS coupon_event ON coupons(template_id,account_id,event_key) WHERE template_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS coupon_expiry_watch ON accounts(expires,id) WHERE NOT suspended AND closed_at=0 AND expires>0;

CREATE TABLE IF NOT EXISTS promotions(
 id bigserial PRIMARY KEY,revision bigint NOT NULL DEFAULT 1,config jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS promotion_participation ON orders(((quote->>'promotion_id')::bigint),account_id)
 WHERE quote ? 'promotion_id' AND status IN ('pending','paid');

CREATE TABLE IF NOT EXISTS gift_batches(
 id bigserial PRIMARY KEY,revision bigint NOT NULL DEFAULT 1, name text NOT NULL,
 prefix text NOT NULL,offer jsonb NOT NULL,expires bigint NOT NULL,enabled boolean NOT NULL DEFAULT true,
 voided boolean NOT NULL DEFAULT false,created bigint NOT NULL,author text NOT NULL
);
CREATE TABLE IF NOT EXISTS gift_batch_cards(
 id bigserial PRIMARY KEY,batch_id bigint NOT NULL REFERENCES gift_batches,
 hash text NOT NULL UNIQUE,suffix text NOT NULL,sealed bytea,owner text REFERENCES accounts,
 redeemed_at bigint NOT NULL DEFAULT 0,activated_at bigint NOT NULL DEFAULT 0,
 voided_at bigint NOT NULL DEFAULT 0,
 CHECK ((owner IS NULL AND voided_at=0) = (sealed IS NOT NULL)),
 CHECK (owner IS NULL OR voided_at=0)
);
CREATE INDEX IF NOT EXISTS cards_by_batch ON gift_batch_cards(batch_id,id);
CREATE INDEX IF NOT EXISTS cards_redeemed ON gift_batch_cards(owner,redeemed_at DESC) WHERE owner IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS cards_deferred ON gift_batch_cards(owner) WHERE owner IS NOT NULL AND activated_at=0;
CREATE TABLE IF NOT EXISTS gift_batch_ops(
 actor text NOT NULL,op_key text NOT NULL,request_hash text NOT NULL,batch_id bigint NOT NULL REFERENCES gift_batches,
 PRIMARY KEY(actor,op_key)
);

ALTER TABLE accounts ADD COLUMN IF NOT EXISTS promoter_disabled boolean NOT NULL DEFAULT false;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS promoter_revision bigint NOT NULL DEFAULT 1;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS commission_debt bigint NOT NULL DEFAULT 0 CHECK(commission_debt>=0);
ALTER TABLE referral_policy ADD COLUMN IF NOT EXISTS options jsonb NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS referral_rewards(
 order_id text PRIMARY KEY REFERENCES orders, payee text NOT NULL REFERENCES accounts, buyer text NOT NULL REFERENCES accounts,
 basis bigint NOT NULL CHECK(basis>0),bp integer NOT NULL CHECK(bp BETWEEN 0 AND 10000),
 original bigint NOT NULL CHECK(original>=0),net bigint NOT NULL CHECK(net BETWEEN 0 AND original),
 created bigint NOT NULL, due bigint NOT NULL,settled bigint NOT NULL DEFAULT 0,
 sponsor_bonus jsonb NOT NULL DEFAULT '{}',buyer_bonus jsonb NOT NULL DEFAULT '{}',
 historical_refunds bigint NOT NULL DEFAULT 0,
 cancelled boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS rewards_by_promoter ON referral_rewards(payee,created DESC);
CREATE INDEX IF NOT EXISTS rewards_by_buyer ON referral_rewards(buyer);
CREATE INDEX IF NOT EXISTS pending_rewards ON referral_rewards(due) WHERE settled=0 AND NOT cancelled;
CREATE TABLE IF NOT EXISTS referral_corrections(
 event text NOT NULL,reference text NOT NULL,payee text NOT NULL REFERENCES accounts,
 order_id text REFERENCES orders,delta bigint NOT NULL,debt_change bigint NOT NULL,created bigint NOT NULL,
 PRIMARY KEY(event,reference,payee)
);
-- Import only existing settled commissions. No historical payment is repeated.
INSERT INTO referral_rewards(order_id,payee,buyer,basis,bp,original,net,created,due,settled,historical_refunds)
 SELECT o.id,m.account_id,o.account_id,
 greatest(1,coalesce(o.commission_base,(o.quote->>'final')::bigint,m.delta)),coalesce(o.commission_bp,0),
 m.delta,m.delta,m.created,m.created,greatest(1,m.created),coalesce((SELECT sum(amount) FROM refunds r WHERE r.order_id=o.id),0)
 FROM money_ledger m JOIN orders o ON o.id=m.reference
 WHERE m.event='referral' AND m.pocket='commission' AND m.delta>0
 AND NOT EXISTS(SELECT FROM referral_rewards p WHERE p.order_id=o.id)
 ON CONFLICT DO NOTHING;

ALTER TABLE marketing_events ADD COLUMN IF NOT EXISTS read_at bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS marketing_unread ON marketing_events(account_id) WHERE read_at=0;
