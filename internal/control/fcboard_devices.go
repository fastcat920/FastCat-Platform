package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
)

func fcDGFail(w http.ResponseWriter, status int, code, msg string) {
	fcJSON(w, status, map[string]any{"success": false, "code": code, "message": msg})
}
func fcDGOK(w http.ResponseWriter, data map[string]any) {
	fcJSON(w, 200, map[string]any{"success": true, "data": data})
}
func fcLimit(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
func fcWhen(n int64) any {
	if n <= 0 {
		return nil
	}
	return time.Unix(n, 0).UTC().Format(time.RFC3339)
}
func fcDGDevice(d FCGatewayDevice, current, online bool) map[string]any {
	return map[string]any{"id": d.ID, "is_current": current, "status": d.Status, "device_name": d.Name, "platform": d.Platform,
		"app_version": d.Version, "os_version": d.OS, "created_at": fcWhen(d.Created), "last_seen_at": fcWhen(d.Seen),
		"revoked_at": fcWhen(d.Removed), "revoked_by": "", "is_online": online, "last_ip": "", "last_ip_region": "", "last_ip_isp": ""}
}

func (s *Server) fcGatewayLogin(w http.ResponseWriter, r *http.Request) {
	if !s.FCBoard.hasGateway() {
		w.WriteHeader(404)
		return
	}
	if !s.rate(r) {
		fcFailure(w, 429, "请求过于频繁")
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Device   string `json:"device_id"`
		Name     string `json:"device_name"`
		Platform string `json:"platform"`
		Version  string `json:"app_version"`
		OS       string `json:"os_version"`
	}
	// Older builds send extra metadata, including build_number and device_info.
	// Ignore this display information, but reject duplicated keys.
	const size = 16 << 10
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, size))
	if e != nil {
		fcFailure(w, 400, "请求过长")
		return
	}
	if _, e = strictjson.Value(body, size); e != nil || json.Unmarshal(body, &req) != nil {
		fcFailure(w, 400, "请求格式错误")
		return
	}
	req.Device = strings.TrimSpace(req.Device)
	d := FCGatewayDevice{Name: strings.TrimSpace(req.Name), Platform: strings.ToLower(strings.TrimSpace(req.Platform)), Version: req.Version, OS: req.OS, Status: "active"}
	if email(req.Email) == "" || len(req.Password) == 0 || len(req.Password) > 72 || !fcDeviceMetadata(d) || req.Device == "" || !fcText(req.Device, 512) {
		fcDGFail(w, 400, "INVALID_LOGIN", "请输入邮箱、密码和设备信息")
		return
	}
	if d.Name == "" {
		d.Name = "Unknown device"
	}
	if d.Platform == "" {
		d.Platform = "unknown"
	}
	ctx := r.Context()
	uid, secret, e := s.checkAccountPassword(ctx, email(req.Email), req.Password, true)
	if e != nil {
		if !errors.Is(e, unauthorized) {
			fcFailure(w, 503, "暂时无法登录")
			return
		}
		fcDGFail(w, 401, "INVALID_CREDENTIALS", "邮箱或密码错误")
		return
	}
	d.Hash = s.FCBoard.gatewayHash("device", req.Device)
	var entropy [32]byte
	rand.Read(entropy[:])
	token := "dg_" + hex.EncodeToString(entropy[:])
	v := FCGatewaySession{Digest: s.FCBoard.gatewayHash("session", token)}
	var limit, occupied int
	e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT p.device_limit FROM accounts a JOIN account_plans p ON p.account_id=a.id
        JOIN fcboard_users f ON f.account_id=a.id WHERE a.id=$1 AND a.secret=$2 AND NOT a.suspended AND a.closed_at=0 FOR UPDATE OF a`, uid, secret).Scan(&limit); err != nil {
			return err
		}
		return s.fcDGAdmit(ctx, tx, uid, &d, v, limit, &occupied, true)
	})
	if e != nil {
		var failure api.Error
		if errors.As(e, &failure) && failure.Code == "device_limit" {
			fcJSON(w, 409, map[string]any{"success": false, "code": "DEVICE_LIMIT_EXCEEDED", "message": "设备名额已满，请先在会员中心移除不再使用的设备",
				"data": map[string]any{"active_count": occupied, "device_limit": fcLimit(limit)}})
		} else {
			fcFailure(w, 503, "暂时无法登录")
		}
		return
	}
	auth := "Bearer " + token
	fcDGOK(w, map[string]any{"gateway_urls": legacyAt(r).Gateways, "auth_data": auth, "token": auth, "device": fcDGDevice(d, true, true), "device_limit": fcLimit(limit), "device_policy": "strict"})
}

func (s *Server) fcGatewayRequest(w http.ResponseWriter, r *http.Request, path string, a fcAccount, auth string) {
	ctx := r.Context()
	if !s.FCBoard.hasGateway() {
		w.WriteHeader(404)
		return
	}
	var current string
	err := s.DB.QueryRow(ctx, `SELECT device_ref FROM fcboard_sessions WHERE digest=$1 AND account_id=$2
  AND gateway AND NOT revoked AND exchanged_at IS NULL AND expires>extract(epoch FROM now())`, auth, a.ID).Scan(&current)
	if err != nil {
		fcSessionFailure(w, err)
		return
	}
	switch {
	case path == "logout" && r.Method == "POST" || strings.HasPrefix(path, "devices/") && r.Method == "DELETE":
		key := strings.TrimPrefix(path, "devices/")
		err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if _, e := tx.Exec(ctx, "SELECT 1 FROM accounts WHERE id=$1 FOR UPDATE", a.ID); e != nil {
				return e
			}
			var slot string
			// Only a current, valid gateway credential can remove a legacy
			// registration. A stale logout cannot revoke its replacement.
			e := tx.QueryRow(ctx, `SELECT g.device_id FROM fcboard_gateway_devices g JOIN fcboard_sessions l USING(account_id)
         WHERE g.account_id=$1 AND l.digest=$2 AND l.gateway AND NOT l.revoked AND l.expires>extract(epoch FROM now())
         AND CASE WHEN $3 THEN g.device_id=l.device_ref ELSE g.legacy_id=$4 END`, a.ID, auth, path == "logout", key).Scan(&slot)
			if e != nil {
				return e
			}
			source := "member"
			if path == "logout" {
				source = "logout"
			}
			return revokeRegistration(ctx, tx, a.ID, slot, source)
		})
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, forbidden) {
			fcDGFail(w, 404, "DEVICE_NOT_FOUND", "请在会员中心管理新版设备")
			return
		}
		if err != nil {
			fcFailure(w, 503, "移除失败")
			return
		}
		fcDGOK(w, map[string]any{})
		return
	case path == "devices/heartbeat" && r.Method == "POST":
		now := time.Now().Unix()
		tag, e := s.DB.Exec(ctx, `WITH live AS (
      UPDATE sessions SET foreground=true,presence_at=$3 WHERE digest=$1 AND device_id=$2 AND NOT revoked AND expires>$3 RETURNING device_id)
      UPDATE devices d SET last_seen=$3 FROM live l WHERE l.device_id=d.id AND NOT d.revoked`, fcReservation+auth, current, now)
		if e != nil {
			fcFailure(w, 503, "同步失败")
			return
		}
		if tag.RowsAffected() != 1 {
			fcDGFail(w, 401, "DEVICE_SESSION_INVALID", "请重新登录")
			return
		}
	case path == "service-status" && r.Method == "GET":
		fcDGOK(w, map[string]any{"checked_at": fcWhen(time.Now().Unix()), "source_gateway": "", "healthy_count": 0, "total_count": 0, "backends": []any{}})
		return
	case path == "devices" && r.Method == "GET":
	default:
		fcDGFail(w, 405, "METHOD_NOT_ALLOWED", "不支持的请求")
		return
	}
	rows, e := s.DB.Query(ctx, `SELECT coalesce(g.legacy_id,d.id),d.name,d.platform,d.version,d.os_version,d.device_state,
    d.activity,coalesce(g.created,d.activity),d.removed_at,d.id=$2 FROM device_roster d
    LEFT JOIN fcboard_gateway_devices g ON g.device_id=d.id AND g.account_id=d.account_id
    WHERE d.account_id=$1 AND (NOT $3 OR d.id=$2) ORDER BY d.id=$2 DESC,d.device_state='online' DESC,d.activity DESC,d.id`,
		a.ID, current, path == "devices/heartbeat")
	if e != nil {
		fcFailure(w, 503, "同步失败")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	active := 0
	for rows.Next() {
		var d FCGatewayDevice
		var state string
		var self bool
		if e := rows.Scan(&d.ID, &d.Name, &d.Platform, &d.Version, &d.OS, &state, &d.Seen, &d.Created, &d.Removed, &self); e != nil {
			fcFailure(w, 503, "同步失败")
			return
		}
		d.Status = "revoked"
		if state != "removed" {
			active++
			d.Status = "active"
		}
		items = append(items, fcDGDevice(d, self, state == "online"))
	}
	if rows.Err() != nil {
		fcFailure(w, 503, "同步失败")
		return
	}
	if path == "devices/heartbeat" {
		if len(items) != 1 {
			fcFailure(w, 503, "设备状态暂时不可用")
			return
		}
		if active == 0 {
			fcDGFail(w, 401, "DEVICE_SESSION_INVALID", "请重新登录")
			return
		}
		fcDGOK(w, map[string]any{"device": items[0], "device_policy": "strict"})
		return
	}
	fcDGOK(w, map[string]any{"devices": items, "active_count": active, "device_limit": fcLimit(a.Devices)})
}

// Always called with the account locked. QR approval must never evict a
// signed-in device if a copied identifier is presented.
func (s *Server) fcDGAdmit(ctx context.Context, tx pgx.Tx, uid string, d *FCGatewayDevice, v FCGatewaySession, limit int, occupied *int, allowRotate bool) error {
	var slot string
	var active bool
	err := tx.QueryRow(ctx, `SELECT m.device_id,m.legacy_id,m.created,EXISTS(SELECT FROM active_devices a WHERE a.id=m.device_id)
       FROM fcboard_gateway_devices m WHERE m.account_id=$1 AND m.device_hash=$2`, uid, d.Hash).Scan(&slot, &d.ID, &d.Created, &active)
	fresh := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !fresh {
		return err
	}
	if active && !allowRotate {
		return conflict
	}
	if !active {
		if err = requireDeviceSlot(ctx, tx, uid, limit); err != nil {
			var failure api.Error
			if errors.As(err, &failure) && failure.Code == "device_limit" {
				if e := tx.QueryRow(ctx, "SELECT count(*) FROM active_devices WHERE account_id=$1", uid).Scan(occupied); e != nil {
					return e
				}
			}
			return err
		}
	}
	d.Seen = time.Now().Unix()
	v.Expires = min(s.FCBoard.Until, d.Seen+30*86400)
	if v.Digest == "" || v.Expires <= d.Seen {
		return unauthorized
	}
	if fresh {
		d.ID = "dev_" + id()[:24]
		d.Created = d.Seen
		slot = id()
		if err = fcCreateReservation(ctx, tx, uid, slot, *d, 0, false); err != nil {
			return err
		}
	} else {
		if _, err = tx.Exec(ctx, "UPDATE sessions SET revoked=true WHERE device_id=$1 AND NOT revoked", slot); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE devices SET name=$2,platform=$3,last_seen=$4,removed_at=0,removed_by='',revoked=false WHERE id=$1`, slot, d.Name, d.Platform, d.Seen); err != nil {
			return err
		}
	}
	return fcActivateReservation(ctx, tx, uid, slot, *d, v, true)
}
