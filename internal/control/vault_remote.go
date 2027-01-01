package control

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fastcat.local/platform/internal/clouddesk"
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const driveSchema = `
CREATE TABLE IF NOT EXISTS drive_credentials(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),client_id text NOT NULL,secret bytea NOT NULL,redirect text NOT NULL);
CREATE TABLE IF NOT EXISTS drive_link(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),token bytea);
ALTER TABLE drive_link ADD COLUMN IF NOT EXISTS local_auth boolean NOT NULL DEFAULT false;
ALTER TABLE drive_link ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '';
ALTER TABLE drive_link ADD COLUMN IF NOT EXISTS expired boolean NOT NULL DEFAULT false;
ALTER TABLE drive_link ADD COLUMN IF NOT EXISTS alerted boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS drive_flow(state text PRIMARY KEY, proof text NOT NULL,expires bigint NOT NULL);
`

func environmentDrive() driveConfig {
	return driveConfig{os.Getenv("FCP_DRIVE_ID"), os.Getenv("FCP_DRIVE_SECRET"), os.Getenv("FCP_DRIVE_REDIRECT")}
}

const drivePath = "/v1/backup/google/callback"

type driveConfig struct{ ID, Secret, Redirect string }

func (d driveConfig) enabled() bool {
	u, e := url.Parse(d.Redirect)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == drivePath && u.RawQuery == "" && u.Fragment == "" && d.ID != "" && d.Secret != ""
}
func (s *Server) driveSettings(ctx context.Context) (driveConfig, error) {
	return s.readDrive(ctx, s.DB)
}
func (s *Server) readDrive(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (driveConfig, error) {
	var d driveConfig
	var sealed []byte
	err := db.QueryRow(ctx, "SELECT client_id,secret,redirect FROM drive_credentials").Scan(&d.ID, &sealed, &d.Redirect)
	if err == pgx.ErrNoRows {
		return environmentDrive(), nil
	}
	if err != nil {
		return d, err
	}
	plain, err := s.driveBox().Open(nil, nil, sealed, []byte(d.ID+"|"+d.Redirect))
	d.Secret = string(plain)
	return d, err
}
func (s *Server) saveDrive(q *request) (any, error) {
	var v struct{ ID, Secret string }
	if q.decode(&v) != nil {
		return nil, bad
	}
	d := driveConfig{strings.TrimSpace(v.ID), strings.TrimSpace(v.Secret), "https://" + q.r.Host + drivePath}
	if !d.enabled() || len(d.ID) > 512 || len(d.Secret) > 1024 || strings.ContainsAny(d.ID+d.Secret, " \t\r\n") {
		return nil, bad
	}
	tx, e := s.DB.Begin(q)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(q)
	if _, e = tx.Exec(q, "LOCK TABLE drive_credentials IN EXCLUSIVE MODE; DELETE FROM drive_flow"); e != nil {
		return nil, e
	}
	sealed := s.driveBox().Seal(nil, nil, []byte(d.Secret), []byte(d.ID+"|"+d.Redirect))
	tag, e := tx.Exec(q, "INSERT INTO drive_credentials(client_id,secret,redirect) SELECT $1,$2,$3 WHERE NOT EXISTS(SELECT FROM drive_link) ON CONFLICT(singleton) DO UPDATE SET client_id=excluded.client_id,secret=excluded.secret,redirect=excluded.redirect", d.ID, sealed, d.Redirect)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, bad
	}
	return true, tx.Commit(q)
}
func (s *Server) driveBox() cipher.AEAD {
	h := hmac.New(sha256.New, s.Key.Seed())
	h.Write([]byte("fastcat/drive/refresh/v1"))
	b, _ := aes.NewCipher(h.Sum(nil))
	a, _ := cipher.NewGCMWithRandomNonce(b)
	return a
}
func (d driveConfig) flowProof(cookie string) string {
	h := hmac.New(sha256.New, []byte(d.Secret))
	h.Write([]byte(d.ID + "|" + d.Redirect + "|" + cookie))
	return hex.EncodeToString(h.Sum(nil))
}
func (s *Server) startDrive(q *request) (any, error) {
	d, err := s.driveSettings(q)
	if err != nil || !d.enabled() || d.Redirect != "https://"+q.r.Host+drivePath {
		return nil, bad
	}
	state, proof := id(), id()
	// Bind the flow to the OAuth application that initiated it.
	proofKey := d.flowProof(proof)
	_, e := s.DB.Exec(q, "INSERT INTO drive_flow VALUES($1,$2,$3)", state, proofKey, time.Now().Unix()+600)
	if e != nil {
		return nil, e
	}
	http.SetCookie(q.w, &http.Cookie{Name: "__Host-fcp-drive", Value: proof, Path: "/", Secure: true, HttpOnly: true, MaxAge: 600, SameSite: http.SameSiteLaxMode})
	params := url.Values{"client_id": {d.ID}, "state": {state}, "redirect_uri": {d.Redirect}, "response_type": {"code"}, "access_type": {"offline"}, "prompt": {"consent"}, "scope": {"https://www.googleapis.com/auth/drive.file"}}
	return map[string]string{"url": "https://accounts.google.com/o/oauth2/v2/auth?" + params.Encode()}, nil
}
func (d driveConfig) exchange(ctx context.Context, params url.Values) (string, string, error) {
	params.Set("client_id", d.ID)
	params.Set("client_secret", d.Secret)
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/token", strings.NewReader(params.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return "", "", e
	}
	defer res.Body.Close()
	var body struct {
		Error   string `json:"error"`
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 32768)).Decode(&body) != nil {
		return "", "", bad
	}
	if res.StatusCode == 400 && body.Error == "invalid_grant" {
		return "", "", driveRevoked
	}
	if res.StatusCode != 200 || body.Access == "" {
		return "", "", bad
	}
	return body.Access, body.Refresh, nil
}
func (s *Server) driveCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	fail := func() { http.Error(w, "授权失败或已过期，请回面板重新连接", 400) }
	c, e := r.Cookie("__Host-fcp-drive")
	d, err := s.driveSettings(r.Context())
	if e != nil || err != nil || !d.enabled() || d.Redirect != "https://"+r.Host+drivePath {
		fail()
		return
	}
	q := r.URL.Query()
	tag, e := s.DB.Exec(r.Context(), "DELETE FROM drive_flow WHERE state=$1 AND proof=$2 AND expires>$3", q.Get("state"), d.flowProof(c.Value), time.Now().Unix())
	if e != nil || tag.RowsAffected() != 1 || q.Get("code") == "" {
		fail()
		return
	}
	access, refresh, e := d.exchange(r.Context(), url.Values{"code": {q.Get("code")}, "grant_type": {"authorization_code"}, "redirect_uri": {d.Redirect}})
	if e != nil || refresh == "" {
		fail()
		return
	}
	email, err := driveAccount(r.Context(), access)
	if err != nil {
		fail()
		return
	}
	tx, e := s.DB.Begin(r.Context())
	if e != nil {
		fail()
		return
	}
	defer tx.Rollback(r.Context())
	if _, e = tx.Exec(r.Context(), "LOCK TABLE drive_credentials IN SHARE MODE"); e != nil {
		fail()
		return
	}
	current, err := s.readDrive(r.Context(), tx)
	if err != nil || current != d {
		fail()
		return
	}
	_, e = tx.Exec(r.Context(), "INSERT INTO drive_link(token,email) VALUES($1,$2) ON CONFLICT(singleton) DO UPDATE SET token=excluded.token,email=excluded.email,expired=false,local_auth=false", s.driveBox().Seal(nil, nil, []byte(refresh), nil), email)
	if e == nil {
		e = tx.Commit(r.Context())
	}
	if e != nil {
		fail()
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "__Host-fcp-drive", Path: "/", HttpOnly: true, Secure: true, MaxAge: -1, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/#/console/backups", 303)
}

var remoteID = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,35}$")
var bucketTarget = regexp.MustCompile("^cloud:([1-9][0-9]{0,16}):([a-z0-9-]{2,48}):([a-z0-9][a-z0-9-]{1,61}[a-z0-9])$")

func aliases() []string {
	names := []string{}
	for _, n := range strings.Split(os.Getenv("FCP_BACKUP_REMOTES"), ",") {
		if remoteID.MatchString(n) {
			names = append(names, n)
		}
	}
	return names
}
func (s *Server) remote(ctx context.Context, target string) ([]string, string, error) {
	env := []string{"PATH=" + os.Getenv("PATH"), "RCLONE_CONFIG=/dev/null"}
	root := "vault:FastCat/Backups/"
	if target == "drive" {
		access, _, e := s.driveAccess(ctx)
		if e != nil {
			return nil, "", bad
		}
		raw, _ := json.Marshal(map[string]string{"access_token": access, "token_type": "Bearer"})
		return append(env, "RCLONE_CONFIG_VAULT_TYPE=drive", "RCLONE_CONFIG_VAULT_SCOPE=drive.file", "RCLONE_CONFIG_VAULT_TOKEN="+string(raw)), root, nil
	}
	if m := bucketTarget.FindStringSubmatch(target); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		provider, k, v, e := clouddesk.BackupKeys(ctx, s.DB, s.Key.Seed(), n)
		if e != nil {
			return nil, "", bad
		}
		vendor, host := "Alibaba", "oss-"+m[2]+".aliyuncs.com"
		if provider == "tencent" {
			vendor, host = "TencentCOS", "cos."+m[2]+".myqcloud.com"
		}
		return append(env, "RCLONE_CONFIG_VAULT_TYPE=s3", "RCLONE_CONFIG_VAULT_PROVIDER="+vendor, "RCLONE_CONFIG_VAULT_REGION="+m[2], "RCLONE_CONFIG_VAULT_ENDPOINT=https://"+host, "RCLONE_CONFIG_VAULT_ACCESS_KEY_ID="+k, "RCLONE_CONFIG_VAULT_SECRET_ACCESS_KEY="+v, "RCLONE_CONFIG_VAULT_NO_CHECK_BUCKET=true"), "vault:" + m[3] + "/FastCat/Backups/", nil
	}
	for _, n := range aliases() {
		if target == "remote:"+n && os.Getenv("FCP_RCLONE_CONFIG") != "" {
			return []string{env[0], "RCLONE_CONFIG=" + os.Getenv("FCP_RCLONE_CONFIG")}, n + ":FastCat/Backups/", nil
		}
	}
	return nil, "", bad
}
func (s *Server) vaultTransfer(ctx context.Context, target, key, sum string, remove bool) error {
	env, root, e := s.remote(ctx, target)
	if e != nil {
		return vaultError("存储授权不可用，请检查账号或重新授权")
	}
	obj := root + "fastcat-" + key + ".dump.age"
	run := func(out io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, "rclone", append([]string{"--retries", "1", "--low-level-retries", "3", "--timeout", "60s"}, args...)...)
		cmd.Env = env
		cmd.Stdout = out
		return cmd.Run()
	}
	if remove {
		return run(nil, "deletefile", obj)
	}
	for i := 0; i <= 3; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i*i) * time.Second):
			}
		}
		if run(nil, "copyto", vaultPath(key), obj) != nil {
			continue
		}
		h := sha256.New()
		if run(h, "cat", obj) == nil && hex.EncodeToString(h.Sum(nil)) == sum {
			return nil
		}
	}
	return vaultError("云端上传或回读校验失败，请检查存储权限和配额")
}
