package control

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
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

type fcAuthenticatedNode struct {
	Source     string
	Node       FCBoardNode
	ServerOnly []byte
	Ready      bool
}

// Wire IDs overlap between tables. Match both the type and the credential,
// and reject ambiguous matches across imports. Rotating a key in the panel
// revokes the fallback in runtime.json for that specific node.
func (s *Server) fcLookupNode(ctx context.Context, id int64, token string) (fcAuthenticatedNode, error) {
	var out fcAuthenticatedNode
	digest := api.Hash([]byte(token))
	runtime, found := s.FCBoard.NodeLinks[id]
	fallback := ""
	if found && hmac.Equal([]byte(runtime.TokenHash), []byte(digest)) {
		fallback = runtime.Source
	}
	rows, e := s.DB.Query(ctx, `SELECT n.source,n.definition,n.sealed,
  n.enabled AND n.retired_at=0 AND coalesce(b.cut<=$4,false)
  FROM fcboard_nodes n JOIN fcboard_import i ON i.source=n.source
  LEFT JOIN fcboard_barriers b ON b.source=n.source AND b.legacy_id=n.legacy_id
  WHERE n.legacy_id=$1 AND (n.definition->>'parent')::bigint=0 AND
  ((n.token_hash<>'' AND n.token_hash=$2) OR (n.token_hash='' AND n.source=$3)) LIMIT 2`,
		id, digest, fallback, time.Now().Unix())
	if e != nil {
		return out, e
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[fcAuthenticatedNode])
}

func (s *Server) fcNode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-cache")
	q, e := url.ParseQuery(r.URL.RawQuery)
	number, err := strconv.ParseInt(q.Get("node_id"), 10, 64)
	kind := q.Get("node_type")
	switch kind {
	case "v2ray":
		kind = "vmess"
	case "hysteria2":
		kind = "hysteria"
	}
	n := fcNodeID(kind, number)
	if !s.FCBoard.enabled() || e != nil || err != nil || n == 0 || strconv.FormatInt(number, 10) != q.Get("node_id") ||
		len(q["token"]) != 1 || len(q["node_id"]) != 1 || len(q["node_type"]) != 1 || q.Get("token") == "" || len(q.Get("token")) > 512 ||
		(r.URL.Path == "/api/v2/server/config" && kind != "v2node") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	auth, e := s.fcLookupNode(r.Context(), n, q.Get("token"))
	if e != nil {
		if errors.Is(e, pgx.ErrNoRows) || errors.Is(e, pgx.ErrTooManyRows) {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			w.WriteHeader(503)
		}
		return
	}
	link, _ := s.nodeRuntime(auth.Source, n)
	link.Source = auth.Source
	if !auth.Ready {
		if r.URL.Path == "/api/v1/server/UniProxy/user" {
			fcNodeETag(w, r, []byte(`{"users":[]}`))
			return
		}
		w.WriteHeader(http.StatusConflict)
		return
	}
	switch r.URL.Path {
	case "/api/v2/server/config", "/api/v1/server/UniProxy/config":
		data, e := s.fcBuildConfig(auth.Source, auth.Node, link.Config, auth.ServerOnly)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		s.fcContact(r.Context(), link.Source, n, "config", 0)
		fcNodeETag(w, r, data)
	case "/api/v1/server/UniProxy/alivelist":
		// UniProxy expects a map keyed by the legacy account number. Only reveal
		// aggregate recent counts to the serving node for its own current roster.
		var data []byte
		e = s.DB.QueryRow(r.Context(), `SELECT jsonb_build_object('alive',coalesce(jsonb_object_agg(uid,ips),'{}'::jsonb)) FROM (
   SELECT u.legacy_id uid,sum(a.ip_count) ips
   FROM fcboard_served_accounts k JOIN fcboard_users u USING(account_id)
   JOIN accounts account ON account.id=k.account_id JOIN account_plans p ON p.account_id=account.id
   JOIN fcboard_alive a ON a.account_id=k.account_id AND a.source=k.source
   JOIN fcboard_nodes host ON host.source=a.source AND host.legacy_id=a.legacy_id AND host.enabled
   WHERE k.source=$1 AND k.legacy_id=$2 AND a.sampled>$3::bigint-120 AND NOT account.suspended AND account.closed_at=0 AND account.deleted_at=0
   AND account.expires>$3 AND account.used<p.quota+account.bonus_bytes
   GROUP BY u.legacy_id) recent`, auth.Source, n, time.Now().Unix()).Scan(&data)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		fcNodeETag(w, r, data)
	case "/api/v1/server/UniProxy/user":
		data, e := s.fcMembers(r.Context(), link, n)
		if e != nil {
			w.WriteHeader(fcNodeStatus(e))
			return
		}
		s.fcContact(r.Context(), link.Source, n, "users", 0)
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
				if e == nil {
					s.fcContact(r.Context(), link.Source, n, "push", 0)
				}
			} else {
				e = s.fcAlive(r.Context(), link, n, rows, ids)
				if e == nil {
					online := 0
					for _, v := range rows {
						if len(v.([]any)) > 0 {
							online++
						}
					}
					s.fcContact(r.Context(), link.Source, n, "alive", online)
				}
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

// Telemetry is best-effort. A failure here must not make a node retry a
// successfully recorded traffic batch. Never save the observed addresses.
func (s *Server) fcContact(ctx context.Context, source string, n int64, event string, count int) {
	_, _ = s.DB.Exec(ctx, `INSERT INTO fcboard_node_contact AS c(source,legacy_id,last_config,last_users,last_push,online,sampled)
 VALUES($1,$2,CASE WHEN $3='config' THEN $4::bigint ELSE 0 END,
 CASE WHEN $3='users' THEN $4 ELSE 0 END,CASE WHEN $3='push' THEN $4 ELSE 0 END,
 $5,CASE WHEN $3='alive' THEN $4 ELSE 0 END)
 ON CONFLICT(source,legacy_id) DO UPDATE SET
 last_config=greatest(c.last_config,excluded.last_config),last_users=greatest(c.last_users,excluded.last_users),last_push=greatest(c.last_push,excluded.last_push),
 online=CASE WHEN excluded.sampled>=c.sampled THEN excluded.online ELSE c.online END,
 sampled=greatest(c.sampled,excluded.sampled)`, source, n, event, time.Now().Unix(), count)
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
 FROM fcboard_served_accounts k JOIN fcboard_users f USING(account_id)
 JOIN accounts a ON a.id=k.account_id JOIN account_plans p ON p.account_id=a.id
 WHERE k.source=$1 AND k.legacy_id=$2 AND NOT a.suspended AND a.closed_at=0 AND a.deleted_at=0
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
