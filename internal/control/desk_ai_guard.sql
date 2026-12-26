-- An open, unassigned thread may move from AI to staff while a model is
-- running. Cancel its lease and begin the human timer only at takeover.
CREATE OR REPLACE FUNCTION desk_cancel_job() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.closed OR NEW.assigned IS DISTINCT FROM OLD.assigned THEN
  DELETE FROM desk_ai_jobs WHERE thread_id=NEW.id;
  IF OLD.ai_active AND NOT NEW.closed AND NEW.assigned IS NOT NULL THEN
   INSERT INTO notification_waiting(thread_id,first_seq,waiting_since,latest_seq)
   SELECT NEW.id,seq,NEW.moved_at,seq FROM support_messages
   WHERE thread_id=NEW.id AND round_no=NEW.round_no AND NOT from_staff AND seq>coalesce((
     SELECT max(seq) FROM support_messages WHERE thread_id=NEW.id AND round_no=NEW.round_no
      AND from_staff AND actor<>'desk/system'),0)
   ORDER BY seq DESC LIMIT 1 ON CONFLICT DO NOTHING;
   UPDATE support_rounds SET handoff='takeover' WHERE thread_id=NEW.id AND round_no=NEW.round_no AND handoff='';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER z_desk_cancel BEFORE UPDATE OF assigned,closed ON support_threads FOR EACH ROW EXECUTE FUNCTION desk_cancel_job();
