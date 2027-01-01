package control

import (
	"context"
	"fmt"
	"log"
	"time"
)

const jobSchema = `
CREATE TABLE IF NOT EXISTS worker_heartbeat(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),observed bigint NOT NULL DEFAULT 0,elapsed bigint NOT NULL DEFAULT 0, failures integer NOT NULL DEFAULT 0);
INSERT INTO worker_heartbeat(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS system_jobs(name text PRIMARY KEY, seconds int NOT NULL, started bigint NOT NULL, finished bigint NOT NULL DEFAULT 0, elapsed bigint NOT NULL DEFAULT 0, failures int NOT NULL DEFAULT 0, problem text NOT NULL DEFAULT '', alerted boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS system_runs(seq bigserial PRIMARY KEY,name text NOT NULL,finished bigint NOT NULL,elapsed bigint NOT NULL,problem text NOT NULL);
CREATE INDEX IF NOT EXISTS system_runs_name ON system_runs(name,seq DESC);
`

// Observability must not prevent a scheduled business operation.
func (s *Server) TrackJob(ctx context.Context, name string, seconds int64, run func() error) error {
	start := time.Now()
	stamp := start.UnixMilli()
	_, e := s.DB.Exec(ctx, `INSERT INTO system_jobs(name,seconds,started) VALUES($1,$2,$3) ON CONFLICT(name) DO UPDATE SET started=$3,seconds=$2`, name, seconds, stamp)
	err := run()
	if e != nil || ctx.Err() != nil {
		return err
	}
	problem := ""
	if err != nil {
		problem = fmt.Sprintf("执行失败 (%T)", err)
		if v, ok := err.(vaultError); ok {
			problem = string(v)
		}
	}
	_, e = s.DB.Exec(ctx, `WITH changed AS (UPDATE system_jobs SET finished=$3,elapsed=$4,problem=$5,failures=CASE WHEN $5='' THEN 0 ELSE failures+1 END WHERE name=$1 AND started=$2 RETURNING *)
 INSERT INTO system_runs(name,finished,elapsed,problem) SELECT name,finished,elapsed,problem FROM changed WHERE seconds>=60 OR failures>0 OR alerted OR name='数据库备份'`, name, stamp, time.Now().UnixMilli(), time.Since(start).Milliseconds(), problem)
	if e != nil && ctx.Err() == nil {
		log.Print("task status unavailable")
	}
	return err
}

type vaultError string

func (v vaultError) Error() string { return string(v) }
func (s *Server) jobList(q *request) (any, error) {
	return s.inspectRow(q, `SELECT
 coalesce((SELECT (config->>'enabled')::boolean FROM backup_settings),false) AS "backupEnabled",
 coalesce(jsonb_agg(row_to_json(j) ORDER BY overdue DESC,failures DESC,name),'[]') jobs FROM (
 SELECT *, name NOT IN ('数据库备份','备份文件维护') AND $1::bigint-greatest(finished,case when finished=0 then started else 0 end)>(seconds*2+60)*1000 overdue,
 (SELECT coalesce(jsonb_agg(h ORDER BY seq DESC),'[]') FROM (SELECT * FROM system_runs r WHERE r.name=t.name ORDER BY seq DESC LIMIT 15) h) history FROM system_jobs t) j`, time.Now().UnixMilli())
}

// Claim alert transitions and enqueue in one transaction, including recoveries.
func (s *Server) RunJobWatch(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.WatchJobs(ctx); err != nil && ctx.Err() == nil {
			log.Print("task monitor unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) WatchJobs(ctx context.Context) error {
	_, e := s.DB.Exec(ctx, `INSERT INTO system_jobs(name,seconds,started,finished,elapsed,failures,problem)
 SELECT 'Worker 运维巡检',15,observed-elapsed,observed,elapsed,failures,CASE WHEN failures>0 THEN '巡检失败' ELSE '' END FROM worker_heartbeat WHERE observed>0
 ON CONFLICT(name) DO UPDATE SET started=excluded.started,finished=excluded.finished,elapsed=excluded.elapsed,failures=excluded.failures,problem=excluded.problem WHERE system_jobs.finished<excluded.finished`)
	if e != nil {
		return e
	}
	_, e = s.DB.Exec(ctx, `WITH status AS (SELECT name,started,failures,
 (failures>=CASE WHEN name='数据库备份' THEN 1 ELSE 3 END OR
 (name NOT IN ('数据库备份','备份文件维护') AND $1::bigint-COALESCE(NULLIF(finished,0),started)>(seconds*2+60)*1000)) AS fault
 FROM system_jobs), changes AS (
 UPDATE system_jobs j SET alerted=s.fault FROM status s WHERE j.name=s.name AND j.started=s.started AND j.alerted<>s.fault AND (s.fault OR j.failures=0)
 RETURNING j.name,j.alerted,j.started)
 SELECT notify_enqueue(CASE WHEN alerted THEN 'system.failed' ELSE 'system.ok' END,name||'/'||started::text,'',jsonb_build_object('resource_name',name)) FROM changes`, time.Now().UnixMilli())
	if e == nil {
		_, e = s.DB.Exec(ctx, "DELETE FROM system_runs WHERE finished<$1", time.Now().Add(-14*24*time.Hour).UnixMilli())
	}
	if e == nil {
		_, e = s.DB.Exec(ctx, "DELETE FROM drive_flow WHERE expires<$1", time.Now().Unix())
	}
	if e == nil {
		_, e = s.DB.Exec(ctx, `WITH changed AS (
 UPDATE drive_link SET alerted=expired WHERE expired<>alerted RETURNING expired)
 SELECT notify_enqueue(CASE WHEN expired THEN 'system.failed' ELSE 'system.ok' END,
 'drive/'||gen_random_uuid()::text,'',jsonb_build_object('resource_name','Google Drive 备份授权')) FROM changed`)
	}
	return e
}
