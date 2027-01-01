-- Legacy articles stay in place. For newly managed releases "published"
-- remains false for older binaries: they cannot enforce the new visibility rules.
CREATE SEQUENCE IF NOT EXISTS announcement_numbers;
ALTER TABLE articles
 ADD COLUMN IF NOT EXISTS ann_title_en text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS ann_body_en text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS ann_no bigint,
 ADD COLUMN IF NOT EXISTS ann_live boolean,
 ADD COLUMN IF NOT EXISTS ann_pinned boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS ann_ends bigint NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS ann_round bigint NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS ann_deleted boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS ann_policy jsonb;
CREATE UNIQUE INDEX IF NOT EXISTS ann_numbers ON articles(ann_no) WHERE ann_no IS NOT NULL;
CREATE INDEX IF NOT EXISTS ann_live_by_time ON articles(starts,ann_ends) WHERE kind='notice' AND NOT ann_deleted;
CREATE OR REPLACE FUNCTION ann_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.kind='notice' AND NEW.ann_no IS NULL THEN NEW.ann_no=nextval('announcement_numbers'); END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER ann_number BEFORE INSERT ON articles FOR EACH ROW EXECUTE FUNCTION ann_number();
DO $$
DECLARE legacy text;
BEGIN
 FOR legacy IN SELECT id FROM articles WHERE kind='notice' AND ann_no IS NULL ORDER BY updated,id LOOP
  UPDATE articles SET ann_no=nextval('announcement_numbers') WHERE id=legacy;
 END LOOP;
END $$;
-- On a rollback, the legacy editor cannot enforce audience restrictions.
-- Let it keep editing legacy content and creating records, but refuse updates
-- to managed publication fields unless the transaction uses the new writer.
CREATE OR REPLACE FUNCTION ann_protect_scope() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.ann_live IS NOT NULL AND current_setting('fastcat.announcement_editor',true) IS DISTINCT FROM 'active' THEN
  RETURN NULL;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER ann_protect_scope BEFORE UPDATE OF title,body,ann_title_en,ann_body_en,published,revision,audience,starts,locale ON articles
 FOR EACH ROW WHEN (OLD.ann_live IS NOT NULL) EXECUTE FUNCTION ann_protect_scope();
CREATE OR REPLACE VIEW announcement_list AS SELECT id,ann_no AS number,title,body,revision,locale,
 coalesce(ann_live,published) AS published,ann_pinned AS pinned,starts,ann_ends AS ends,updated,
 ann_round AS round,coalesce(ann_policy,jsonb_build_object('level','normal','site',audience<>'app',
 'member',audience<>'app','app',audience<>'web','platforms','[]'::jsonb)) AS policy
 FROM articles WHERE kind='notice' AND NOT ann_deleted AND private_owner='';
-- Keep the original view signature compatible with older releases.
CREATE OR REPLACE VIEW localized_announcements AS
 SELECT a.*, t.ann_title_en AS title_en, t.ann_body_en AS body_en
 FROM announcement_list a JOIN articles t USING(id);
