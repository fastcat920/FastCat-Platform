CREATE TABLE IF NOT EXISTS support_threads (
 id text PRIMARY KEY, account_id text UNIQUE REFERENCES accounts, guest_digest text UNIQUE, guest_key bytea, guest_until bigint,
 assigned text REFERENCES staff, closed boolean NOT NULL DEFAULT false, member_seen bigint NOT NULL DEFAULT 0,
 staff_seen bigint NOT NULL DEFAULT 0, latest bigint NOT NULL DEFAULT 0,
 created timestamptz NOT NULL DEFAULT now(),
 CHECK((account_id IS NOT NULL AND guest_digest IS NULL AND guest_key IS NULL AND guest_until IS NULL) OR
       (account_id IS NULL AND guest_digest IS NOT NULL AND guest_key IS NOT NULL AND guest_until IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS help_queue ON support_threads(assigned,closed,latest DESC);
CREATE TABLE IF NOT EXISTS support_messages (
 seq bigserial PRIMARY KEY,thread_id text NOT NULL REFERENCES support_threads ON DELETE CASCADE,
 actor text NOT NULL, from_staff boolean NOT NULL, sender text NOT NULL, body text NOT NULL,
 op_key text NOT NULL, fingerprint text NOT NULL, created bigint NOT NULL, file_id text UNIQUE,
 UNIQUE(thread_id,actor,op_key)
);
CREATE INDEX IF NOT EXISTS messages_by_thread ON support_messages(thread_id,seq DESC);
CREATE TABLE IF NOT EXISTS support_images (
 id text PRIMARY KEY REFERENCES support_messages(file_id) ON DELETE CASCADE,
 mime text NOT NULL CHECK(mime IN ('image/jpeg','image/png')), bytes bytea NOT NULL CHECK(octet_length(bytes)<=524288)
);
CREATE TABLE IF NOT EXISTS support_permissions (
 thread_id text REFERENCES support_threads ON DELETE CASCADE, staff_id text NOT NULL REFERENCES staff,
 scope text NOT NULL CHECK(scope IN ('diagnose','refresh')), expires bigint NOT NULL, session_digest text NOT NULL,
 request_id text UNIQUE, PRIMARY KEY(thread_id,scope)
);
CREATE INDEX IF NOT EXISTS permissions_expiry ON support_permissions(expires);
CREATE TABLE IF NOT EXISTS notices (
 id text PRIMARY KEY, topic text NOT NULL, ref text NOT NULL, audience text NOT NULL, created bigint NOT NULL,
 state text NOT NULL DEFAULT 'queued', attempts integer NOT NULL DEFAULT 0, retry_at bigint NOT NULL DEFAULT 0,
 lease text, UNIQUE(topic,ref,audience)
);
CREATE INDEX IF NOT EXISTS notice_due ON notices(retry_at) WHERE state='queued';

CREATE TABLE IF NOT EXISTS support_tickets(
 seq bigserial PRIMARY KEY,id text UNIQUE NOT NULL,thread_id text NOT NULL REFERENCES support_threads,
 topic text NOT NULL, urgent boolean NOT NULL, opened bigint NOT NULL, opened_by text NOT NULL REFERENCES staff,
 resolved bigint, resolved_by text REFERENCES staff
);
CREATE UNIQUE INDEX IF NOT EXISTS ticket_outstanding ON support_tickets(thread_id) WHERE resolved IS NULL;
CREATE TABLE IF NOT EXISTS ticket_actions(
 actor text NOT NULL REFERENCES staff, op_key text NOT NULL, fingerprint text NOT NULL, ticket text NOT NULL REFERENCES support_tickets(id),
 PRIMARY KEY(actor,op_key)
);

-- Delivered only on commit, including changes made by the AI worker.
CREATE OR REPLACE FUNCTION fcp_chat_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
   PERFORM pg_notify('fcp_chat',coalesce('a:'||OLD.account_id,'g:'||OLD.id));
 ELSIF TG_OP='INSERT' OR OLD IS DISTINCT FROM NEW THEN
   PERFORM pg_notify('fcp_chat',coalesce('a:'||NEW.account_id,'g:'||NEW.id));
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS chat_changed ON support_threads;
CREATE TRIGGER chat_changed AFTER INSERT OR UPDATE OR DELETE ON support_threads
 FOR EACH ROW EXECUTE FUNCTION fcp_chat_changed();

-- Multiple messages may share a second and leave latest unchanged.
CREATE OR REPLACE FUNCTION fcp_chat_child_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_notify('fcp_chat',coalesce('a:'||account_id,'g:'||id))
 FROM support_threads WHERE id=coalesce(NEW.thread_id,OLD.thread_id);
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS chat_posted ON support_messages;
CREATE TRIGGER chat_posted AFTER INSERT ON support_messages
 FOR EACH ROW EXECUTE FUNCTION fcp_chat_child_changed();
DROP TRIGGER IF EXISTS chat_permission ON support_permissions;
CREATE TRIGGER chat_permission AFTER INSERT OR UPDATE OR DELETE ON support_permissions
 FOR EACH ROW EXECUTE FUNCTION fcp_chat_child_changed();

ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS desk_subject text NOT NULL DEFAULT '';
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS desk_priority smallint NOT NULL DEFAULT 1;
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS desk_progress text NOT NULL DEFAULT 'active';
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS desk_due bigint NOT NULL DEFAULT 0;
ALTER TABLE support_threads ADD COLUMN IF NOT EXISTS desk_revision bigint NOT NULL DEFAULT 1;

ALTER TABLE support_permissions ADD COLUMN IF NOT EXISTS refresh_ack bigint NOT NULL DEFAULT 0;

DO $$ BEGIN
IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='support_images'::regclass AND conname='chat_attachment_mime') THEN
ALTER TABLE support_images DROP CONSTRAINT IF EXISTS support_images_mime_check;
ALTER TABLE support_images ADD CONSTRAINT chat_attachment_mime CHECK(mime IN ('image/jpeg','image/png','text/plain'));
END IF; END $$;

-- Keep only a reference, never a second copy of the original message.
ALTER TABLE support_messages ADD COLUMN IF NOT EXISTS reply_to bigint;
