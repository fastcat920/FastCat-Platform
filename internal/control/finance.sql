CREATE TABLE IF NOT EXISTS coupon_batches (
 id text PRIMARY KEY, author text NOT NULL, title text NOT NULL, created bigint NOT NULL,
 approved_digest text NOT NULL, request_hash text NOT NULL,
 recipients integer NOT NULL CHECK (recipients > 0)
);
ALTER TABLE coupon_batches ADD COLUMN IF NOT EXISTS scope text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS coupon_recipients (
 batch_id text NOT NULL REFERENCES coupon_batches, account_id text NOT NULL REFERENCES accounts,
 coupon_id text NOT NULL UNIQUE REFERENCES coupons, PRIMARY KEY (batch_id,account_id)
);
CREATE TABLE IF NOT EXISTS refunds (
 reference text PRIMARY KEY, order_id text NOT NULL REFERENCES orders,
 amount bigint NOT NULL CHECK(amount>0), created bigint NOT NULL,
 state text NOT NULL CHECK(state IN ('review','debited','preserved','absorbed')),
 reviewer text, reason text, reviewed_at bigint
);
CREATE INDEX IF NOT EXISTS refunds_by_order ON refunds(order_id);
CREATE INDEX IF NOT EXISTS refunds_by_time ON refunds(created);
CREATE INDEX IF NOT EXISTS refunds_review ON refunds(state,created);
CREATE INDEX IF NOT EXISTS incoming_payments ON orders(paid) WHERE status='paid' AND payment_ref IS NOT NULL;
