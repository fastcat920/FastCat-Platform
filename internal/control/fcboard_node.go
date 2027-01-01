package control

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

// One reviewed mapping per legacy node. Never import API tokens, certificates
// or DNS credentials from a user-supplied snapshot.
type FCBoardNodeLink struct {
	Source    string          `json:"source"`
	TokenHash string          `json:"token_hash"`
	Config    json.RawMessage `json:"config"`
}

func (s *Server) fcNode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-cache")
	q, e := url.ParseQuery(r.URL.RawQuery)
	n, err := strconv.ParseInt(q.Get("node_id"), 10, 64)
	link, ok := s.FCBoard.NodeLinks[n]
	if !s.FCBoard.enabled() || !ok || n < 1 || e != nil || err != nil || strconv.FormatInt(n, 10) != q.Get("node_id") ||
		len(q["token"]) != 1 || len(q["node_id"]) != 1 || len(q["node_type"]) != 1 || q.Get("node_type") != "v2node" ||
		q.Get("token") == "" || !hmac.Equal([]byte(link.TokenHash), []byte(api.Hash([]byte(q.Get("token"))))) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var protocol string
	e = s.DB.QueryRow(r.Context(), `SELECT definition->>'protocol' FROM fcboard_nodes JOIN fcboard_barriers USING(source,legacy_id)
    WHERE source=$1 AND legacy_id=$2 AND enabled AND cut<=$3`, link.Source, n, time.Now().Unix()).Scan(&protocol)
	if e != nil {
		w.WriteHeader(fcNodeStatus(e))
		return
	}
	switch r.URL.Path {
	case "/api/v2/server/config":
		value, e := strictjson.Value(link.Config, 1<<20)
		v, ok := value.(map[string]any)
		if e != nil || !ok || v["protocol"] != protocol || v["base_config"] == nil || v["server_port"] == nil || v["tls_settings"] == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fcNodeETag(w, r, link.Config)
	case "/api/v1/server/UniProxy/user":
		data, e := s.fcMembers(r.Context(), link, n)
		if e != nil {
			w.WriteHeader(fcNodeStatus(e))
			return
		}
		fcNodeETag(w, r, data)
	case "/api/v1/server/UniProxy/push", "/api/v1/server/UniProxy/alive":
		rows, ids, e := fcReadRows(w, r)
		if e == nil {
			if r.URL.Path == "/api/v1/server/UniProxy/push" {
				batches := r.Header.Values("X-Traffic-Batch-ID")
				if len(batches) != 1 {
					w.WriteHeader(400)
					return
				}
				e = s.fcPush(r.Context(), link, n, batches[0], rows, ids)
			} else {
				e = s.fcAlive(r.Context(), link, n, rows, ids)
			}
		}
		if e != nil {
			w.WriteHeader(fcNodeStatus(e))
			return
		}
		fcData(w, true)
	default:
		w.WriteHeader(404)
	}
}
func fcNodeETag(w http.ResponseWriter, r *http.Request, data []byte) {
	tag := "\"" + api.Hash(data) + "\""
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(304)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

type fcMember struct {
	ID      int64  `json:"id"`
	UUID    string `json:"uuid"`
	Speed   int    `json:"speed_limit"`
	Devices int    `json:"device_limit"`
}

func (s *Server) fcMembers(ctx context.Context, l FCBoardNodeLink, n int64) ([]byte, error) {
	now := time.Now().Unix()
	rows, e := s.DB.Query(ctx, `WITH current_members AS MATERIALIZED (
 SELECT a.id,a.period,f.legacy_id,f.legacy_uuid,p.bandwidth_mbps,p.device_limit
 FROM fcboard_authorized_nodes k JOIN fcboard_users f USING(account_id)
 JOIN accounts a ON a.id=k.account_id JOIN account_plans p ON p.account_id=a.id
 WHERE k.source=$1 AND k.legacy_id=$2 AND NOT a.suspended AND a.closed_at=0
 AND a.expires>$3 AND a.used<p.quota+a.bonus_bytes AND f.legacy_uuid IS NOT NULL
 ), admitted AS (
 INSERT INTO fcboard_admissions SELECT $1,$2,id,period,$3 FROM current_members m
 WHERE NOT EXISTS(SELECT 1 FROM fcboard_admissions z WHERE z.source=$1 AND z.legacy_id=$2 AND z.account_id=m.id AND z.period>=m.period) ORDER BY id
 ON CONFLICT(source,legacy_id,account_id) DO UPDATE SET period=excluded.period,admitted_at=excluded.admitted_at
 WHERE fcboard_admissions.period<excluded.period)
 SELECT legacy_id,legacy_uuid,bandwidth_mbps,device_limit FROM current_members ORDER BY legacy_id`, l.Source, n, now)
	if e != nil {
		return nil, e
	}
	users, e := pgx.CollectRows(rows, pgx.RowToStructByPos[fcMember])
	if e != nil {
		return nil, e
	}
	if users == nil {
		users = []fcMember{}
	}
	return json.Marshal(map[string]any{"users": users})
}
func (s *Server) fcAlive(ctx context.Context, l FCBoardNodeLink, n int64, rows map[string]any, ids []int64) error {
	// Only counts are needed. Legacy IP observations are not proof that a
	// particular FCP device is online, and must not reserve another slot.
	counts := make([]int32, 0, len(ids))
	for _, uid := range ids {
		ips := rows[strconv.FormatInt(uid, 10)].([]any)
		if len(ips) > 4096 {
			return bad
		}
		seen := map[netip.Addr]bool{}
		for _, v := range ips {
			str, ok := v.(string)
			ip, e := netip.ParseAddr(str)
			if !ok || e != nil || ip.Zone() != "" {
				return bad
			}
			seen[ip.Unmap()] = true
		}
		counts = append(counts, int32(len(seen)))
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "DELETE FROM fcboard_alive WHERE source=$1 AND legacy_id=$2", l.Source, n); e != nil {
			return e
		}
		res, e := tx.Exec(ctx, `INSERT INTO fcboard_alive
     SELECT $1,$2,u.account_id,k.ips,$3 FROM unnest($4::bigint[],$5::int[]) AS k(id,ips)
     JOIN fcboard_users u ON u.legacy_id=k.id AND u.source=$1 JOIN fcboard_admissions m ON m.account_id=u.account_id AND m.source=$1 AND m.legacy_id=$2`, l.Source, n, time.Now().Unix(), ids, counts)
		if e != nil {
			return e
		}
		if res.RowsAffected() != int64(len(ids)) {
			return conflict
		}
		return nil
	})
}
