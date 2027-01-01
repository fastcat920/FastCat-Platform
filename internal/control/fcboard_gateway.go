package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

// The gateway export only carries digests, never business credentials,
// subscription URLs, raw device IDs, IP addresses or encryption keys.
type FCBoardGateway struct {
	Users    []FCGatewayUser    `json:"users"`
	Devices  []FCGatewayDevice  `json:"devices"`
	Sessions []FCGatewaySession `json:"sessions"`
}
type FCGatewayUser struct {
	User     int64  `json:"user_id"`
	UUID     string `json:"uuid"`
	Devices  int    `json:"device_limit"`
	Override *int   `json:"device_limit_override"`
}
type FCGatewayDevice struct {
	User     int64  `json:"user_id"`
	ID       string `json:"id"`
	Hash     string `json:"device_id_hash"`
	Name     string `json:"device_name"`
	Platform string `json:"platform"`
	Version  string `json:"app_version"`
	OS       string `json:"os_version"`
	Status   string `json:"status"`
	Created  int64  `json:"created_at"`
	Seen     int64  `json:"last_seen_at"`
	Removed  int64  `json:"revoked_at"`
}
type FCGatewaySession struct {
	User    int64  `json:"user_id"`
	Device  string `json:"device_id"`
	Digest  string `json:"token_hash"`
	Sub     string `json:"subscribe_token_hash"`
	Status  string `json:"status"`
	Expires int64  `json:"expires_at"`
}

func (b *FCBoardBridge) hasGateway() bool {
	return b.enabled() && len(b.GatewayKey) >= 32 && !hmac.Equal(b.Key, b.GatewayKey)
}
func (b *FCBoardBridge) gatewayHash(scope, value string) string {
	if !b.hasGateway() || value == "" {
		return ""
	}
	m := hmac.New(sha256.New, b.GatewayKey)
	m.Write([]byte(scope + "\x00" + value))
	return hex.EncodeToString(m.Sum(nil))
}
func (b *FCBoardBridge) legacyDigest(raw string) (string, bool) {
	if len(raw) > 7 && strings.EqualFold(raw[:7], "Bearer ") {
		raw = raw[7:]
	}
	if strings.HasPrefix(raw, "dg_") {
		return b.gatewayHash("session", raw), true
	}
	if strings.HasPrefix(raw, "sub_") || len(raw) < 32 || strings.ContainsAny(raw, " \t\r\n") {
		return "", false
	}
	return api.Hash([]byte(raw)), false
}
func fcText(v string, n int) bool {
	return len(v) <= n && utf8.ValidString(v) && strings.IndexFunc(v, unicode.IsControl) < 0
}
func fcDeviceMetadata(d FCGatewayDevice) bool {
	return fcText(d.Name, 120) && fcText(d.Platform, 48) && fcText(d.OS, 120) && fcText(d.Version, 96)
}

func (job *fcImport) importGateway() error {
	g := job.data.Gateway
	if g == nil {
		return nil
	}
	if (!job.bridge.hasGateway() && !job.bridge.dataOnly()) || g.Users == nil || g.Devices == nil || g.Sessions == nil || job.data.Rights == nil {
		job.report.issue(0, "gateway_scope_incomplete")
		return nil
	}
	// Match the verified UUID as well as the imported numeric identity. Neither
	// a recycled email address nor a cached device is evidence of ownership.
	users := map[int64]FCBoardUser{}
	for _, u := range job.data.Users {
		users[u.ID] = u
	}
	members := map[int64]FCBoardEntitlement{}
	for _, v := range job.data.Rights.Members {
		members[v.User] = v
	}
	caps := map[int64]int{}
	for _, guser := range g.Users {
		n := guser.User
		u, ok := users[n]
		_, dup := caps[n]
		v, entitled := members[n]
		if dup || !ok || !entitled || u.UUID == "" || u.UUID != guser.UUID || u.Deleted != 0 || guser.Devices < 0 || guser.Devices > 200 {
			job.report.issue(n, "gateway_identity_or_limit")
			continue
		}
		limit := guser.Devices
		if guser.Override != nil {
			limit = *guser.Override
			if limit < 0 || limit > 200 || v.Independent && v.Devices != limit {
				job.report.issue(n, "gateway_override_conflict")
				continue
			}
			job.report.DeviceOverrides++
		} else if !job.bridge.dataOnly() && v.Plan != 0 && v.Devices != limit {
			job.report.issue(n, "gateway_cached_limit_mismatch")
			continue
		}
		caps[n] = limit
		if !v.Independent && (guser.Override != nil || v.Plan == 0) {
			if _, err := job.tx.Exec(job, "UPDATE accounts SET held_devices=$2 WHERE id=$1", job.accounts[n], limit); err != nil {
				return err
			}
		}
	}
	byDevice := map[string]FCGatewayDevice{}
	known := map[[2]string]bool{}
	for _, d := range g.Devices {
		_, ok := caps[d.User]
		key := [2]string{job.accounts[d.User], d.Hash}
		if known[key] || !ok || !fcName.MatchString(d.ID) || !strings.HasPrefix(d.ID, "dev_") || byDevice[d.ID].ID != "" || !fcHash.MatchString(d.Hash) || !fcDeviceMetadata(d) ||
			d.Created <= 0 || d.Seen < d.Created || d.Seen > job.data.Captured || d.Removed < 0 || d.Removed > job.data.Captured ||
			d.Status != "active" && d.Status != "revoked" && d.Status != "expired" || d.Status == "active" && d.Removed != 0 {
			job.report.issue(d.User, "gateway_invalid_device")
			continue
		}
		byDevice[d.ID] = d
		known[key] = true
	}
	active := map[string]FCGatewaySession{}
	used := map[string]bool{}
	now := time.Now().Unix()
	for _, v := range g.Sessions {
		d, ok := byDevice[v.Device]
		u := users[v.User]
		if !ok || v.User != d.User || !fcHash.MatchString(v.Digest) || !fcHash.MatchString(v.Sub) || v.Digest == v.Sub || used[v.Digest] || used[v.Sub] ||
			v.Status != "active" && v.Status != "revoked" && v.Status != "expired" || v.Expires <= 0 {
			job.report.issue(v.User, "gateway_invalid_session")
			continue
		}
		used[v.Digest] = true
		used[v.Sub] = true
		if u.Admin || u.Staff || u.Banned || v.Status != "active" || d.Status != "active" || v.Expires <= max(job.data.Captured, now) {
			job.report.Dropped++
			continue
		}
		// The old gateway expires only when both login and presence are stale.
		// Never silently import a live slot that the first sweep would eject.
		if d.Seen < job.data.Captured-30*86400 {
			job.report.issue(v.User, "gateway_idle_cleanup_required")
			continue
		}
		if active[v.Device].Device != "" {
			job.report.issue(v.User, "gateway_session_collision")
			continue
		}
		active[v.Device] = v
	}
	if len(job.report.Issues) != 0 {
		return nil
	}
	occupied := map[int64]int{}
	for _, d := range g.Devices {
		v, live := active[d.ID]
		removed := d.Removed
		if !live && removed == 0 {
			removed = d.Seen
		}
		uid := job.accounts[d.User]
		slot := id()
		// Restore the registration in two steps within this transaction.
		// A live INSERT represents a new login to fastcat_device_notice.
		// Staging it inactive prevents a notification for a historical event
		// without disabling triggers or touching any existing notifications.
		if err := fcCreateReservation(job, job.tx, uid, slot, d, removed, true); err != nil {
			return err
		}
		job.report.DeviceRows++
		if !live {
			continue
		}
		occupied[d.User]++
		if caps[d.User] > 0 && occupied[d.User] > caps[d.User] {
			job.report.issue(d.User, "gateway_over_capacity")
			continue
		}
		if _, err := job.tx.Exec(job, "UPDATE devices SET revoked=false,removed_at=0 WHERE id=$1 AND account_id=$2", slot, uid); err != nil {
			return err
		}
		v.Expires = min(v.Expires, job.bridge.Until)
		if err := fcActivateReservation(job, job.tx, uid, slot, d, v, false); err != nil {
			return err
		}
		job.report.DeviceSlots++
		job.report.Accepted++
	}
	return nil
}

const fcReservation = "fc-dg:"

func fcCreateReservation(ctx context.Context, tx pgx.Tx, uid, slot string, d FCGatewayDevice, removed int64, historical bool) error {
	// A reserved byte string can never parse as an X.509 device key. The native
	// authentication path only accepts a P-256 signature and SHA256 session ID.
	if _, e := tx.Exec(ctx, `INSERT INTO devices(id,account_id,name,public_key,platform,last_seen,revoked,removed_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, slot, uid, d.Name, []byte(fcReservation+slot), d.Platform, d.Seen, historical || removed > 0, removed); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, `INSERT INTO fcboard_gateway_devices(device_id,account_id,legacy_id,device_hash,created)
  VALUES($1,$2,$3,$4,$5)`, slot, uid, d.ID, d.Hash, d.Created)
	return e
}
func fcActivateReservation(ctx context.Context, tx pgx.Tx, uid, slot string, d FCGatewayDevice, v FCGatewaySession, foreground bool) error {
	if _, e := tx.Exec(ctx, `INSERT INTO fcboard_sessions(digest,account_id,expires,device_ref,gateway,gateway_sub)
   VALUES($1,$2,$3,$4,true,nullif($5,''))`, v.Digest, uid, v.Expires, slot, v.Sub); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, `INSERT INTO sessions(digest,device_id,expires,foreground,presence_at)
    VALUES($1,$2,$3,$4,$5)`, fcReservation+v.Digest, slot, v.Expires, foreground, d.Seen); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, `INSERT INTO device_profiles(device_id,session_digest,platform,version,os_version,seen)
  VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(device_id) DO UPDATE SET
  session_digest=excluded.session_digest,platform=excluded.platform,version=excluded.version,
  os_version=excluded.os_version,seen=excluded.seen,network=null,located_at=0`, slot, fcReservation+v.Digest, d.Platform, d.Version, d.OS, d.Seen)
	return e
}
