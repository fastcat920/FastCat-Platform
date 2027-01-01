package control

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/clouddesk"
	"fastcat.local/platform/internal/downloads"
	"fastcat.local/platform/sdk/remote"
	"github.com/jackc/pgx/v5"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type discoveryConfig struct {
	remote.Bootstrap
	file string
}

func (c *discoveryConfig) key() (ed25519.PrivateKey, error) {
	st, e := os.Lstat(c.file)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 128 {
		return nil, bad
	}
	raw, e := os.ReadFile(c.file)
	if e != nil {
		return nil, e
	}
	seed, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if e != nil || len(seed) != 32 {
		return nil, bad
	}
	key := ed25519.NewKeyFromSeed(seed)
	if !bytes.Equal(c.PublicKey, key.Public().(ed25519.PublicKey)) {
		return nil, bad
	}
	return key, nil
}
func (s *Server) ConfigureDiscovery(b remote.Bootstrap, file string) error {
	if old := s.distribution.Load(); old != nil && bytes.Equal(b.PublicKey, old.PublicKey) {
		return bad
	}
	probe := &Server{Key: s.Key, CA: s.CA, PaymentKey: s.PaymentKey}
	if probe.ConfigurePublic(b) != nil {
		return bad
	}
	if pub, e := remote.ParseDesktopKey(s.DesktopUpdateKey); e == nil && bytes.Equal(pub, b.PublicKey) {
		return bad
	}
	cfg := &discoveryConfig{*probe.distribution.Load(), file}
	if _, e := cfg.key(); e != nil {
		return e
	}
	if !s.discoveryConfig.CompareAndSwap(nil, cfg) {
		return conflict
	}
	return nil
}

type mirror struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Stamp string `json:"stamp"`
}
type revisionInfo struct {
	Revision int64    `json:"revision"`
	APIs     []string `json:"apis"`
	Targets  []mirror `json:"targets"`
	Expires  int64    `json:"expires"`
	Issued   int64    `json:"issued"`
	Actor    string   `json:"actor"`
}

func (s *Server) discoveryFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c := s.discoveryConfig.Load()
	if c == nil || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	var raw []byte
	var rev int64
	e := s.DB.QueryRow(r.Context(), "SELECT revision,raw FROM discovery_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 1", c.Deployment).Scan(&rev, &raw)
	d, err := c.Verify(raw, time.Now())
	if e != nil || err != nil || d.Format != remote.DiscoveryFormat || d.Revision != rev {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}
func (s *Server) mirrors(ctx context.Context, c *discoveryConfig) ([]mirror, error) {
	raw, e := clouddesk.Discovery(ctx, s.DB, s.Key.Seed(), json.RawMessage("{}"))
	if e != nil {
		return nil, e
	}
	var all []mirror
	if json.Unmarshal(raw, &all) != nil {
		return nil, bad
	}
	return slices.DeleteFunc(all, func(v mirror) bool { return !slices.Contains(c.URLs, v.URL) }), nil
}
func (s *Server) discoveryDesk(q *request) (any, error) {
	c := s.discoveryConfig.Load()
	if c == nil {
		if q.r.Method == "GET" {
			return map[string]bool{"enabled": false}, nil
		}
		return nil, bad
	}
	targets, te := s.mirrors(q, c)
	if q.r.Method == "GET" {
		rows, e := s.DB.Query(q, `SELECT revision,raw,targets,actor FROM discovery_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 30`, c.Deployment)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		history := []revisionInfo{}
		for rows.Next() {
			var v revisionInfo
			var raw []byte
			if e = rows.Scan(&v.Revision, &raw, &v.Targets, &v.Actor); e != nil {
				return nil, e
			}

			// Use authenticated historical contents, even after expiration.
			var l remote.Loader
			l.Bootstrap = c.Bootstrap
			l.Restore(raw, time.Now())
			d := l.Last
			if d.Revision != v.Revision || d.Format != remote.DiscoveryFormat {
				return nil, conflict
			}
			v.APIs = d.APIs
			v.Issued = d.Issued
			v.Expires = d.Expires
			history = append(history, v)
		}
		if rows.Err() != nil {
			return nil, rows.Err()
		}
		var states json.RawMessage
		e = s.DB.QueryRow(q, `SELECT coalesce(json_agg(json_build_object('stamp',stamp,'status',status,'attempts',attempts,'checked',checked)),'[]') FROM discovery_delivery WHERE deployment=$1 AND revision=(SELECT max(revision) FROM discovery_history WHERE deployment=$1)`, c.Deployment).Scan(&states)
		if e != nil {
			return nil, e
		}
		var pending json.RawMessage
		e = s.DB.QueryRow(q, `SELECT (SELECT json_build_object('id',id,'previous',base,'apis',apis,'targets',targets) FROM discovery_drafts WHERE deployment=$1)`, c.Deployment).Scan(&pending)
		return map[string]any{"enabled": true, "pending": pending, "urls": c.URLs, "history": history, "targets": targets, "cloud_error": te != nil, "states": states}, e
	}
	var in struct {
		Probe    string
		Previous int64
		APIs     []string
		Targets  []string
		Retry    bool
		Action   string
		DraftID  int64
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	if in.Probe != "" {
		if !remote.ValidOrigins([]string{in.Probe}) {
			return nil, bad
		}
		tr := downloads.Transport()
		defer tr.CloseIdleConnections()
		client := http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(q, "GET", in.Probe+"/v1/public/features", nil)
		if err != nil {
			return nil, bad
		}
		resp, e := client.Do(req)
		if e != nil {
			return api.Result{OK: false}, nil
		}
		defer resp.Body.Close()
		var v struct {
			Signup *bool `json:"signup"`
		}
		return map[string]bool{"ok": resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&v) == nil && v.Signup != nil}, nil
	}
	if in.Retry {
		tag, e := s.DB.Exec(q, `UPDATE discovery_delivery SET status='queued',due=0 WHERE deployment=$1 AND revision=$2 AND revision=(SELECT max(revision) FROM discovery_history WHERE deployment=$1)`, c.Deployment, in.Previous)
		if e == nil && tag.RowsAffected() == 0 {
			return nil, conflict
		}
		return api.Result{OK: e == nil}, e
	}
	if in.Action == "discard" {
		tag, e := s.DB.Exec(q, "DELETE FROM discovery_drafts WHERE deployment=$1 AND id=$2", c.Deployment, in.DraftID)
		if e == nil && tag.RowsAffected() != 1 {
			return nil, conflict
		}
		return api.Result{OK: e == nil}, e
	}
	if in.Action != "save" && in.Action != "publish" {
		return nil, bad
	}
	if !remote.ValidOrigins(in.APIs) || len(in.Targets) > 6 {
		return nil, bad
	}
	chosen := []mirror{}
	for _, stamp := range in.Targets {
		i := slices.IndexFunc(targets, func(v mirror) bool { return v.Stamp == stamp })
		if i < 0 || slices.ContainsFunc(chosen, func(v mirror) bool { return v.URL == targets[i].URL }) {
			return nil, conflict
		}
		chosen = append(chosen, targets[i])
	}
	if len(chosen) == 0 && !slices.ContainsFunc(c.URLs, func(u string) bool { return strings.HasSuffix(u, "/oss/fastcat-v2.json") }) {
		return nil, bad
	}
	if in.Action == "save" {
		err := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(q, "SELECT pg_advisory_xact_lock(74190325)"); err != nil {
				return err
			}
			var current, id int64
			if err := tx.QueryRow(q, "SELECT coalesce(max(revision),0),coalesce((SELECT id FROM discovery_drafts WHERE deployment=$1),0) FROM discovery_history WHERE deployment=$1", c.Deployment).Scan(&current, &id); err != nil {
				return err
			}
			if current != in.Previous || in.DraftID != id {
				return conflict
			}
			_, err := tx.Exec(q, `INSERT INTO discovery_drafts(deployment,base,apis,targets,actor) VALUES($1,$2,$3,$4,$5) ON CONFLICT(deployment) DO UPDATE SET id=excluded.id,base=excluded.base,apis=excluded.apis,targets=excluded.targets,actor=excluded.actor`, c.Deployment, current, in.APIs, chosen, q.staff.ID)
			return err
		})
		return api.Result{OK: err == nil}, err
	}
	if in.Action == "publish" && in.DraftID <= 0 {
		return nil, bad
	}
	return s.issueDiscovery(q, c, in.Previous, in.APIs, chosen, q.staff.ID, in.DraftID)
}
func (s *Server) issueDiscovery(ctx context.Context, c *discoveryConfig, prev int64, apis []string, targets []mirror, actor string, draftID int64) (any, error) {
	rev := max(c.Minimum, prev+1)
	key, e := c.key()
	if e != nil {
		return nil, e
	}
	raw, e := remote.SignDiscovery(c.Deployment, rev, time.Now(), apis, key)
	if e != nil {
		return nil, e
	}
	if _, e = c.Verify(raw, time.Now()); e != nil {
		return nil, e
	}
	e = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(74190325)"); err != nil {
			return err
		}
		var head int64
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(revision),0) FROM discovery_history WHERE deployment=$1", c.Deployment).Scan(&head); err != nil {
			return err
		}
		if head != prev || rev <= head {
			return conflict
		}
		if draftID > 0 {
			tag, err := tx.Exec(ctx, "DELETE FROM discovery_drafts WHERE deployment=$1 AND id=$2 AND base=$3 AND apis=$4 AND targets=$5", c.Deployment, draftID, prev, apis, targets)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO discovery_history(deployment,revision,raw,targets,actor) VALUES($1,$2,$3,$4,$5)", c.Deployment, rev, raw, targets, actor); err != nil {
			return err
		}
		for _, t := range targets {
			if _, err := tx.Exec(ctx, "INSERT INTO discovery_delivery(deployment,revision,stamp) VALUES($1,$2,$3)", c.Deployment, rev, t.Stamp); err != nil {
				return err
			}
		}
		return nil
	})
	return map[string]int64{"revision": rev}, e
}
func (s *Server) pushMirror(ctx context.Context, t mirror, raw []byte) string {
	body, _ := json.Marshal(map[string]string{"stamp": t.Stamp, "body": string(raw)})
	if _, err := clouddesk.Discovery(ctx, s.DB, s.Key.Seed(), body); err != nil {
		return "storage"
	}
	tr := s.ReleaseTransport
	if tr == nil {
		transport := downloads.Transport()
		defer transport.CloseIdleConnections()
		tr = transport
	}
	client := http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "GET", t.URL, nil)
	if e != nil {
		return "public"
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, e := client.Do(req)
	if e != nil {
		return "public"
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, remote.MaxSize+1))
	if resp.StatusCode != 200 || e != nil || !bytes.Equal(raw, b) {
		return "public"
	}
	return "verified"
}
func init() {
	noticeCatalog["discovery.alert"] = noticeSpec{"客户端配置分发异常", "admin", "config", noticeText{"客户端配置分发异常", "配置 V{revision} · {reason}。请检查客户端设置。"}, noticeText{"Client configuration alert", "V{revision} · {reason}. Check client settings."}, []string{"revision", "reason"}}
}
func discoveryAlert(rev int64, reason string) map[string]string {
	return map[string]string{"revision": strconv.FormatInt(rev, 10), "reason": reason}
}

const discoveryNotice = "INSERT INTO notification_events(kind,ref,fields) VALUES ('discovery.alert',$1,$2) ON CONFLICT DO NOTHING"

func (s *Server) RenewDiscovery(ctx context.Context) error {
	c := s.discoveryConfig.Load()
	if c == nil {
		return nil
	}
	var rev int64
	var raw []byte
	var targets []mirror
	err := s.DB.QueryRow(ctx, "SELECT revision,raw,targets FROM discovery_history WHERE deployment=$1 ORDER BY revision DESC LIMIT 1", c.Deployment).Scan(&rev, &raw, &targets)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	l := remote.Loader{Bootstrap: c.Bootstrap}
	now := time.Now()
	l.Restore(raw, now)
	d := l.Last
	if d.Revision != rev || d.Format != remote.DiscoveryFormat || d.Issued > now.Unix()+120 {
		err = bad
	} else if d.Expires > now.Add(10*24*time.Hour).Unix() {
		return nil
	} else {
		_, err = s.issueDiscovery(ctx, c, rev, d.APIs, targets, "automatic", 0)
		if errors.Is(err, conflict) {
			return nil
		}
	}
	if err != nil {
		_, e := s.DB.Exec(ctx, discoveryNotice, c.Deployment+"/renew/"+strconv.FormatInt(rev, 10)+"/"+now.UTC().Format("20060102"), discoveryAlert(rev, "自动续签失败，请核对签名文件和有效期"))
		if e != nil {
			return e
		}
	}
	return err
}
func (s *Server) RunDiscovery(ctx context.Context) {
	if s.discoveryConfig.Load() == nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var next time.Time
	for {
		if time.Now().After(next) {
			next = time.Now().Add(time.Hour)
			if s.TrackJob(ctx, "客户端配置续签", 3600, func() error { return s.RenewDiscovery(ctx) }) != nil {
				log.Print("client configuration renewal failed")
			}
		}
		if s.TrackJob(ctx, "客户端配置同步", 15, func() error { return s.SyncDiscovery(ctx) }) != nil && ctx.Err() == nil {
			log.Print("client configuration delivery failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) SyncDiscovery(ctx context.Context) error {
	c := s.discoveryConfig.Load()
	if c == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(74190325)").Scan(&ok); err != nil || !ok {
			return err
		}
		var rev int64
		var raw []byte
		var targets []mirror
		var stamp string
		err := tx.QueryRow(ctx, `SELECT h.revision,h.raw,h.targets,d.stamp FROM discovery_history h JOIN discovery_delivery d USING(deployment,revision) WHERE h.deployment=$1 AND h.revision=(SELECT max(revision) FROM discovery_history WHERE deployment=$1) AND d.status<>'verified' AND d.due<=$2 ORDER BY d.attempts,d.stamp LIMIT 1`, c.Deployment, time.Now().Unix()).Scan(&rev, &raw, &targets, &stamp)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		d, e := c.Verify(raw, time.Now())
		if e != nil || d.Format != remote.DiscoveryFormat || d.Revision != rev {
			return bad
		}
		status := "changed"
		for _, t := range targets {
			if t.Stamp == stamp && slices.Contains(c.URLs, t.URL) {
				status = s.pushMirror(ctx, t, raw)
				break
			}
		}
		if status != "verified" {
			reason := map[string]string{"changed": "目标已变更", "public": "公网文件未通过回读验证", "storage": "存储上传或回读失败"}[status]
			for _, v := range targets {
				if v.Stamp == stamp {
					reason = v.Name + " · " + reason
					break
				}
			}
			if _, err = tx.Exec(ctx, discoveryNotice, c.Deployment+"/"+strconv.FormatInt(rev, 10)+"/"+stamp, discoveryAlert(rev, reason)); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE discovery_delivery SET attempts=attempts+1,status=$4,checked=$5,due=$5::bigint+least(3600,60*(1<<least(6,attempts))) WHERE deployment=$1 AND revision=$2 AND stamp=$3`, c.Deployment, rev, stamp, status, time.Now().Unix())
		return err
	})
}
