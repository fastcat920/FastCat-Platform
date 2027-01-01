package control

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type FCBoardNode struct {
	Parent     int64             `json:"parent"`
	Rank       int               `json:"rank"`
	ID         int64             `json:"id"`
	Name       string            `json:"name"`
	Groups     []int64           `json:"groups"`
	Protocol   string            `json:"protocol"`
	Rate       int64             `json:"rate_bp"`
	Enabled    bool              `json:"enabled"`
	SNI        string            `json:"sni"`
	Pin        string            `json:"pin"`
	Visibility string            `json:"visibility"`
	Mode       string            `json:"mode"`
	CheckURL   string            `json:"check_url"`
	Interval   int               `json:"check_interval"`
	Entries    []FCBoardEndpoint `json:"entries"`
	Policies   []FCBoardPolicy   `json:"policies"`
}
type FCBoardEndpoint struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
}
type FCBoardPolicy struct {
	Family     string `json:"client_family"`
	Platform   string `json:"client_platform"`
	Agent      string `json:"user_agent"`
	Min        string `json:"min_version"`
	Max        string `json:"max_version"`
	Visibility string `json:"visibility"`
	Mode       string `json:"delivery_mode"`
	CheckURL   string `json:"check_url"`
	Interval   int    `json:"check_interval"`
}

var fcProtocol = regexp.MustCompile(`^fcn-v[1-4]$`)
var fcHost = regexp.MustCompile(`^[A-Za-z0-9.:_-]{1,253}$`)

func fcMode(mode string) bool {
	return mode == "primary_only" || mode == "manual_backup" || mode == "auto_fallback"
}
func fcProbe(mode, raw string, interval int) bool {
	if raw == "" {
		return mode != "auto_fallback"
	}
	u, e := url.Parse(raw)
	return e == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") && len(raw) < 1024 && interval >= 0 && interval <= 86400
}
func (n *FCBoardNode) valid() bool {
	if n.Parent < 0 || n.Rank < 0 || n.Rank > 2147483647 || n.ID < 1 || !fcProtocol.MatchString(n.Protocol) || n.Name == "" || len(n.Name) > 160 || strings.ContainsAny(n.Name, "\r\n") ||
		n.SNI != "" && !fcHost.MatchString(n.SNI) || n.Rate < 0 || n.Rate > 1000000 || len(n.Groups) == 0 || len(n.Entries) == 0 || n.Policies == nil ||
		n.Visibility != "all" && n.Visibility != "allowlist" && n.Visibility != "denylist" || !fcMode(n.Mode) || !fcProbe(n.Mode, n.CheckURL, n.Interval) {
		return false
	}
	if n.Pin != "" {
		pin, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(n.Pin, "sha256/"))
		if e != nil || len(pin) != 32 || !strings.HasPrefix(n.Pin, "sha256/") || n.Protocol != "fcn-v1" && n.Protocol != "fcn-v2" {
			return false
		}
	}
	count := 0
	for _, entry := range n.Entries {
		if !fcHost.MatchString(entry.Host) || entry.Port < 1 || entry.Port > 65535 || !entry.Primary && entry.Name == "" || strings.ContainsAny(entry.Name, "\r\n") {
			return false
		}
		if entry.Primary {
			count++
		}
	}
	for _, p := range n.Policies {
		if p.Family == "" || p.Visibility != "" && p.Visibility != "show" && p.Visibility != "hide" || p.Mode != "" && !fcMode(p.Mode) ||
			p.CheckURL != "" && !fcProbe(p.Mode, p.CheckURL, p.Interval) || p.Mode == "auto_fallback" && p.CheckURL == "" && n.CheckURL == "" {
			return false
		}
	}
	return count == 1
}
func (job *fcImport) importFCNodes() error {
	seen := map[string]bool{}
	nodes := map[int64]FCBoardNode{}
	for _, n := range job.data.Nodes {
		nodes[n.ID] = n
	}
	for _, n := range job.data.Nodes {
		if n.Parent > 0 {
			parent, ok := nodes[n.Parent]
			if !ok || parent.Parent != 0 || parent.Protocol != n.Protocol {
				job.report.issue(n.ID, "invalid_or_nested_parent")
				continue
			}
		}
		if !n.valid() || seen[n.Name] {
			job.report.issue(n.ID, "invalid_node_or_entry_policy")
			continue
		}
		seen[n.Name] = true
		tag, e := job.tx.Exec(job, "INSERT INTO fcboard_nodes VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", job.data.Source, n.ID, n, n.Rate, n.Enabled)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			job.report.issue(n.ID, "duplicate_legacy_node")
			continue
		}
		groups := map[int64]bool{}
		for _, g := range n.Groups {
			if job.groups[g] == "" || groups[g] {
				job.report.issue(n.ID, "invalid_node_group")
				continue
			}
			groups[g] = true
			if _, e = job.tx.Exec(job, "INSERT INTO fcboard_node_groups VALUES($1,$2,$3)", job.data.Source, n.ID, job.groups[g]); e != nil {
				return e
			}
		}
		job.report.Nodes++
	}
	return nil
}

// This bounded CLI adapter is for offline compatibility checks. It runs the
// reviewed legacy policies once, without reading an old DB or handing secrets
// to shell arguments or environment variables.
type FCBoardRenderer struct {
	PHP, Script, KeyID string
	Key                []byte
	Slots              chan struct{}
}

func (v *FCBoardRenderer) render(ctx context.Context, a fcAccount, ua string, nodes []FCBoardNode) ([]byte, error) {
	if v == nil || len(v.Key) != 32 || !fcName.MatchString(v.KeyID) || len(ua) > 512 || !filepath.IsAbs(v.Script) || !filepath.IsAbs(v.PHP) || cap(v.Slots) < 1 {
		return nil, errors.New("unconfigured FCBoard renderer")
	}
	select {
	case v.Slots <- struct{}{}:
		defer func() { <-v.Slots }()
	default:
		return nil, errors.New("busy renderer")
	}
	raw, e := json.Marshal(map[string]any{"kid": v.KeyID, "key": v.Key, "agent": ua, "nodes": nodes,
		"user": map[string]any{"id": a.Legacy, "uuid": a.UUID, "u": a.Up, "d": a.Used - a.Up, "transfer_enable": a.Quota, "expired_at": a.expiry()}})
	if e != nil || len(raw) > 4<<20 {
		return nil, bad
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.PHP, "-d", "allow_url_fopen=0", "-d", "memory_limit=64M", v.Script)
	cmd.Env = []string{"LANG=C"}
	cmd.Stdin = bytes.NewReader(raw)
	result, e := cmd.Output()
	if e != nil {
		return nil, e
	}
	if len(result) > 4<<20 || !json.Valid(result) {
		return nil, bad
	}
	return result, nil
}
func (s *Server) fcSubscriptionToken(ctx context.Context, auth string) (string, error) {
	mac := hmac.New(sha256.New, s.FCBoard.Key)
	mac.Write([]byte("fcboard/subscription/v1\x00" + auth))
	token := hex.EncodeToString(mac.Sum(nil))
	tag, e := s.DB.Exec(ctx, `UPDATE fcboard_sessions SET subscription_hash=$1 WHERE digest=$2 AND NOT revoked AND exchanged_at IS NULL AND expires>$3`, api.Hash([]byte(token)), auth, time.Now().Unix())
	if e != nil {
		return "", e
	}
	if tag.RowsAffected() != 1 {
		return "", unauthorized
	}
	return token, nil
}
func (s *Server) fcSubscribe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	q, e := url.ParseQuery(r.URL.RawQuery)
	if !s.FCBoard.enabled() || e != nil || len(q["flag"]) != 1 || q.Get("flag") != "fastcat-v1" || len(q["token"]) != 1 || len(q.Get("token")) < 16 || len(q.Get("token")) > 256 || !s.throttle(r, "fc_subscribe", 240) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	token := api.Hash([]byte(q.Get("token")))
	oldSub := ""
	if strings.HasPrefix(q.Get("token"), "sub_") {
		oldSub = s.FCBoard.gatewayHash("subscribe", q.Get("token"))
	}
	var uid string
	e = s.DB.QueryRow(r.Context(), `SELECT account_id FROM fcboard_sessions WHERE (subscription_hash=$1 OR (gateway AND gateway_sub=$4)) AND NOT revoked AND exchanged_at IS NULL AND expires>$2
 UNION SELECT account_id FROM fcboard_users WHERE $3 AND subscription_digest=$1`, token, time.Now().Unix(), s.FCBoard.AcceptOldLinks, oldSub).Scan(&uid)
	if e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	a, e := s.fcAccount(r.Context(), uid)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		w.WriteHeader(503)
		return
	}
	if e != nil || a.Quota <= a.Used || a.Expires <= time.Now().Unix() || a.UUID == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	rows, e := s.DB.Query(r.Context(), `SELECT n.definition FROM fcboard_nodes n JOIN fcboard_authorized_nodes m USING(source,legacy_id)
 WHERE m.account_id=$1 AND n.enabled ORDER BY (n.definition->>'rank')::int,n.legacy_id`, uid)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	nodes, e := pgx.CollectRows(rows, pgx.RowTo[FCBoardNode])
	if e != nil {
		w.WriteHeader(503)
		return
	}
	if len(nodes) == 0 {
		w.WriteHeader(403)
		return
	}
	b, e := s.FCBoard.Renderer.render(r.Context(), a, r.UserAgent(), nodes)
	if e != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.fastcat.subscription+json; charset=utf-8")
	w.Header().Set("X-FastCat-Protocol", "1")
	_, _ = w.Write(b)
}
