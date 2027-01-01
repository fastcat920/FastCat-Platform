package control

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// rclone authorize drive with a scope blob returns a base64 config map.
// Accept the token JSON from plain authorize too. Never import backend settings.
func localRefresh(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 32768 {
		return "", bad
	}
	if !strings.HasPrefix(value, "{") {
		data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(value, "="))
		if err != nil {
			return "", bad
		}
		value = string(data)
	}
	var cfg struct {
		Token   string
		Refresh string `json:"refresh_token"`
	}
	if json.Unmarshal([]byte(value), &cfg) != nil {
		return "", bad
	}
	if cfg.Token != "" {
		raw := cfg.Token
		cfg.Refresh = ""
		if json.Unmarshal([]byte(raw), &cfg) != nil {
			return "", bad
		}
	}
	if len(cfg.Refresh) < 8 || len(cfg.Refresh) > 4096 || strings.ContainsAny(cfg.Refresh, "\r\n\t ") {
		return "", bad
	}
	return cfg.Refresh, nil
}

// Let the installed rclone use its own client. Force refresh so a copied
// access token alone can never pass the binding check.
func localDriveAccess(ctx context.Context, refresh string) (string, error) {
	dir, err := os.MkdirTemp("", "fcp-drive-")
	if err != nil {
		return "", bad
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "rclone.conf")
	token, _ := json.Marshal(map[string]string{"refresh_token": refresh, "access_token": "expired", "token_type": "Bearer", "expiry": "2000-01-01T00:00:00Z"})
	if os.WriteFile(path, []byte("[vault]\ntype = drive\nscope = drive.file\ntoken = "+string(token)+"\n"), 0600) != nil {
		return "", bad
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rclone", "about", "vault:", "--json", "--retries", "1", "--low-level-retries", "1", "--timeout", "8s")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "RCLONE_CONFIG=" + path}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if cmd.Run() != nil {
		if strings.Contains(stderr.String(), "invalid_grant") {
			return "", driveRevoked
		}
		return "", bad
	}
	config, err := os.ReadFile(path)
	if err != nil {
		return "", bad
	}
	for _, line := range strings.Split(string(config), "\n") {
		name, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != "token" {
			continue
		}
		var data struct {
			Access string `json:"access_token"`
		}
		if json.Unmarshal([]byte(v), &data) == nil && data.Access != "" && data.Access != "expired" {
			return data.Access, nil
		}
	}
	return "", bad
}

func (s *Server) bindLocalDrive(q *request) (any, error) {
	var v struct {
		Authorization string
		Replace       bool
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	refresh, err := localRefresh(v.Authorization)
	if err != nil {
		return map[string]string{"status": "invalid"}, nil
	}
	ctx, cancel := context.WithTimeout(q, 17*time.Second)
	defer cancel()
	access, err := localDriveAccess(ctx, refresh)
	if err != nil {
		return map[string]string{"status": "failed"}, nil
	}
	email, err := driveAccount(ctx, access)
	if err != nil {
		return map[string]string{"status": "failed"}, nil
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "LOCK TABLE drive_credentials IN EXCLUSIVE MODE; DELETE FROM drive_flow"); err != nil {
		return nil, err
	}
	sealed := s.driveBox().Seal(nil, nil, []byte(refresh), []byte("drive-local-v1"))
	tag, err := tx.Exec(ctx, `INSERT INTO drive_link(token,email,local_auth)
 SELECT $1,$2,true WHERE NOT EXISTS(SELECT FROM backups WHERE status IN ('queued','verify','retry','delete','running'))
 ON CONFLICT(singleton) DO UPDATE SET token=excluded.token,email=excluded.email,local_auth=true,expired=false WHERE $3 AND drive_link.local_auth`, sealed, email, v.Replace)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return map[string]string{"status": "ok", "email": email}, nil
}
