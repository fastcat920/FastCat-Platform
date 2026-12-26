package control

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type announcementTarget struct {
	Segment  string   `json:"segment,omitempty"`
	Plans    []string `json:"plans,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
	From     string   `json:"minVersion,omitempty"`
	Until    string   `json:"maxVersion,omitempty"`
	MinBuild int64    `json:"minBuild,omitempty"`
	MaxBuild int64    `json:"maxBuild,omitempty"`
}

var annVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})(\.(0|[1-9][0-9]{0,7})){2}$`)

func versionParts(v string) []int {
	var parts []int
	for _, field := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(field)
		parts = append(parts, n)
	}
	return parts
}
func (p announcementOptions) validateTarget() bool {
	if !slices.Contains([]string{"", "active", "expired", "new"}, p.Segment) {
		return false
	}
	for _, ids := range [][]string{p.Plans, p.Groups, p.Nodes} {
		if len(ids) > 100 || !uniqueValues(ids) {
			return false
		}
		for _, id := range ids {
			if !shortName.MatchString(id) {
				return false
			}
		}
	}
	for _, v := range []string{p.From, p.Until} {
		if v != "" && !annVersionPattern.MatchString(v) {
			return false
		}
	}
	if p.From != "" && p.Until != "" && slices.Compare(versionParts(p.From), versionParts(p.Until)) > 0 {
		return false
	}
	if p.MinBuild < 0 || p.MaxBuild < 0 || p.MaxBuild > 2100000000 || p.MinBuild > 2100000000 || p.MaxBuild > 0 && p.MinBuild > p.MaxBuild {
		return false
	}
	if (p.From != "" || p.Until != "" || p.MaxBuild > 0 || p.MinBuild > 0) && (!p.App || p.Member || p.Site) {
		return false
	}
	return !p.Site || (len(p.Plans)+len(p.Groups)+len(p.Nodes) == 0 && p.Segment == "")
}
func (p announcementOptions) refs(ctx context.Context, tx pgx.Tx) error {
	for _, v := range []struct {
		ids   []string
		table string
	}{{p.Plans, "plans"}, {p.Groups, "access_groups"}, {p.Nodes, "lines"}} {
		if len(v.ids) == 0 {
			continue
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM (SELECT id FROM "+v.table+" WHERE id=ANY($1::text[]) FOR KEY SHARE) AS targets", v.ids).Scan(&n); err != nil {
			return err
		}
		if n != len(v.ids) {
			return bad
		}
	}
	return nil
}
func (s *Server) announcementTargets(m *http.ServeMux) {
	m.HandleFunc("GET /v1/admin/announcements/options", s.wrap(s.announcementOptions, "admin"))
	m.HandleFunc("POST /v1/admin/announcements/distribution", s.wrap(s.announcementDistribution, "admin"))
	m.HandleFunc("POST /v1/admin/announcements/preview", s.wrap(s.announcementPreview, "admin"))
}
func (s *Server) announcementOptions(q *request) (any, error) {
	var raw json.RawMessage
	err := s.DB.QueryRow(q, `SELECT jsonb_build_object(
 'plans', coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY display_rank,name,id) FROM plans),'[]'::jsonb),
 'groups',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY name,id) FROM access_groups),'[]'::jsonb),
 'nodes',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'name',name) ORDER BY display_rank,name,id) FROM lines),'[]'::jsonb))`).Scan(&raw)
	return raw, err
}

// Return the effective channel policy without exposing recipient settings or addresses.
func (s *Server) announcementDistribution(q *request) (any, error) {
	var p announcementOptions
	if q.decode(&p) != nil {
		return nil, bad
	}
	a := announcement{ID: "preview", Title: "preview", Body: "preview", Policy: p}
	if !a.normalize() {
		return nil, bad
	}
	p = a.Policy
	kind := "announcement." + p.Level
	r, _, e := readNoticeRule(q, s.DB, kind)
	if e != nil {
		return nil, e
	}
	effective := p.delivery(r)
	if !r.Enabled || (!p.Member && !p.App) {
		effective.Channels = []string{}
	}
	return map[string]any{"enabled": r.Enabled, "saved": r.saved, "channels": effective.Channels, "mode": effective.Mode, "delay": effective.Delay}, nil
}
func (s *Server) announcementPreview(q *request) (any, error) {
	var policy announcementOptions
	if q.decode(&policy) != nil {
		return nil, bad
	}
	a := announcement{ID: "preview", Title: "preview", Body: "preview", Policy: policy}
	if !a.normalize() {
		return nil, bad
	}
	var v struct {
		Accounts  int `json:"accounts"`
		Devices   int `json:"devices"`
		Endpoints int `json:"endpoints"`
	}
	err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if err := a.Policy.refs(q, tx); err != nil {
			return err
		}
		return tx.QueryRow(q, `WITH members AS MATERIALIZED(
 SELECT id FROM accounts WHERE closed_at=0 AND NOT suspended AND ann_recipient($1,id,$2)
 )
 SELECT (SELECT count(*) FROM members),
 (SELECT count(*) FROM members m JOIN devices d ON d.account_id=m.id WHERE ann_device($1,m.id,d.id,$2)),
 (SELECT count(*) FROM members m WHERE EXISTS(SELECT FROM ann_endpoints($1,m.id,$2)))`, a.Policy, time.Now().Unix()).Scan(&v.Accounts, &v.Devices, &v.Endpoints)
	})
	return v, err
}

// The version is a compatibility hint, never a credential. The session and
// the device binding are authenticated independently by the account API.
func (s *Server) recordAnnClient(q *request, endpoint, platform string, now int64) error {
	version := q.r.Header.Get("X-FCP-Version")
	build, err := strconv.ParseInt(q.r.Header.Get("X-FCP-Build"), 10, 64)
	if version != "" && !annVersionPattern.MatchString(version) {
		version = ""
	}
	if err != nil || build < 1 || build > 2100000000 {
		build = 0
	}
	_, err = s.DB.Exec(q, `INSERT INTO announcement_devices(device_id,session_digest,endpoint,platform,last_seen,version,build)
 VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(device_id) DO UPDATE SET session_digest=excluded.session_digest,endpoint=excluded.endpoint,platform=excluded.platform,
 last_seen=excluded.last_seen,version=excluded.version,build=excluded.build
 WHERE announcement_devices.last_seen+12<=excluded.last_seen OR announcement_devices.session_digest<>excluded.session_digest
 OR announcement_devices.build<>excluded.build OR announcement_devices.version<>excluded.version OR announcement_devices.platform<>excluded.platform`, q.device, q.token, endpoint, platform, now, version, build)
	return err
}
