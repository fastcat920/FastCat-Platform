package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"filippo.io/age"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const vaultSchema = `
CREATE TABLE IF NOT EXISTS backup_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),version bigint NOT NULL DEFAULT 1,config jsonb NOT NULL DEFAULT '{"at":"03:00","keep":3,"days":30,"targets":[]}', last_due bigint NOT NULL DEFAULT 0);
INSERT INTO backup_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS backups(id text PRIMARY KEY,created bigint NOT NULL,source text NOT NULL,status text NOT NULL,problem text NOT NULL DEFAULT '',bytes bigint NOT NULL DEFAULT 0,digest text NOT NULL DEFAULT '',local boolean NOT NULL DEFAULT false,targets jsonb NOT NULL DEFAULT '[]',completed jsonb NOT NULL DEFAULT '[]');
CREATE UNIQUE INDEX IF NOT EXISTS backup_single ON backups((true)) WHERE status IN ('queued','running','retry','verify','delete');
`

type vaultConfig struct {
	Hours   int      `json:"hours,omitempty"`
	Enabled bool     `json:"enabled"`
	At      string   `json:"at"`
	Keep    int      `json:"keep"`
	Days    int      `json:"days"`
	Targets []string `json:"targets"`
}

func (v vaultConfig) interval() time.Duration {
	switch v.Hours {
	case 1, 3, 6, 12, 168:
		return time.Duration(v.Hours) * time.Hour
	}
	return 24 * time.Hour
}
func (v vaultConfig) next(now time.Time) time.Time {
	zone := time.FixedZone("CST", 8*3600)
	n := now.In(zone)
	clock, _ := time.Parse("15:04", v.At)
	due := time.Date(n.Year(), n.Month(), n.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
	step := v.interval()
	if v.Hours == 168 {
		due = due.AddDate(0, 0, -(int(n.Weekday())+6)%7)
	}
	if due.After(now) {
		due = due.Add(-max(step, 24*time.Hour))
	}
	due = due.Add((now.Sub(due)/step + 1) * step)
	return due
}
func vaultPath(key string) string {
	return filepath.Join(os.Getenv("FCP_BACKUP_DIR"), "fastcat-"+key+".dump.age")
}

// Inspect dependencies without creating directories or exposing host paths.
func vaultMissing() []string {
	missing := []string{}
	dir := os.Getenv("FCP_BACKUP_DIR")
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
		missing = append(missing, "私有备份目录")
	} else if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			missing = append(missing, "备份目录权限（需 0700）")
		}
	} else if !os.IsNotExist(err) {
		missing = append(missing, "备份目录访问权限")
	}
	if _, err := age.ParseX25519Recipient(os.Getenv("FCP_BACKUP_RECIPIENT")); err != nil {
		missing = append(missing, "age 加密公钥")
	}
	if _, err := exec.LookPath("pg_dump"); err != nil {
		missing = append(missing, "pg_dump")
	}
	return missing
}

func vaultReady() bool { return len(vaultMissing()) == 0 }

func digestFile(path string) (string, int64, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	hash := sha256.New()
	n, e := io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), n, e
}

// Only pg_dump receives the database password. No plaintext archive is written.
func (s *Server) dumpVault(ctx context.Context, key string) (string, int64, error) {
	if !vaultReady() {
		return "", 0, vaultError("未配置备份目录、age 公钥或 pg_dump")
	}
	dest := vaultPath(key)
	dir := filepath.Dir(dest)
	if os.MkdirAll(dir, 0700) != nil {
		return "", 0, vaultError("无法创建备份目录")
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", 0, vaultError("备份目录需要 0700 权限")
	}
	f, e := os.CreateTemp(dir, ".partial-*")
	if e != nil {
		return "", 0, vaultError("无法写入备份目录")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	pub, _ := age.ParseX25519Recipient(os.Getenv("FCP_BACKUP_RECIPIENT"))
	out, e := age.Encrypt(f, pub)
	if e != nil {
		return "", 0, vaultError("加密初始化失败")
	}
	db := s.DB.Config().ConnConfig
	cmd := exec.CommandContext(ctx, "pg_dump", "-Fc", "--no-owner", "--no-acl", "--no-password", "--lock-wait-timeout=30s")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PGUSER=" + db.User, "PGPASSWORD=" + db.Password, "PGHOST=" + db.Host, "PGDATABASE=" + db.Database, "PGPORT=" + fmt.Sprint(db.Port), "PGCONNECT_TIMEOUT=10"}
	for _, k := range []string{"PGSSLMODE", "PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY"} {
		if val := os.Getenv(k); val != "" {
			cmd.Env = append(cmd.Env, k+"="+val)
		}
	}
	if db.TLSConfig != nil && os.Getenv("PGSSLMODE") == "" {
		cmd.Env = append(cmd.Env, "PGSSLMODE=verify-full")
	}
	cmd.Stdout = out
	if cmd.Run() != nil {
		return "", 0, vaultError("数据库导出失败，请检查版本、权限及磁盘空间")
	}
	if out.Close() != nil || f.Sync() != nil || f.Close() != nil {
		return "", 0, vaultError("加密文件写入失败")
	}
	sum, n, e := digestFile(f.Name())
	if e != nil || n < 256 || os.Rename(f.Name(), dest) != nil {
		return "", 0, vaultError("保存或校验失败")
	}
	return sum, n, nil
}
