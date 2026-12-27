-- Customer-confirmed associations are independent of provider IP changes.
-- machine_id may be a reserved enrollment before the first heartbeat.
CREATE TABLE IF NOT EXISTS cloud_instances (
 id text PRIMARY KEY,provider text NOT NULL,account_id bigint NOT NULL,account_name text NOT NULL,
 region text NOT NULL,project text NOT NULL,instance text NOT NULL,name text NOT NULL,address text NOT NULL,
 checked bigint NOT NULL,machine_id text UNIQUE,revision bigint NOT NULL DEFAULT 1,
 UNIQUE(account_id,region,project,instance)
);
ALTER TABLE cloud_instances ADD COLUMN IF NOT EXISTS inventory_page integer NOT NULL DEFAULT 1;
CREATE INDEX IF NOT EXISTS recent_cloud_inventory ON cloud_instances(checked DESC);
CREATE TABLE IF NOT EXISTS cloud_create_receipts (
 operation_key text PRIMARY KEY, request_id text NOT NULL, account_id bigint NOT NULL,region text NOT NULL,
 status text NOT NULL CHECK(status IN ('submitted','confirmed','verify')), result jsonb,created bigint NOT NULL
);
ALTER TABLE cloud_create_receipts ADD COLUMN IF NOT EXISTS payload_tag bytea;

-- A machine controls a set of independently certified, metered service identities.
CREATE TABLE IF NOT EXISTS machines (
 id text PRIMARY KEY REFERENCES agents, name text NOT NULL, address text NOT NULL,
 region text NOT NULL, note text NOT NULL, enabled boolean NOT NULL DEFAULT true,
 version bigint NOT NULL DEFAULT 1, seen timestamptz, info jsonb NOT NULL DEFAULT '{}'
);
ALTER TABLE machines ADD COLUMN IF NOT EXISTS archived_at timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS live_machine_address ON machines(lower(address)) WHERE archived_at IS NULL;
DROP INDEX IF EXISTS machine_address;
CREATE TABLE IF NOT EXISTS machine_services (
 agent_id text PRIMARY KEY REFERENCES agents, host_id text NOT NULL REFERENCES machines,
 port int NOT NULL CHECK (port BETWEEN 1024 AND 65535),
 transport text NOT NULL CHECK(transport IN ('tcp','udp')),
 enabled boolean NOT NULL DEFAULT true,
 UNIQUE(host_id,transport,port)
);
CREATE INDEX IF NOT EXISTS path_hops_agent ON path_hops(agent_id);
CREATE INDEX IF NOT EXISTS lines_exit ON lines(agent_id);

-- A direct legacy line may have no path_hops row for its exit. Include it
-- once in both the inventory and the dependencies checked before retirement.
CREATE OR REPLACE VIEW line_assignments AS
 SELECT agent_id,line_id,pos FROM path_hops
 UNION ALL
 SELECT l.agent_id,l.id,NULL::integer FROM lines l
 WHERE l.retired_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM machine_services ms WHERE ms.agent_id=l.agent_id)
 AND NOT EXISTS (SELECT 1 FROM path_hops h WHERE h.line_id=l.id AND h.agent_id=l.agent_id);

-- Route builds are staged without exposing a grantable line. Retired service
-- records retain their identity so late usage remains attributable.
CREATE TABLE IF NOT EXISTS route_jobs(
 id text PRIMARY KEY, line_id text NOT NULL, plan jsonb NOT NULL,
 state text NOT NULL CHECK(state IN ('pending','active','retired','failed','cancelled')),
 reason text NOT NULL DEFAULT '', created timestamptz NOT NULL DEFAULT now(),
 finished timestamptz, actor text NOT NULL
);
ALTER TABLE route_jobs ADD COLUMN IF NOT EXISTS report jsonb;
ALTER TABLE usage_batches ADD COLUMN IF NOT EXISTS entrance text NOT NULL DEFAULT '';
-- Short lived, unbillable verification receipts. No account, grant or bearer token.
CREATE TABLE IF NOT EXISTS route_probe_receipts(
 id text PRIMARY KEY, agent_id text NOT NULL, expires bigint NOT NULL,
 up bigint NOT NULL, down bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS probe_receipt_expiry ON route_probe_receipts(expires);
CREATE UNIQUE INDEX IF NOT EXISTS route_pending ON route_jobs(line_id) WHERE state='pending';
CREATE UNIQUE INDEX IF NOT EXISTS route_active ON route_jobs(line_id) WHERE state='active';
CREATE INDEX IF NOT EXISTS route_job_order ON route_jobs(created DESC);
ALTER TABLE machine_services ADD COLUMN IF NOT EXISTS job text REFERENCES route_jobs;
ALTER TABLE machine_services ADD COLUMN IF NOT EXISTS standby boolean NOT NULL DEFAULT false;
ALTER TABLE machine_services ADD COLUMN IF NOT EXISTS branch int NOT NULL DEFAULT 0;
ALTER TABLE machine_services DROP CONSTRAINT IF EXISTS machine_services_host_id_transport_port_key;
CREATE UNIQUE INDEX IF NOT EXISTS reserved_listener ON machine_services(host_id,transport,port) WHERE enabled;
CREATE INDEX IF NOT EXISTS rollout_slots ON machine_services(job);

CREATE TABLE IF NOT EXISTS front_pools (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, version bigint NOT NULL CHECK(version>0),
 strategy text NOT NULL CHECK(strategy IN ('weighted','auto','failover','fixed')),
 members jsonb NOT NULL
);

ALTER TABLE front_pools DROP CONSTRAINT IF EXISTS front_pools_strategy_check;
ALTER TABLE front_pools ADD CONSTRAINT front_pools_strategy_check CHECK(strategy IN ('weighted','auto','failover','fixed','least'));

-- Display order is independent of membership order and routing revisions.
ALTER TABLE front_pools ADD COLUMN IF NOT EXISTS display_rank integer NOT NULL DEFAULT 2147483647;
-- Persist the operator's decision with the edit. A failed generation is
-- retried only on a newer edit or an explicit retry, including after restart.
ALTER TABLE front_pools ADD COLUMN IF NOT EXISTS sync_version bigint NOT NULL DEFAULT 0;
ALTER TABLE front_pools ADD COLUMN IF NOT EXISTS sync_actor text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS pool_sync_failures(
 source text PRIMARY KEY REFERENCES route_jobs(id) ON DELETE CASCADE,
 target bigint NOT NULL, reason text NOT NULL
);

-- Physical slots keep their original job for policy identity and audit.
-- Borrowers reserve both the exit and its outlets during staging. A retired
-- owner cannot free the port until the last reference has gone away.
CREATE TABLE IF NOT EXISTS route_service_refs (
 job text NOT NULL REFERENCES route_jobs ON DELETE CASCADE,
 agent_id text NOT NULL REFERENCES machine_services, PRIMARY KEY(job,agent_id)
);
CREATE INDEX IF NOT EXISTS shared_slot_users ON route_service_refs(agent_id);
CREATE OR REPLACE VIEW route_slots AS
 SELECT job,agent_id,host_id,branch,standby,enabled FROM machine_services WHERE job IS NOT NULL
 UNION ALL
 SELECT r.job,m.agent_id,m.host_id,m.branch,false,m.enabled
 FROM route_service_refs r JOIN machine_services m ON m.agent_id=r.agent_id;

-- Only branches whose front and (if present) tunnel are both current are
-- eligible. A bad branch must not take the independent ones out of service.
CREATE OR REPLACE VIEW managed_slots AS
 SELECT ms.job,ms.agent_id,ms.host_id,ms.branch,a.scope,
 coalesce(ms.enabled AND a.enabled AND h.enabled AND h.seen>=now()-interval '30 seconds'
 AND s.healthy AND s.desired=1 AND s.applied=1 AND s.seen>=now()-interval '30 seconds',false) AS ready,ms.standby
 FROM route_slots ms JOIN agents a ON a.id=ms.agent_id
 JOIN machines h ON h.id=ms.host_id LEFT JOIN agent_status s ON s.agent_id=ms.agent_id WHERE ms.job IS NOT NULL;
CREATE OR REPLACE VIEW managed_health AS
 SELECT job,agent_id,host_id,branch,scope,ready FROM managed_slots WHERE NOT standby;

ALTER TABLE agent_status ADD COLUMN IF NOT EXISTS runtime jsonb;
CREATE OR REPLACE VIEW route_entries AS
 SELECT j.line_id,e.branch,e.host_id,n->>'address' AS address,coalesce((n->>'weight')::int,1) AS weight,coalesce(j.plan->>'strategy','') AS strategy,
 (st.runtime->>'active')::bigint AS active,coalesce(j.plan->'input'->>'delivery','') AS delivery,
 coalesce(j.plan->'input'->>'gtm_domain','') AS domain,coalesce(j.plan->'input'->>'managed_dns','false')='true' AS managed_dns
 FROM route_jobs j JOIN managed_health e ON e.job=j.id AND e.scope='front' AND e.ready
 JOIN agent_status st ON st.agent_id=e.agent_id
 CROSS JOIN LATERAL jsonb_array_elements(j.plan->'nodes') n
 WHERE j.state='active' AND e.agent_id=n->>'id'
 AND (coalesce(j.plan->>'strategy','')<>'fixed' OR e.branch=0)
 AND NOT EXISTS(SELECT 1 FROM managed_health t WHERE t.job=e.job AND t.branch=e.branch AND t.scope='tunnel' AND NOT t.ready);
-- Only opted-in, pre-provisioned paths have a watch. Lease checks survive
-- process restarts and avoid probing twice on multiple control replicas.
CREATE TABLE IF NOT EXISTS route_path_watch (
 job text PRIMARY KEY REFERENCES route_jobs ON DELETE CASCADE,
 checked_at timestamptz NOT NULL, next_check timestamptz NOT NULL,
 lease_until timestamptz, failures int NOT NULL DEFAULT 0,
 reason text NOT NULL DEFAULT '', lease text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS route_path_next ON route_path_watch(next_check);

CREATE OR REPLACE VIEW available_lines AS
 SELECT l.* FROM legacy_available_lines l WHERE NOT EXISTS(SELECT 1 FROM route_jobs j WHERE j.line_id=l.id AND j.state='active')
 UNION ALL
 SELECT l.* FROM lines l JOIN route_jobs j ON j.line_id=l.id AND j.state='active'
 WHERE l.enabled AND NOT EXISTS(SELECT 1 FROM route_path_watch w WHERE w.job=j.id AND w.reason IN ('no_backup','cooldown'))
 AND EXISTS(SELECT 1 FROM managed_health e WHERE e.job=j.id AND e.agent_id=l.agent_id AND e.scope='exit' AND e.ready)
 AND NOT EXISTS(SELECT 1 FROM managed_health o WHERE o.job=j.id AND o.scope='outlet' AND NOT o.ready)
 AND (j.plan->'input'->>'mode'='direct' OR EXISTS(SELECT 1 FROM route_entries e WHERE e.line_id=l.id));

CREATE TABLE IF NOT EXISTS native_proxies(id text PRIMARY KEY,name text UNIQUE NOT NULL,public jsonb NOT NULL,secret bytea NOT NULL,version bigint NOT NULL);
CREATE TABLE IF NOT EXISTS egress_policies (
 id text PRIMARY KEY, name text NOT NULL UNIQUE,version bigint NOT NULL CHECK(version>0),
 fallback text NOT NULL,dns text NOT NULL DEFAULT '',rules jsonb NOT NULL
);
ALTER TABLE egress_policies ADD COLUMN IF NOT EXISTS number bigint GENERATED BY DEFAULT AS IDENTITY;
ALTER TABLE egress_policies ADD COLUMN IF NOT EXISTS board jsonb;
CREATE TABLE IF NOT EXISTS route_batches (
 id text PRIMARY KEY,digest text NOT NULL,input jsonb NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS machine_samples (
 host_id text NOT NULL REFERENCES machines, bucket bigint NOT NULL,
 cpu smallint NOT NULL,ram smallint NOT NULL,disk smallint NOT NULL,
 rx bigint NOT NULL,tx bigint NOT NULL,tcp bigint NOT NULL,
 PRIMARY KEY(host_id,bucket)
);

-- Batches have stable request keys. Only one host per batch restarts at once.
CREATE TABLE IF NOT EXISTS maintenance_batches(
 id text PRIMARY KEY, action text NOT NULL, actor text NOT NULL,
 input jsonb NOT NULL, digest text NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS maintenance_tasks(
 id text PRIMARY KEY, seq bigserial UNIQUE NOT NULL, batch text NOT NULL REFERENCES maintenance_batches,
 host_id text NOT NULL REFERENCES machines, target jsonb NOT NULL,
 state text NOT NULL CHECK(state IN ('queued','running','failed','cancelled','succeeded')),
 reason text NOT NULL DEFAULT '',created timestamptz NOT NULL DEFAULT now(),
 started timestamptz,finished timestamptz
);
ALTER TABLE maintenance_tasks ADD COLUMN IF NOT EXISTS acknowledged timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS maintenance_busy ON maintenance_tasks(host_id) WHERE state IN ('queued','running');
CREATE INDEX IF NOT EXISTS maintenance_queue ON maintenance_tasks(batch,seq);

-- Count physical hosts once. Staged and retired listeners do not raise
-- permanent alerts or mask a failure of a service on the active path.
CREATE OR REPLACE VIEW operational_hosts AS
 SELECT h.id,a.scope,least(h.seen,c.seen) AS seen,
   h.seen IS NOT NULL AND coalesce(c.healthy,true) AS healthy
 FROM machines h JOIN agents a ON a.id=h.id
 LEFT JOIN LATERAL (
   SELECT min(s.seen) AS seen,
   bool_and(coalesce(child.enabled AND s.seen IS NOT NULL AND s.healthy AND s.desired=s.applied,false)) AS healthy
   FROM machine_services m JOIN agents child ON child.id=m.agent_id
   LEFT JOIN agent_status s ON s.agent_id=m.agent_id
   LEFT JOIN route_jobs j ON j.id=m.job
   WHERE m.host_id=h.id AND m.enabled AND (m.job IS NULL OR j.state='active'
     OR EXISTS (SELECT FROM route_service_refs r JOIN route_jobs borrower ON borrower.id=r.job
                WHERE r.agent_id=m.agent_id AND borrower.state='active'))
 ) c ON true
 WHERE a.enabled AND h.enabled AND h.archived_at IS NULL
 UNION ALL SELECT a.id,a.scope,s.seen,coalesce(s.healthy AND s.desired=s.applied,false)
 FROM agents a LEFT JOIN agent_status s ON a.id=s.agent_id
 WHERE a.enabled AND a.scope<>'host' AND NOT EXISTS (SELECT 1 FROM machine_services m WHERE m.agent_id=a.id);

-- Reuse existing front_pools as generic machine groups. No copies or
-- rewrites of the IDs pinned by live deployments are required.
CREATE TABLE IF NOT EXISTS line_groups (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, version bigint NOT NULL CHECK(version>0)
);
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS client_name text NOT NULL DEFAULT '';
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS position integer NOT NULL DEFAULT 0;
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS published jsonb;
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS icon text NOT NULL DEFAULT '';
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS description text NOT NULL DEFAULT '';
ALTER TABLE line_groups ADD COLUMN IF NOT EXISTS manual_only boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS line_group_publications (
 group_id text NOT NULL, version bigint NOT NULL, actor text NOT NULL, created bigint NOT NULL,
 snapshot jsonb, PRIMARY KEY(group_id,version));
CREATE TABLE IF NOT EXISTS line_group_members (
 group_id text NOT NULL REFERENCES line_groups ON DELETE CASCADE,
 line_id text NOT NULL REFERENCES lines ON DELETE CASCADE,
 PRIMARY KEY(group_id,line_id)
);
CREATE INDEX IF NOT EXISTS grouped_lines ON line_group_members(line_id);
-- Preserve multiple memberships. Old unpinned members follow the first visible group.
ALTER TABLE line_group_members ADD COLUMN IF NOT EXISTS pinned boolean NOT NULL DEFAULT false;
ALTER TABLE line_group_members ADD COLUMN IF NOT EXISTS position integer NOT NULL DEFAULT 2147483647;
CREATE UNIQUE INDEX IF NOT EXISTS main_line_group ON line_group_members(line_id) WHERE pinned;
-- Include pinned plans as well as drafts. Neither may lose its source group.
CREATE OR REPLACE VIEW route_role_pools AS
 SELECT j.id AS job,b->'pool'->>'id' AS pool_id,(b->'pool'->>'version')::bigint AS version
 FROM route_jobs j CROSS JOIN LATERAL jsonb_array_elements(j.plan->'bindings') b
 WHERE j.state IN ('active','pending')
 UNION ALL SELECT j.id,g->>'id',(g->>'version')::bigint
 FROM route_jobs j CROSS JOIN LATERAL jsonb_array_elements(j.plan->'entry_groups') g
 WHERE j.state IN ('active','pending');
CREATE OR REPLACE VIEW used_server_pools AS
 SELECT plan->'input'->>'pool' AS pool_id FROM route_jobs WHERE state IN ('active','pending')
 UNION ALL SELECT pool_id FROM route_role_pools
 UNION ALL SELECT substring(fallback FROM 6) FROM egress_policies WHERE fallback LIKE 'pool:%'
 UNION ALL SELECT substring(rule->>'action' FROM 6) FROM egress_policies p
 CROSS JOIN LATERAL jsonb_array_elements(p.rules) rule WHERE rule->>'action' LIKE 'pool:%';
CREATE TABLE IF NOT EXISTS role_sync_failures(
 source text NOT NULL REFERENCES route_jobs(id) ON DELETE CASCADE,
 pool_id text NOT NULL,target bigint NOT NULL,reason text NOT NULL,
 PRIMARY KEY(source,pool_id)
);

CREATE TABLE IF NOT EXISTS route_path_events(
 seq bigserial PRIMARY KEY, job text NOT NULL REFERENCES route_jobs,
 previous int NOT NULL, current_rank int NOT NULL, reason text NOT NULL,
 actor text NOT NULL, created timestamptz NOT NULL DEFAULT now()
);
-- Receipts from before a handover must still validate against their original
-- eligible entrances, not the current path. Legacy grants remain nullable.
ALTER TABLE grants ADD COLUMN IF NOT EXISTS entry_ids text[];

CREATE TABLE IF NOT EXISTS node_drafts (
 host text PRIMARY KEY, job text UNIQUE NOT NULL, actor text NOT NULL,
 config jsonb NOT NULL, failure text NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS server_forwards (
 id text PRIMARY KEY, config jsonb NOT NULL
);

-- A node keeps the same public number across enrollment and route revisions.
CREATE TABLE IF NOT EXISTS node_numbers (
 line_id text PRIMARY KEY, node_no bigserial UNIQUE NOT NULL
);
INSERT INTO node_numbers(line_id)
 SELECT k FROM (SELECT line_id AS k FROM route_jobs UNION SELECT config->>'line' FROM node_drafts) n
 WHERE k IS NOT NULL AND NOT EXISTS (SELECT FROM node_numbers WHERE line_id=k)
 ORDER BY k ON CONFLICT DO NOTHING;
