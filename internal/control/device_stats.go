package control

import (
	"context"
	_ "embed"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

//go:embed device_stats.sql
var deviceStatsSQL string

func devicePlatformFilter(p string) bool {
	switch p {
	case "", "ios", "tvos", "macos", "android", "windows", "linux", "unknown":
		return true
	}
	return false
}

// Periodic counts are read-only. Keep searches and any page exposing
// individual members in the audit trail. Access denial is logged earlier.
func (q *request) deviceSummaryPoll() bool {
	switch q.r.Pattern {
	case "POST /v1/admin/device-trends":
		return true
	case "POST /v1/admin/device-stats":
		var f api.DeviceStatsFilter
		if q.decode(&f) != nil || f.Value != "" || f.Query != "" {
			return false
		}
		switch f.Group {
		case "platform", "version", "country", "region", "isp":
			return true
		}
	}
	return false
}
func (s *Server) deviceStats(q *request) (any, error) {
	var f api.DeviceStatsFilter
	if q.decode(&f) != nil || f.Page < 1 || f.Page > 1000000 || len(f.Value) > 500 || len([]rune(f.Query)) > 100 {
		return nil, bad
	}
	switch f.Group {
	case "devices":
		if f.Value != "" {
			return nil, bad
		}
	case "platform", "version", "country", "region", "isp":
	default:
		return nil, bad
	}
	switch f.State {
	case "", "online", "offline":
	case "removed":
		if f.Group != "devices" || f.VPNState != "" {
			return nil, bad
		}
	// Accept previous panel filters until the old page is reloaded.
	case "signed_in", "active":
	case "unknown":
		if f.VPNState != "" {
			return nil, bad
		}
		f.State, f.VPNState = "", "unknown"
	default:
		return nil, bad
	}
	switch f.VPNState {
	case "", "online", "offline", "unknown":
	default:
		return nil, bad
	}
	if !devicePlatformFilter(f.Platform) {
		return nil, bad
	}
	var result api.DeviceStats
	if s.DeviceGeo != nil {
		result.Database = s.DeviceGeo.Revision()
	}
	ctx, cancel := context.WithTimeout(q, 8*time.Second)
	defer cancel()
	err := s.DB.QueryRow(ctx, deviceStatsSQL, f.Group, f.Value, f.Platform, f.State, strings.TrimSpace(f.Query), (f.Page-1)*30, f.VPNState).Scan(
		&result.At, &result.Users, &result.Devices, &result.SignedIn, &result.ActiveUsers, &result.OnlineUsers, &result.OnlineDevices,
		&result.VPNUsers, &result.VPNDevices, &result.Unknown, &result.Located, &result.Total, &result.Groups, &result.Rows)
	return result, err
}
