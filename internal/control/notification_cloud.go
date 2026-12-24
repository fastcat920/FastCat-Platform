package control

import (
	"context"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/clouddesk"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// All requests use the same cloud adapter as the console, and only its list
// operations. No network activity is initiated without a saved watch.
type cloudSample struct {
	Instance                                                                                                              string          `json:"id"`
	Name                                                                                                                  string          `json:"name"`
	Status                                                                                                                string          `json:"status"`
	Expires                                                                                                               json.RawMessage `json:"expires"`
	AddressId, ConfigId, AddressPoolId, HealthStatus, AvailableMode, ManualAvailableStatus, AvailableStatus, EnableStatus string
}

func cloudExpiry(data json.RawMessage) int64 {
	s := strings.Trim(string(data), "\" ")
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 {
			return n / 1000
		}
		return n
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02 15:04:05", "2006-01-02"} {
		if d, err := time.Parse(layout, s); err == nil {
			return d.Unix()
		}
	}
	return 0
}
func (w cloudWatch) source() string {
	return fmt.Sprintf("cloud/%d/%t/%s/%s", w.Account, w.GTM, w.Region, w.Project)
}
func (w cloudWatch) classify(action, label string, r cloudSample, before int64) incidentSignal {
	if w.GTM {
		id := r.ConfigId
		if action == "gtm.addresses" {
			id = r.AddressId
		}
		if action == "gtm.pools" {
			id = r.AddressPoolId
		}
		status := r.HealthStatus
		if r.AvailableMode == "manual" {
			status = r.ManualAvailableStatus
			if status == "" {
				status = r.AvailableStatus
			}
		}
		item := signal("gtm", action+"/"+id, label+" · "+id, id, status == "exceptional" || status == "unavailable" || status == "ok_alert")
		item.Unknown = id == "" || !item.Bad && status != "ok" && status != "ok_no_monitor" && status != "available"
		if r.EnableStatus == "disable" {
			item.Key = ""
		}
		return item
	}
	exp := cloudExpiry(r.Expires)
	state := strings.ToLower(r.Status)
	failed := state == "stopped" || state == "shutdown" || state == "error" || state == "failed" || state == "isolated" || state == "terminated" || state == "shutoff" || state == "expired" || exp > 0 && exp <= before
	name := r.Name
	if name == "" {
		name = r.Instance
	}
	x := signal("cloud", action+"/"+r.Instance, label+" · "+name, r.Instance, failed)
	x.Unknown = r.Instance == "" || !failed && state != "running" && state != "active"
	return x
}

func (s *Server) observeWatch(ctx context.Context, w cloudWatch, label string, now int64, m monitorSettings) error {
	actions := []string{"instances"}
	kind := "cloud"
	if w.GTM {
		actions = []string{"gtm.list", "gtm.pools", "gtm.addresses"}
		kind = "gtm"
	}
	read := func() ([]incidentSignal, error) {
		items := []incidentSignal{}
		for _, action := range actions {
			for page, n := 1, 0; ; page++ {
				if page > 50 {
					return nil, errors.New("monitor pagination limit")
				}
				body, _ := json.Marshal(map[string]any{"account_id": w.Account, "region": w.Region, "page": page, "project": w.Project})
				raw, err := clouddesk.Execute(ctx, s.DB, s.Key.Seed(), "system", action, body)
				if err != nil {
					return nil, err
				}
				var data struct {
					Items []cloudSample
					Total int
				}
				if json.Unmarshal(raw, &data) != nil || data.Items == nil {
					return nil, errors.New("monitor response")
				}
				for _, r := range data.Items {
					item := w.classify(action, label, r, now+m.Config.CloudDays*86400)
					if item.Key != "" {
						items = append(items, item)
					}
				}
				n += len(data.Items)
				if n >= data.Total {
					break
				}
				if len(data.Items) == 0 {
					return nil, errors.New("incomplete monitor page")
				}
			}
		}
		return items, nil
	}
	signals, err := read()
	probe := signal(kind, "poll", label+" · 巡检失败", strconv.FormatInt(w.Account, 10), err != nil)
	probe.Hold = 240
	// A failed poll must not close known incidents or disclose the API error.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if e := s.observeIncidents(recordCtx, w.source()+"/poll", []incidentSignal{probe}, now, m.Revision); e != nil {
		return e
	}
	if err != nil {
		return err
	}
	return s.observeIncidents(recordCtx, w.source(), signals, now, m.Revision)
}
func (s *Server) scanCloudNotices(ctx context.Context, now int64) error {
	m, err := s.monitorConfig(ctx)
	if err != nil {
		return err
	}
	var accounts []clouddesk.MonitorAccount
	if len(m.Config.Watches) > 0 {
		accounts, _, err = clouddesk.Monitors(ctx, s.DB, s.Key.Seed())
		if err != nil {
			return err
		}
	}
	active := []string{}
	for _, w := range m.Config.Watches {
		for _, a := range accounts {
			if a.ID != w.Account || !a.Enabled {
				continue
			}
			active = append(active, w.source(), w.source()+"/poll")
			s.notificationSchedule(ctx, w.source(), now, 300, func(ctx context.Context, ts int64) error {
				read, cancel := context.WithTimeout(ctx, 45*time.Second)
				defer cancel()
				return s.observeWatch(read, w, a.Name, ts, m)
			})
		}
	}
	_, err = s.DB.Exec(ctx, `UPDATE notification_incidents SET closed=$1 WHERE closed=0 AND source LIKE 'cloud/%'
 AND NOT(source=ANY($2::text[])) AND $3::bigint=(SELECT revision FROM notification_ops WHERE singleton)`, now, active, m.Revision)
	return err
}
func (s *Server) runNoticeCloud(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		s.notificationSchedule(ctx, "monitors", time.Now().Unix(), 30, s.scanCloudNotices)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
