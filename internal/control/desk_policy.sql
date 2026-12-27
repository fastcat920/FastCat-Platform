-- One policy shared by the chat desk, the dispatcher and the notification worker.
CREATE TABLE IF NOT EXISTS desk_policy (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL DEFAULT 0 CHECK(revision>=0),
 config jsonb NOT NULL CHECK(jsonb_typeof(config)='object')
);
INSERT INTO desk_policy(config) VALUES ('{
 "mode":"manual","channels":{},"start":540,"end":1080,
 "autoAssign":true,"offlineSeconds":30,"firstResponseSeconds":180,"escalationSeconds":600,
 "welcome":"","queue":"","agentId":"","aiTimeoutSeconds":20,"maxRounds":20
}') ON CONFLICT DO NOTHING;
