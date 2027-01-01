package control_test

import (
	"errors"
	"testing"
	"time"
)

func TestSystemJobs(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	_ = f.svc.TrackJob(ctx, "测试", 60, func() error { return errors.New("private") })
	noticeCount(t, f, "select count(*) from system_jobs where failures=1 and problem not like '%private%'", 1)
	must(t, f.svc.TrackJob(ctx, "测试", 60, func() error { return nil }))
	var result struct{ Jobs []map[string]any }
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/system-jobs", nil, &result))
	expect(t, len(result.Jobs) == 1 && result.Jobs[0]["failures"] == float64(0), "job recovery")
}

func TestBackupPauseWithoutUploader(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("FCP_BACKUP_DIR", "")
	t.Setenv("FCP_BACKUP_RECIPIENT", "")
	const path = "/v1/admin/backups"
	_, err := f.svc.DB.Exec(ctx, `UPDATE backup_settings SET config='{"at":"03:00","enabled":true,"targets":["drive","remote:unused"],"keep":4,"days":30}'`)
	must(t, err)
	var settings struct {
		Version int
		Config  map[string]any
		Missing []string
		Ready   bool
	}
	must(t, f.admin.Do(ctx, "GET", path, nil, &settings))
	expect(t, !settings.Ready && len(settings.Missing) == 3, "incomplete backup prerequisites")
	version := settings.Version
	save := func() error {
		return f.admin.Do(ctx, "POST", path, map[string]any{"action": "save", "config": settings.Config, "version": version}, nil)
	}
	settings.Config["enabled"] = false
	must(t, save())
	expect(t, save() != nil, "stale pause must not overwrite settings")
	noticeCount(t, f, `SELECT count(*) FROM backup_settings WHERE config->>'enabled'='false' AND config->'targets'='["drive","remote:unused"]'::jsonb`, 1)
	version++
	settings.Config["enabled"] = true
	expect(t, save() != nil, "re-enable without prerequisites")
	settings.Config["enabled"] = false
	settings.Config["targets"] = []string{"drive", "drive"}
	expect(t, save() != nil, "duplicate target")
	settings.Config["targets"] = []string{"remote:new"}
	expect(t, save() != nil, "unverified remote")
	settings.Config["targets"] = []string{"drive"}
	must(t, save())
	noticeCount(t, f, "SELECT count(*) FROM backups", 0)
}

func TestDriveAuthAlert(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	noticeExec(t, f, "INSERT INTO drive_link(expired) VALUES(true)")
	for i := 0; i < 2; i++ {
		must(t, f.svc.WatchJobs(ctx))
	}
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.failed'", 1)
	noticeExec(t, f, "UPDATE drive_link SET expired=false")
	must(t, f.svc.WatchJobs(ctx))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.ok'", 1)
}
func TestBackupAlerts(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	for i := 0; i < 2; i++ {
		_ = f.svc.TrackJob(ctx, "数据库备份", 86400, func() error { return errors.New("private") })
		must(t, f.svc.WatchJobs(ctx))
	}
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.failed'", 1)
	must(t, f.svc.TrackJob(ctx, "数据库备份", 86400, func() error { return nil }))
	must(t, f.svc.WatchJobs(ctx))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.ok'", 1)
	user, _ := f.staffAccount(t, "backupdeny", "support")
	for _, path := range []string{"backups", "system-jobs"} {
		expect(t, user.Do(ctx, "GET", "/v1/admin/"+path, nil, nil) != nil, "support saw system data")
	}
}
