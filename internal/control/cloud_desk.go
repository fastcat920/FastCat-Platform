package control

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"fastcat.local/platform/internal/clouddesk"
	"fastcat.local/platform/internal/entry"
)

const deskPattern = "POST /v1/admin/cloud-desk/{id}"

func (s *Server) cloudDesk(q *request) (any, error) {
	action := strings.ReplaceAll(q.r.PathValue("id"), "-", ".")
	if action == "upload.part" {
		var part clouddesk.Part
		if q.decode(&part) != nil {
			return nil, bad
		}
		return true, clouddesk.Stage(q, s.DB, s.Key.Seed(), q.token, part)
	}
	if !clouddesk.Allowed(action) || len(q.raw) == 0 || q.raw[0] != '{' || !json.Valid(q.raw) {
		return nil, bad
	}
	// Object transfers and multi-step GTM submissions have longer provider
	// deadlines. The longer response window is scoped to authenticated calls.
	_ = http.NewResponseController(q.w).SetWriteDeadline(time.Now().Add(160 * time.Second))
	ctx, cancel := context.WithTimeout(q, 145*time.Second)
	defer cancel()
	in := json.RawMessage(q.raw)
	if action == "object.upload" {
		data, err := clouddesk.Assemble(ctx, s.DB, s.Key.Seed(), q.token, in)
		if err != nil {
			return nil, err
		}
		in = data
	}
	result, err := s.executeDeskChange(ctx, q, action, in, func() (json.RawMessage, error) {
		return clouddesk.Execute(ctx, s.DB, s.Key.Seed(), q.staff.ID, action, in)
	})
	q.task = deskTask(action, in, result, err)
	if action == "notify.source.access" && err == nil {
		path, e := clouddesk.HookPath(s.Key.Seed(), in, result)
		if e != nil {
			return nil, e
		}
		// Use the explicitly configured API origin on split installations. Leave
		// a relative path on single-origin deployments, never trust the Host header.
		var origin string
		if e = s.DB.QueryRow(q, "SELECT coalesce(urls->>'api','') FROM platform_origins WHERE singleton").Scan(&origin); e != nil {
			return nil, e
		}
		if origin != "" {
			var ok bool
			if origin, ok = entry.Origin(origin, s.Simulation); !ok {
				return nil, bad
			}
		}
		return origin + path, nil
	}
	var fault *clouddesk.Fault
	if err != nil && !errors.As(err, &fault) && ctx.Err() == nil {
		log.Printf("cloud operation %s failed (%T)", action, err)
		return nil, &clouddesk.Fault{Status: 503, Message: "云资源服务暂时不可用，请检查运行环境和数据库"}
	}
	return result, err
}

func (s *Server) RunCloudMonitoring(ctx context.Context) {
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.cloudWake:
			run, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, err := clouddesk.Execute(run, s.DB, s.Key.Seed(), "system", "notify.process", json.RawMessage("{}"))
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("cloud notification failed (%T)", err)
			}
		case now := <-timer.C:
			if _, err := s.DB.Exec(ctx, "DELETE FROM cloud_desk_parts WHERE expires<=$1", now.Unix()); err != nil && ctx.Err() == nil {
				log.Printf("cloud upload cleanup failed (%T)", err)
			}
			run, cancel := context.WithTimeout(ctx, 45*time.Second)
			err := s.TrackJob(ctx, "云资源监控", 30, func() error { return clouddesk.Tick(run, s.DB, s.Key.Seed()) })
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("cloud monitoring failed (%T)", err)
			}
		}
	}
}
