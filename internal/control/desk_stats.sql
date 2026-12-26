-- Keep the score with its immutable closed round, including visitor
-- conversations that are subsequently linked to a member account.
ALTER TABLE support_rounds ADD COLUMN IF NOT EXISTS rating smallint NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5);
