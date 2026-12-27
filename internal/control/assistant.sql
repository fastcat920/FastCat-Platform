-- Support content is separate from public articles and private shortcuts.
CREATE TABLE IF NOT EXISTS support_ai_providers (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, protocol text NOT NULL CHECK(protocol IN ('openai','anthropic')),
 endpoint text NOT NULL, secret bytea NOT NULL, enabled boolean NOT NULL, revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS support_ai_models (
 id text PRIMARY KEY, provider text NOT NULL REFERENCES support_ai_providers, name text NOT NULL,
 model text NOT NULL, kind text NOT NULL CHECK(kind IN ('chat','embedding')),
 enabled boolean NOT NULL, is_default boolean NOT NULL, max_tokens integer NOT NULL,
 revision bigint NOT NULL DEFAULT 1, UNIQUE(provider,model), CHECK(NOT is_default OR enabled)
);
CREATE UNIQUE INDEX IF NOT EXISTS support_ai_default ON support_ai_models(kind) WHERE is_default;
CREATE TABLE IF NOT EXISTS support_ai_collections (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL,
 enabled boolean NOT NULL, revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS support_ai_agents (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, profession text NOT NULL, description text NOT NULL, instructions text NOT NULL,
 model text NOT NULL REFERENCES support_ai_models, fallback text REFERENCES support_ai_models,
 scope text NOT NULL CHECK(scope IN ('all','selected','none')), detail text NOT NULL, markdown boolean NOT NULL, datetime boolean NOT NULL,
 enabled boolean NOT NULL, revision bigint NOT NULL DEFAULT 1, CHECK(model<>fallback)
);
ALTER TABLE support_ai_agents ADD COLUMN IF NOT EXISTS business boolean NOT NULL DEFAULT false;
ALTER TABLE support_ai_agents ADD COLUMN IF NOT EXISTS autonomous boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS support_ai_bindings (
 agent text NOT NULL REFERENCES support_ai_agents ON DELETE CASCADE,
 collection text NOT NULL REFERENCES support_ai_collections, PRIMARY KEY(agent,collection)
);
CREATE TABLE IF NOT EXISTS support_ai_docs (
 id text PRIMARY KEY, collection text NOT NULL REFERENCES support_ai_collections, name text NOT NULL, body text NOT NULL,
 source text NOT NULL, enabled boolean NOT NULL, updated bigint NOT NULL, revision bigint NOT NULL DEFAULT 1
);
ALTER TABLE support_ai_docs ADD COLUMN IF NOT EXISTS imported bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS support_ai_docs_collection ON support_ai_docs(collection,updated DESC);
CREATE TABLE IF NOT EXISTS support_ai_chunks (
 document text NOT NULL REFERENCES support_ai_docs ON DELETE CASCADE, part integer NOT NULL, body text NOT NULL,
 PRIMARY KEY(document,part)
);
ALTER TABLE support_ai_collections ADD COLUMN IF NOT EXISTS mode text NOT NULL DEFAULT 'bm25' CHECK(mode IN ('bm25','hybrid','semantic'));
ALTER TABLE support_ai_collections ADD COLUMN IF NOT EXISTS auto_reply boolean NOT NULL DEFAULT false;
ALTER TABLE support_ai_collections ADD COLUMN IF NOT EXISTS embedding text REFERENCES support_ai_models;
CREATE TABLE IF NOT EXISTS support_ai_vectors (
 document text NOT NULL, part integer NOT NULL, model text NOT NULL REFERENCES support_ai_models ON DELETE CASCADE,
 model_revision bigint NOT NULL, provider_revision bigint NOT NULL, embedding real[] NOT NULL CHECK(cardinality(embedding) BETWEEN 1 AND 8192),
 PRIMARY KEY(document,part), FOREIGN KEY(document,part) REFERENCES support_ai_chunks(document,part) ON DELETE CASCADE
);
-- Usage survives catalogue edits and removals. Never log prompts, replies, credentials or visitor attributes.
CREATE TABLE IF NOT EXISTS support_ai_usage (
 seq bigserial PRIMARY KEY, provider text NOT NULL, model text NOT NULL, purpose text NOT NULL,
 success boolean NOT NULL, input_tokens integer NOT NULL, output_tokens integer NOT NULL, duration bigint NOT NULL, at bigint NOT NULL
);
-- Names remain a point-in-time record. Never relabel a past call after a model is renamed or deleted.
ALTER TABLE support_ai_usage ADD COLUMN IF NOT EXISTS provider_id text NOT NULL DEFAULT '';
ALTER TABLE support_ai_usage ADD COLUMN IF NOT EXISTS model_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS support_ai_usage_model ON support_ai_usage(model_id,seq DESC);
CREATE INDEX IF NOT EXISTS support_ai_usage_provider ON support_ai_usage(provider_id,seq DESC);

ALTER TABLE support_ai_models ADD COLUMN IF NOT EXISTS input_rate double precision NOT NULL DEFAULT 0;
ALTER TABLE support_ai_models ADD COLUMN IF NOT EXISTS output_rate double precision NOT NULL DEFAULT 0;
ALTER TABLE support_ai_models ADD COLUMN IF NOT EXISTS daily_budget double precision NOT NULL DEFAULT 0;
ALTER TABLE support_ai_usage ADD COLUMN IF NOT EXISTS reason text NOT NULL DEFAULT '';
ALTER TABLE support_ai_usage ADD COLUMN IF NOT EXISTS cost double precision NOT NULL DEFAULT 0;

ALTER TABLE support_ai_agents ADD COLUMN IF NOT EXISTS dialogue jsonb NOT NULL DEFAULT '{"turns":10,"minutes":30,"wait_ms":1500,"max_wait_ms":10000,"follow":true,"compact":true,"resume":false}';
