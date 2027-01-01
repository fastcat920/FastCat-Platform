package control

import (
	"context"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

func (s *Server) vaultRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/admin/backups/google/local", s.wrap(s.bindLocalDrive, "admin"))
	m.HandleFunc("POST /v1/admin/backups/google/test", s.wrap(s.testDrive, "admin"))
	m.HandleFunc("POST /v1/admin/backups/google/credentials", s.wrap(s.saveDrive, "admin"))
	m.HandleFunc("GET /v1/admin/backups", s.wrap(s.vaultList, "admin"))
	m.HandleFunc("POST /v1/admin/backups", s.wrap(s.vaultCommand, "admin"))
	m.HandleFunc("POST /v1/admin/backups/{id}/download", s.wrap(s.vaultDownload, "admin"))
}
func (s *Server) vaultList(q *request) (any, error) {
	var cfg vaultConfig
	var ver int64
	var drive, expired, localAuth bool
	var email string
	var latest int64
	e := s.DB.QueryRow(q, "SELECT config,version,d.singleton IS TRUE,coalesce(d.local_auth,false),coalesce(d.email,''),coalesce(d.expired,false),coalesce((SELECT max(created) FROM backups WHERE completed ? 'drive'),0) FROM backup_settings LEFT JOIN drive_link d USING(singleton)").Scan(&cfg, &ver, &drive, &localAuth, &email, &expired, &latest)
	if e != nil {
		return nil, e
	}
	accounts, _, e := clouddesk.Monitors(q, s.DB, s.Key.Seed())
	if e != nil {
		return nil, e
	}
	list, e := s.inspectRow(q, `SELECT coalesce(jsonb_agg(b),'[]') records FROM (SELECT * FROM backups ORDER BY created DESC LIMIT 100)b`)
	if e != nil {
		return nil, e
	}
	_, err := exec.LookPath("rclone")
	missing := vaultMissing()
	d, e := s.driveSettings(q)
	if e != nil {
		return nil, e
	}
	return map[string]any{"config": cfg, "version": ver, "missing": missing, "ready": len(missing) == 0, "drive": drive, "driveLocal": localAuth, "driveEmail": email, "driveExpired": expired, "driveLast": latest, "oauth": d.enabled(), "clientID": d.ID, "callback": "https://" + q.r.Host + drivePath, "transfer": err == nil, "cloud": accounts, "aliases": aliases(), "next": cfg.next(time.Now()).Unix(), "recent": list}, nil
}
func (s *Server) vaultCommand(q *request) (any, error) {
	var v struct {
		Action, ID string
		Version    int64
		Config     vaultConfig
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	switch v.Action {
	case "save":
		cfg := v.Config
		clock, e := time.Parse("15:04", cfg.At)
		if cfg.Hours == 0 {
			cfg.Hours = 24
		}
		if cfg.Hours != int(cfg.interval()/time.Hour) || e != nil || clock.Format("15:04") != cfg.At || cfg.Keep < 1 || cfg.Keep > 100 || cfg.Days < 1 || cfg.Days > 3650 || len(cfg.Targets) > 10 || cfg.Enabled && !vaultReady() {
			return nil, bad
		}
		if cfg.Targets == nil {
			cfg.Targets = []string{}
		}
		// A paused schedule can retain or remove previously approved targets,
		// even when an uploader is missing or a credential has been revoked.
		var existing vaultConfig
		if !cfg.Enabled && len(cfg.Targets) > 0 {
			if err := s.DB.QueryRow(q, "SELECT config FROM backup_settings WHERE version=$1", v.Version).Scan(&existing); err != nil {
				if err == pgx.ErrNoRows {
					return nil, conflict
				}
				return nil, err
			}
		}
		for i, t := range cfg.Targets {
			if slices.Contains(cfg.Targets[:i], t) {
				return nil, bad
			}
			if !cfg.Enabled && slices.Contains(existing.Targets, t) {
				continue
			}
			if _, e := exec.LookPath("rclone"); e != nil {
				return nil, bad
			}
			if _, _, e := s.remote(q, t); e != nil {
				return nil, bad
			}
		}
		tag, e := s.DB.Exec(q, `UPDATE backup_settings SET config=$1,version=version+1,last_due=CASE WHEN coalesce(config->>'hours','24')<>$5 OR config->>'at'<>$3 OR NOT (config->>'enabled'='true') OR config->>'enabled' IS NULL THEN $4 ELSE last_due END WHERE version=$2`, cfg, v.Version, cfg.At, time.Now().Unix(), strconv.Itoa(cfg.Hours))
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, conflict
		}
	case "run":
		if !vaultReady() {
			return nil, bad
		}
		tag, e := s.DB.Exec(q, `INSERT INTO backups(id,created,source,status,targets) SELECT $1,$2,'手动','queued',config->'targets' FROM backup_settings WHERE version=$3`, id(), time.Now().Unix(), v.Version)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, conflict
		}
	case "verify", "retry", "delete":
		tag, e := s.DB.Exec(q, `UPDATE backups SET status=$2 WHERE id=$1 AND local AND status IN ('done','failed') AND ($2<>'retry' OR NOT completed @> targets) AND ($2<>'delete' OR EXISTS(SELECT FROM backups WHERE local AND status='done' AND id<>$1))`, v.ID, v.Action)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, conflict
		}
	case "unlink":
		tag, e := s.DB.Exec(q, "DELETE FROM drive_link WHERE NOT EXISTS(SELECT FROM backup_settings WHERE config->'targets' ? 'drive')")
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, conflict
		}
	default:
		return nil, bad
	}
	return true, nil
}
func (s *Server) vaultDownload(q *request) (any, error) {
	k := q.r.PathValue("id")
	var size int64
	if !filepath.IsAbs(os.Getenv("FCP_BACKUP_DIR")) || s.DB.QueryRow(q, "SELECT bytes FROM backups WHERE id=$1 AND local", k).Scan(&size) != nil {
		return nil, bad
	}
	path := vaultPath(k)
	f, e := os.Open(path)
	if e != nil {
		return nil, bad
	}
	defer f.Close()
	q.w.Header().Set("Content-Type", "application/octet-stream")
	q.w.Header().Set("Content-Disposition", "attachment; filename="+filepath.Base(path))
	_ = http.NewResponseController(q.w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	http.ServeContent(q.w, q.r, filepath.Base(path), time.Time{}, f)
	return nil, nil
}
func (s *Server) RunVault(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		run, cancel := context.WithTimeout(ctx, 2*time.Hour)
		_ = s.vaultTick(run)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Server) vaultTick(ctx context.Context) error {
	// Hold a dedicated session lock, never a long-running database transaction.
	conn, e := s.DB.Acquire(ctx)
	if e != nil {
		return e
	}
	defer conn.Release()
	var ok bool
	if e = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(754816321)").Scan(&ok); e != nil || !ok {
		return e
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, e := conn.Exec(clean, "SELECT pg_advisory_unlock(754816321)"); e != nil {
			conn.Conn().Close(clean)
		}
	}()
	if _, e = conn.Exec(ctx, "WITH lost AS (UPDATE backups SET status='failed',problem='上次任务中断' WHERE status='running' RETURNING id) UPDATE system_jobs SET finished=$1,problem='上次任务中断',failures=failures+1 WHERE name='数据库备份' AND EXISTS(SELECT FROM lost)", time.Now().UnixMilli()); e != nil {
		return e
	}
	var cfg vaultConfig
	var last, version int64
	if e = conn.QueryRow(ctx, "SELECT config,last_due,version FROM backup_settings").Scan(&cfg, &last, &version); e != nil {
		return e
	}
	now := time.Now()
	due := cfg.next(now).Add(-cfg.interval()).Unix()
	if cfg.Enabled && due > last {
		_, e = conn.Exec(ctx, `WITH scheduled AS(UPDATE backup_settings SET last_due=$1 WHERE version=$4 AND last_due<$1 AND NOT EXISTS(SELECT FROM backups WHERE status IN ('queued','verify','retry','delete')) RETURNING config)
 INSERT INTO backups(id,created,source,status,targets) SELECT $2,$3,'自动','queued',config->'targets' FROM scheduled`, due, id(), now.Unix(), version)
		if e != nil {
			return e
		}
	}
	var key, action, sum string
	var targets, done []string
	e = conn.QueryRow(ctx, `WITH pick AS(SELECT id,status FROM backups WHERE status IN ('queued','verify','retry','delete') FOR UPDATE)
 UPDATE backups b SET status='running' FROM pick WHERE b.id=pick.id RETURNING b.id,pick.status,b.digest,b.targets,b.completed`).Scan(&key, &action, &sum, &targets, &done)
	if e == pgx.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	taskName := "数据库备份"
	if action == "verify" || action == "delete" {
		taskName = "备份文件维护"
	}
	return s.TrackJob(ctx, taskName, 86400, func() error {
		err := func() error {
			if !vaultReady() {
				return vaultError("未配置本地备份")
			}
			if action == "delete" {
				if os.Remove(vaultPath(key)) != nil {
					return vaultError("删除本地文件失败")
				}
				_, e := conn.Exec(ctx, "UPDATE backups SET local=false WHERE id=$1", key)
				return e
			}
			if action == "queued" {
				hash, n, e := s.dumpVault(ctx, key)
				if e != nil {
					return e
				}
				sum = hash
				if _, e = conn.Exec(ctx, "UPDATE backups SET digest=$2,bytes=$3,local=true WHERE id=$1", key, sum, n); e != nil {
					return e
				}
			} else {
				if hash, _, e := digestFile(vaultPath(key)); e != nil || hash != sum {
					return vaultError("本地文件缺失或校验失败")
				}
				if action == "verify" {
					return nil
				}
			}
			var failure error
			for _, target := range targets {
				if slices.Contains(done, target) {
					continue
				}
				if e := s.vaultTransfer(ctx, target, key, sum, false); e != nil {
					failure = e
					continue
				}
				done = append(done, target)
				if _, e = conn.Exec(ctx, "UPDATE backups SET completed=$2::jsonb WHERE id=$1", key, done); e != nil {
					return e
				}
			}
			if failure != nil {
				// Bound the retry backlog as well, but keep the most recent full success.
				if err := s.pruneLocal(ctx, cfg.Keep, key, true); err != nil {
					return err
				}
				return failure
			}
			return s.pruneVault(ctx, cfg, done, key)
		}()
		state, msg := "done", ""
		if err != nil {
			state = "failed"
			msg = "任务异常"
			if v, ok := err.(vaultError); ok {
				msg = string(v)
			}
		} else if len(done) < len(targets) {
			state = "failed"
			msg = "云端未完成"
		}
		_, e := conn.Exec(ctx, "UPDATE backups SET status=$2,problem=$3 WHERE id=$1", key, state, msg)
		if e != nil {
			return e
		}
		return err
	})
}
func (s *Server) pruneVault(ctx context.Context, cfg vaultConfig, uploaded []string, key string) error {
	if e := s.pruneLocal(ctx, cfg.Keep, key, false); e != nil {
		return e
	}
	for _, target := range uploaded {
		rows, e := s.DB.Query(ctx, `SELECT id FROM backups WHERE completed ? $1 AND created<$2 AND id<>$3 AND created<(SELECT created FROM backups WHERE id=$3) ORDER BY created LIMIT 50`, target, time.Now().Unix()-int64(cfg.Days)*86400, key)
		if e != nil {
			return e
		}
		expired, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			return e
		}
		for _, k := range expired {
			if e := s.vaultTransfer(ctx, target, k, "", true); e != nil {
				return vaultError("云端保留策略清理失败")
			}
			if _, e = s.DB.Exec(ctx, "UPDATE backups SET completed=completed-$2::text WHERE id=$1", k, target); e != nil {
				return e
			}
		}
	}
	return nil
}

func (s *Server) pruneLocal(ctx context.Context, keep int, key string, protect bool) error {
	rows, e := s.DB.Query(ctx, `SELECT id FROM backups WHERE local AND status IN ('done','failed') AND (NOT $3 OR id IS DISTINCT FROM (SELECT id FROM backups WHERE local AND status='done' ORDER BY created DESC LIMIT 1)) AND created<(SELECT created FROM backups WHERE id=$1) ORDER BY created DESC OFFSET $2`, key, keep-1, protect)
	if e != nil {
		return e
	}
	old, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return e
	}
	for _, k := range old {
		if e := os.Remove(vaultPath(k)); e != nil && !os.IsNotExist(e) {
			return vaultError("清理本地备份失败")
		}
		if _, e := s.DB.Exec(ctx, "UPDATE backups SET local=false WHERE id=$1", k); e != nil {
			return e
		}
	}
	return nil
}
