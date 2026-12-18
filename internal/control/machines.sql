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
CREATE UNIQUE INDEX IF NOT EXISTS route_pending ON route_jobs(line_id) WHERE state='pending';
CREATE UNIQUE INDEX IF NOT EXISTS route_active ON route_jobs(line_id) WHERE state='active';
CREATE INDEX IF NOT EXISTS route_job_order ON route_jobs(created DESC);
ALTER TABLE machine_services ADD COLUMN IF NOT EXISTS job text REFERENCES route_jobs;
ALTER TABLE machine_services ADD COLUMN IF NOT EXISTS branch int NOT NULL DEFAULT 0;
ALTER TABLE machine_services DROP CONSTRAINT IF EXISTS machine_services_host_id_transport_port_key;
CREATE UNIQUE INDEX IF NOT EXISTS reserved_listener ON machine_services(host_id,transport,port) WHERE enabled;
CREATE INDEX IF NOT EXISTS rollout_slots ON machine_services(job);

CREATE TABLE IF NOT EXISTS front_pools (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, version bigint NOT NULL CHECK(version>0),
 strategy text NOT NULL CHECK(strategy IN ('weighted','auto','failover','fixed')),
 members jsonb NOT NULL
);

-- Only branches whose front and (if present) tunnel are both current are
-- eligible. A bad branch must not take the independent ones out of service.
CREATE OR REPLACE VIEW managed_health AS
 SELECT ms.job,ms.agent_id,ms.host_id,ms.branch,a.scope,
 coalesce(ms.enabled AND a.enabled AND h.enabled AND h.seen>=now()-interval '30 seconds'
 AND s.healthy AND s.desired=1 AND s.applied=1 AND s.seen>=now()-interval '30 seconds',false) AS ready
 FROM machine_services ms JOIN agents a ON a.id=ms.agent_id
 JOIN machines h ON h.id=ms.host_id LEFT JOIN agent_status s ON s.agent_id=ms.agent_id WHERE ms.job IS NOT NULL;

CREATE OR REPLACE VIEW route_entries AS
 SELECT j.line_id,e.branch,e.host_id,n->>'address' AS address,coalesce((n->>'weight')::int,1) AS weight,coalesce(j.plan->>'strategy','') AS strategy
 FROM route_jobs j JOIN managed_health e ON e.job=j.id AND e.scope='front' AND e.ready
 CROSS JOIN LATERAL jsonb_array_elements(j.plan->'nodes') n
 WHERE j.state='active' AND e.agent_id=n->>'id'
 AND (coalesce(j.plan->>'strategy','')<>'fixed' OR e.branch=0)
 AND NOT EXISTS(SELECT 1 FROM managed_health t WHERE t.job=e.job AND t.branch=e.branch AND t.scope='tunnel' AND NOT t.ready);
CREATE OR REPLACE VIEW available_lines AS
 SELECT l.* FROM legacy_available_lines l WHERE NOT EXISTS(SELECT 1 FROM route_jobs j WHERE j.line_id=l.id AND j.state='active')
 UNION ALL
 SELECT l.* FROM lines l JOIN route_jobs j ON j.line_id=l.id AND j.state='active'
 WHERE l.enabled AND EXISTS(SELECT 1 FROM managed_health e WHERE e.job=j.id AND e.agent_id=l.agent_id AND e.scope='exit' AND e.ready)
 AND NOT EXISTS(SELECT 1 FROM managed_health o WHERE o.job=j.id AND o.scope='outlet' AND NOT o.ready)
 AND (j.plan->'input'->>'mode'='direct' OR EXISTS(SELECT 1 FROM route_entries e WHERE e.line_id=l.id));

CREATE TABLE IF NOT EXISTS egress_policies (
 id text PRIMARY KEY, name text NOT NULL UNIQUE,version bigint NOT NULL CHECK(version>0),
 fallback text NOT NULL,dns text NOT NULL DEFAULT '',rules jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS route_batches (
 id text PRIMARY KEY,digest text NOT NULL,input jsonb NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE agent_status ADD COLUMN IF NOT EXISTS runtime jsonb;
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
   WHERE m.host_id=h.id AND m.enabled AND (m.job IS NULL OR j.state='active')
 ) c ON true
 WHERE a.enabled AND h.enabled AND h.archived_at IS NULL
 UNION ALL SELECT a.id,a.scope,s.seen,coalesce(s.healthy AND s.desired=s.applied,false)
 FROM agents a LEFT JOIN agent_status s ON a.id=s.agent_id
 WHERE a.enabled AND a.scope<>'host' AND NOT EXISTS (SELECT 1 FROM machine_services m WHERE m.agent_id=a.id);
