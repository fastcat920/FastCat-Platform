package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"

	"fastcat.local/platform/internal/clouddesk"
)

// Aliyun and CMS call this route directly, without a FastCat user session.
// Don't echo request data, provider diagnostics or the callback URL.
func (s *Server) aliyunHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	reject := func(status int) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": status, "errcode": status, "errmsg": "callback rejected"})
	}
	if !s.throttle(r, "aliyun-hook", 600) {
		reject(429)
		return
	}
	id, token := r.PathValue("id"), r.Header.Get("X-FCP-Webhook-Key")
	if r.URL.RawQuery != "" {
		values, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(values) != 1 || len(values["key"]) != 1 || token != "" {
			reject(404)
			return
		}
		token = values.Get("key")
	}
	if !clouddesk.ValidHook(s.Key.Seed(), id, token) {
		reject(404)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (media != "application/json" && media != "application/x-www-form-urlencoded") {
		reject(415)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
	if err != nil {
		reject(413)
		return
	}
	if len(raw) == 0 || !utf8.Valid(raw) || (media == "application/json" && !json.Valid(raw)) {
		reject(422)
		return
	}
	if media == "application/x-www-form-urlencoded" {
		v, e := url.ParseQuery(string(raw))
		if e != nil || len(v) == 0 || len(v) > 1000 {
			reject(422)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := clouddesk.EnqueueHook(ctx, s.DB, s.Key.Seed(), id, token, string(raw), media == "application/json")
	if err != nil {
		var failure *clouddesk.Fault
		if errors.As(err, &failure) {
			reject(failure.Status)
		} else {
			reject(503)
		}
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "errmsg": "ok", "code": 0, "message": "success", "data": result})
	// A single worker drains bursts. The durable next_check handles restarts.
	select {
	case s.cloudWake <- struct{}{}:
	default:
	}
}
