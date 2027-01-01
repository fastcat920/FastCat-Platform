ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS channel text NOT NULL DEFAULT 'member';
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS ai_active boolean NOT NULL DEFAULT false;
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS human_only boolean NOT NULL DEFAULT false;
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS last_seat text NOT NULL DEFAULT '';
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS moved_at bigint NOT NULL DEFAULT 0;
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS round_no bigint NOT NULL DEFAULT 1;
ALTER TABLE support_messages ADD COLUMN IF NOT EXISTS round_no bigint NOT NULL DEFAULT 1;
ALTER TABLE support_messages ADD COLUMN IF NOT EXISTS desk_environment jsonb;
CREATE TABLE IF NOT EXISTS support_rounds (
 thread_id text REFERENCES support_threads ON DELETE CASCADE,
 round_no bigint NOT NULL, channel text NOT NULL, started bigint NOT NULL,
 first_human bigint NOT NULL DEFAULT 0, first_ai bigint NOT NULL DEFAULT 0,
 ended bigint NOT NULL DEFAULT 0, seat text NOT NULL DEFAULT '', handoff text NOT NULL DEFAULT '',
 PRIMARY KEY(thread_id,round_no)
);
CREATE INDEX IF NOT EXISTS desk_round_date ON support_rounds(started,thread_id);
CREATE INDEX IF NOT EXISTS chat_round_messages ON support_messages(thread_id,round_no,seq);
UPDATE support_threads SET channel='guest' WHERE account_id IS NULL AND channel<>'guest';
-- Legacy transcripts did not record close boundaries. Keep those messages
-- together. Do not fabricate historical response times or completed rounds.
CREATE OR REPLACE FUNCTION support_round_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.closed OR OLD.assigned IS DISTINCT FROM NEW.assigned THEN
   DELETE FROM support_permissions WHERE thread_id=NEW.id;
   IF NOT NEW.closed AND OLD.assigned IS NOT NULL THEN
     NEW.staff_seen:=least(NEW.staff_seen,coalesce((SELECT first_seq-1 FROM notification_waiting WHERE thread_id=NEW.id),NEW.staff_seen));
   END IF;
   NEW.last_seat:=coalesce(OLD.assigned,'');
   NEW.moved_at:=floor(extract(epoch FROM clock_timestamp()))::bigint;
   NEW.ai_active:=false;
   NEW.human_only:=true;
   IF NEW.assigned IS NOT NULL THEN
     UPDATE support_rounds SET seat=NEW.assigned WHERE thread_id=NEW.id AND round_no=NEW.round_no;
   END IF;
   IF NEW.closed THEN
     -- The API records replies and the database closes the round. Even a
     -- sub-second clock offset must not produce negative handling times.
     UPDATE support_rounds SET ended=greatest(NEW.moved_at,started,first_human,first_ai)
       WHERE thread_id=NEW.id AND round_no=NEW.round_no AND ended=0;
   END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER support_round_transfer BEFORE UPDATE OF assigned,closed ON support_threads
 FOR EACH ROW EXECUTE FUNCTION support_round_transition();

ALTER TABLE support_rounds ADD COLUMN IF NOT EXISTS desk_note text NOT NULL DEFAULT '';
