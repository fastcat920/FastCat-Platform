package control

import (
	"context"
	_ "embed"
	"log"
	"regexp"
	"strconv"
	"sync"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/devicegeo"
)

//go:embed device_profile.sql
var deviceSchema string
var systemVersion = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,3}$`)

type deviceReport struct {
	platform, os, version string
	build                 int64
}

func reportedDevice(q *request) deviceReport {
	h := q.r.Header
	d := deviceReport{platform: reportedPlatform(q)}
	if os := h.Get("X-FCP-OS-Version"); systemVersion.MatchString(os) {
		d.os = os
	}
	v := h.Get("X-FCP-Version")
	if n, err := strconv.ParseInt(h.Get("X-FCP-Build"), 10, 64); err == nil && n > 0 && n <= 2100000000 && annVersionPattern.MatchString(v) {
		d.version, d.build = v, n
	}
	return d
}

// Deduplicate foreground polling without creating a per-request analytics write.
// The cache is bounded and keyed by the authenticated session, never an IP.
type reportGate struct {
	mu          sync.Mutex
	lastWarning int64
	reports     map[string]deviceStamp
}
type deviceStamp struct {
	deviceReport
	at int64
}

func (g *reportGate) due(key string, d deviceReport, now int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if old, ok := g.reports[key]; ok && now >= old.at && now-old.at < 60 && now/3600 == old.at/3600 && old.deviceReport == d {
		return false
	}
	if g.reports == nil || len(g.reports) >= 65536 {
		g.reports = make(map[string]deviceStamp)
	}
	g.reports[key] = deviceStamp{d, now}
	return true
}
func (s *Server) recordDevice(q *request) {
	now := time.Now().Unix()
	d := reportedDevice(q)
	if !s.deviceReports.due(q.token, d, now) {
		return
	}
	// No change to authentication on a statistics failure. Never copy metadata
	// between two logins, even when they share a device public key.
	var location any
	if s.DeviceGeo != nil {
		if peer := s.DeviceProxies.Source(q.r); peer.IsValid() {
			if place, ok := s.DeviceGeo.Lookup(peer); ok {
				zh, en := place.Labels()
				location = struct {
					devicegeo.Place
					Label   string `json:"label"`
					LabelEN string `json:"label_en"`
				}{place, zh, en}
			}
		}
	}
	// Lock the matching registration/session while recording so a concurrent
	// revocation cannot recreate a forgotten profile after its cleanup trigger.
	// Keep the last pre-tunnel observation during a grant. A grant can outlive
	// its QUIC connection, so this conservative window can defer a refresh.
	ctx, cancel := context.WithTimeout(q, 500*time.Millisecond)
	defer cancel()
	_, err := s.DB.Exec(ctx, `WITH data AS (
   SELECT d.id,s.digest,CASE WHEN $8::jsonb IS NOT NULL AND NOT EXISTS(
     SELECT FROM grants WHERE session_digest=s.digest AND expires>$7
   ) THEN $8::jsonb END AS network
   FROM devices d JOIN sessions s ON s.device_id=d.id
   WHERE d.id=$1 AND s.digest=$2 AND NOT d.revoked AND NOT s.revoked AND s.expires>$7
   FOR SHARE OF d,s
 )
 INSERT INTO device_profiles AS p(device_id,session_digest,platform,os_version,version,build,seen,network,located_at)
 SELECT id,digest,$3,$4,$5,$6,$7,network,CASE WHEN network IS NULL THEN 0::bigint ELSE $7 END FROM data
 ON CONFLICT(device_id) DO UPDATE SET session_digest=$2,seen=$7,
    platform=CASE WHEN p.session_digest=$2 AND $3='' THEN p.platform ELSE $3 END,
    os_version=CASE WHEN p.session_digest=$2 AND $4='' THEN p.os_version ELSE $4 END,
    version=CASE WHEN p.session_digest=$2 AND $5='' THEN p.version ELSE $5 END,
    build=CASE WHEN p.session_digest=$2 AND $6=0 THEN p.build ELSE $6 END,
    network=CASE WHEN p.session_digest=$2 AND excluded.network IS NULL THEN p.network ELSE excluded.network END,
    located_at=CASE WHEN p.session_digest=$2 AND excluded.network IS NULL THEN p.located_at ELSE excluded.located_at END
    WHERE p.seen<=$7`, q.device, q.token, d.platform, d.os, d.version, d.build, now, location)
	if err != nil {
		gate := &s.deviceReports
		gate.mu.Lock()
		delete(gate.reports, q.token)
		if now-gate.lastWarning > 60 && q.Err() == nil {
			log.Print("device activity sample unavailable")
			gate.lastWarning = now
		}
		gate.mu.Unlock()
	}
}

// Only a signed lifecycle event may renew foreground presence. Background
// sync, web sessions and a grant alone are not proof of an open app.
func (s *Server) devicePresence(q *request) (any, error) {
	var v struct {
		Foreground *bool `json:"foreground"`
		At         int64 `json:"at_ms"`
	}
	now := time.Now()
	if q.decode(&v) != nil || v.Foreground == nil || v.At < now.UnixMilli()-90000 || v.At > now.UnixMilli()+90000 {
		return nil, bad
	}
	// The device timestamp orders signals within one login. Only the server
	// clock determines how long that login can be shown as online.
	_, err := s.DB.Exec(q, `UPDATE sessions
 SET foreground=$3,presence_at=floor(extract(epoch FROM now()))::bigint,presence_seq=$4
 WHERE digest=$1 AND device_id=$2 AND NOT revoked AND expires>extract(epoch FROM now())
 AND presence_seq<$4`, q.token, q.device, *v.Foreground, v.At)
	return api.Result{OK: true}, err
}
