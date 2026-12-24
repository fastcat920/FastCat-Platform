package control

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
)

const releaseAnalyticsSchema = `
CREATE TABLE IF NOT EXISTS client_release_history(revision bigint PRIMARY KEY,catalog jsonb NOT NULL,platform text NOT NULL,action text NOT NULL,actor text NOT NULL,published bigint NOT NULL,build bigint NOT NULL,version text NOT NULL,stamp text NOT NULL);
CREATE INDEX IF NOT EXISTS client_release_platform_idx ON client_release_history(platform,revision DESC);
CREATE TABLE IF NOT EXISTS desktop_release_schedule(
 id bigserial UNIQUE NOT NULL,platform text PRIMARY KEY,build bigint NOT NULL,release jsonb NOT NULL,due bigint NOT NULL,
 actor text NOT NULL,lease bigint NOT NULL DEFAULT 0,problem text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS release_clients(
 deployment text NOT NULL,device text NOT NULL REFERENCES devices ON DELETE CASCADE,
 platform text NOT NULL, arch text NOT NULL,version text NOT NULL,build bigint NOT NULL,
 cohort integer NOT NULL,seen bigint NOT NULL, muted_build bigint NOT NULL, muted_until bigint NOT NULL,
 PRIMARY KEY(deployment,device,platform));
CREATE TABLE IF NOT EXISTS release_offers(
 deployment text NOT NULL,platform text NOT NULL,version text NOT NULL,build bigint NOT NULL,
 rollout integer NOT NULL,minimum bigint NOT NULL,arches jsonb NOT NULL,expires bigint NOT NULL,
 PRIMARY KEY(deployment,platform));
CREATE TABLE IF NOT EXISTS release_funnel(
 deployment text NOT NULL,platform text NOT NULL,version text NOT NULL,build bigint NOT NULL,
 device text NOT NULL REFERENCES devices ON DELETE CASCADE, downloaded boolean NOT NULL DEFAULT false,
 upgraded boolean NOT NULL DEFAULT false,PRIMARY KEY(deployment,platform,build,device));
ALTER TABLE release_offers ADD COLUMN IF NOT EXISTS notify boolean NOT NULL DEFAULT true;
CREATE TABLE IF NOT EXISTS desktop_update_events(
 deployment text NOT NULL, platform text NOT NULL, build bigint NOT NULL,
 device text NOT NULL, step text NOT NULL, recorded bigint NOT NULL,
 PRIMARY KEY(deployment,platform,build,device,step),
 FOREIGN KEY (deployment,platform,build,device) REFERENCES release_funnel ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS desktop_update_time ON desktop_update_events(deployment,platform,build,recorded DESC);
CREATE OR REPLACE VIEW desktop_update_devices AS
 SELECT deployment,platform,build,device,
 min(recorded) FILTER (WHERE step='downloading') AS started,
 min(recorded) FILTER (WHERE step='installing') AS attempted,
 min(recorded) FILTER (WHERE step='restoring') AS reconnecting,
 bool_or(step='verified') AS verified,bool_or(step='download_failed') AND NOT bool_or(step='verified') AS download_failed,
 bool_or(step='installed') AND NOT bool_or(step='rollback') AS installed,
 bool_or(step='rollback') AS reverted,
 bool_or(step='rollback') OR (bool_or(step='install_failed') AND NOT bool_or(step='installed')) AS install_failed,
 bool_or(step='restored') AS restored,bool_or(step='restore_failed') AND NOT bool_or(step='restored') AS restore_failed
 FROM desktop_update_events GROUP BY deployment,platform,build,device;
CREATE OR REPLACE VIEW release_eligible AS
 SELECT o.deployment,o.platform,o.build,o.version,d.account_id,c.device,c.seen,c.muted_until,
 o.expires,c.muted_build,c.build<o.minimum AS mandatory, o.notify
 FROM release_clients c JOIN devices d ON d.id=c.device
 JOIN release_offers o ON o.deployment=c.deployment AND o.platform=c.platform
 WHERE NOT d.revoked AND c.build<o.build AND c.cohort<o.rollout AND (o.arches ? 'universal' OR o.arches ? c.arch);
`

func init() {
	noticeCatalog["client.update"] = noticeSpec{"客户端更新", "user", "inbox", noticeText{"FastCat {version} 可更新", "{platform} 已有新版本，请在客户端「我的」中检查更新。"}, noticeText{"FastCat {version} available", "Check for updates in your {platform} app."}, []string{"version", "platform"}}
}
func recordReleaseTargets(q context.Context, tx pgx.Tx, d remote.Document) error {
	if _, err := tx.Exec(q, "DELETE FROM release_offers WHERE deployment=$1", d.Deployment); err != nil {
		return err
	}
	for _, r := range d.Releases {
		arches := []string{}
		for _, a := range r.Artifacts {
			arches = append(arches, a.Arch)
		}
		if _, err := tx.Exec(q, "INSERT INTO release_offers(deployment,platform,version,build,rollout,minimum,arches,expires,notify) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", d.Deployment, r.Platform, r.Version, r.Build, r.Rollout, r.RequiredBelow, arches, d.Expires, r.Desktop == nil || r.Desktop.Notify); err != nil {
			return err
		}
	}
	return offerClients(q, tx, d.Deployment, "", time.Now().Unix())
}
func offerClients(ctx context.Context, tx pgx.Tx, dep, device string, now int64) error {
	_, err := tx.Exec(ctx, `WITH eligible AS MATERIALIZED(
 SELECT * FROM release_eligible WHERE deployment=$1 AND ($2='' OR device=$2)
 AND expires>$3 AND seen>$3::bigint-2592000),
 offered AS (INSERT INTO release_funnel(deployment,platform,version,build,device)
 SELECT deployment,platform,version,build,device FROM eligible ON CONFLICT DO NOTHING)
 INSERT INTO notification_events(kind,ref,target,fields)
 SELECT DISTINCT 'client.update',deployment||'/'||platform||'/'||build::text,account_id,
 jsonb_build_object('deployment',deployment,'platform',platform,'build',build::text,'version',version)
 FROM eligible WHERE mandatory OR (notify AND (muted_build<>build OR muted_until<=$3))
 ON CONFLICT DO NOTHING`, dep, device, now)
	return err
}

func (s *Server) releaseReport(q *request) (any, error) {
	const dep = remote.PanelDeployment
	var v struct {
		Target                             remote.Target
		Events                             []api.DesktopEvent
		Downloaded, MutedBuild, MutedUntil int64
	}
	if q.decode(&v) != nil || !v.Target.Valid() || v.Target.Build > 2100000000 || v.Downloaded < 0 || v.MutedBuild < 0 || v.MutedUntil < 0 {
		return nil, bad
	}
	t := v.Target
	if len(v.Events) > 16 || len(v.Events) > 0 && !remote.DirectDesktop(t.Platform) {
		return nil, bad
	}
	for _, event := range v.Events {
		if !event.Valid() {
			return nil, bad
		}
	}
	now := time.Now().Unix()
	h := sha256.Sum256([]byte(dep + "\x00" + t.Platform + "\x00" + api.Hash(q.key)))
	cohort := binary.BigEndian.Uint32(h[:4]) % 10000
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, `INSERT INTO release_clients VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(deployment,device,platform) DO UPDATE SET arch=excluded.arch,version=excluded.version,build=excluded.build,
 seen=excluded.seen,muted_build=excluded.muted_build,muted_until=excluded.muted_until`, dep, q.device, t.Platform, t.Arch, t.Version, t.Build, cohort, now, v.MutedBuild, v.MutedUntil); e != nil {
			return e
		}
		if e := offerClients(q, tx, dep, q.device, now); e != nil {
			return e
		}
		if len(v.Events) > 0 {
			// An event is accepted only for a prior offer to this authenticated device.
			// Retrying a report cannot inflate the sample count or change its timestamp.
			if _, e := tx.Exec(q, `INSERT INTO desktop_update_events(deployment,platform,build,device,step,recorded)
 SELECT f.deployment,f.platform,f.build,f.device,e.step,$5 FROM release_funnel f
 JOIN jsonb_to_recordset($4::jsonb) e(build bigint,step text) ON f.build=e.build
 WHERE f.deployment=$1 AND f.device=$2 AND f.platform=$3
 AND (e.step<>'installed' OR f.build=$6 AND f.version=$7)
 ON CONFLICT DO NOTHING`, dep, q.device, t.Platform, v.Events, now, t.Build, t.Version); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, `UPDATE release_funnel SET downloaded=downloaded OR build=$4, upgraded=upgraded OR (build=$5 AND version=$6)
 WHERE deployment=$1 AND device=$2 AND platform=$3 AND build IN ($4,$5)`, dep, q.device, t.Platform, v.Downloaded, t.Build, t.Version)
		return e
	})
	return true, err
}
func (s *Server) releaseStats(q *request, dep string) (json.RawMessage, error) {
	return projection(q, s.DB, `WITH recent AS(
 SELECT c.platform,c.version,c.build,d.account_id,c.device FROM release_clients c JOIN devices d ON d.id=c.device
 WHERE c.deployment=$1 AND NOT d.revoked AND c.seen>$2
 UNION ALL SELECT a.platform,a.version,a.build,d.account_id,a.device_id FROM announcement_devices a JOIN devices d ON d.id=a.device_id
 WHERE NOT d.revoked AND a.build>0 AND a.last_seen>$2 AND NOT EXISTS(SELECT FROM release_clients c WHERE c.device=a.device_id AND c.deployment=$1)),
 versions AS (SELECT platform,version,build,count(DISTINCT account_id) AS users,count(*) AS devices FROM recent GROUP BY 1,2,3),
 funnel AS (SELECT platform,version,build,count(*) AS offered,count(*) FILTER(WHERE downloaded) AS downloads,
 count(*) FILTER(WHERE upgraded) AS upgrades FROM release_funnel WHERE deployment=$1 GROUP BY 1,2,3),
 desktop AS (SELECT platform,build,count(started) AS starts,count(*) FILTER(WHERE download_failed) AS download_failures,
 count(attempted) AS attempts,count(*) FILTER(WHERE install_failed) AS install_failures,count(*) FILTER(WHERE installed) AS installed,
 count(*) FILTER(WHERE reverted) AS rollbacks,count(reconnecting) AS resumes,count(*) FILTER(WHERE restored) AS restored,
 count(*) FILTER(WHERE restore_failed) AS restore_failures FROM desktop_update_devices WHERE deployment=$1 GROUP BY 1,2)
 SELECT platform,version,build,coalesce(users,0) AS users,coalesce(devices,0) AS devices,
 coalesce(offered,0) AS offered,coalesce(downloads,0) AS downloads,coalesce(upgrades,0) AS upgrades,
 coalesce(starts,0) AS starts,coalesce(download_failures,0) AS download_failures,coalesce(attempts,0) AS attempts,coalesce(install_failures,0) AS install_failures,
 coalesce(installed,0) AS installed,coalesce(rollbacks,0) AS rollbacks,coalesce(resumes,0) AS resumes,coalesce(restored,0) AS restored,coalesce(restore_failures,0) AS restore_failures
 FROM versions FULL JOIN funnel USING(platform,version,build) LEFT JOIN desktop USING(platform,build) ORDER BY platform,build DESC LIMIT 200`, dep, time.Now().Unix()-2592000)
}

const releaseRecipient = ` FROM release_eligible e WHERE deployment=$1 AND platform=$2 AND build::text=$3 AND account_id=$4
 AND expires>$5 AND seen>$5::bigint-2592000 AND (mandatory OR (notify AND (muted_build<>build OR muted_until<=$5)))
 AND EXISTS(SELECT FROM sessions s WHERE s.device_id=e.device AND NOT s.revoked AND s.expires>$5)`

func releaseArgs(data map[string]string, uid string, now int64) []any {
	return []any{data["deployment"], data["platform"], data["build"], uid, now}
}
func releaseEndpoints(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, data map[string]string, uid string, now int64) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH targets AS(SELECT device`+releaseRecipient+`)
 SELECT binding FROM push_devices p JOIN sessions s ON p.session_digest=s.digest JOIN targets t ON t.device=s.device_id
 WHERE p.enabled AND p.channel<>'staff_apns' AND NOT s.revoked AND s.expires>$5 AND p.last_seen>$5-2592000 AND
 (p.owner=$4 OR EXISTS(SELECT FROM support_threads WHERE id=p.owner AND account_id=$4))
 UNION SELECT c.endpoint FROM notification_clients c JOIN announcement_devices a ON a.endpoint=c.endpoint JOIN targets t ON t.device=a.device_id
 WHERE c.account_id=$4 AND c.last_seen>$5-90`, releaseArgs(data, uid, now)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
