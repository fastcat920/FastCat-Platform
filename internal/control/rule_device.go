package control

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func ruleBucket(device string) int {
	h := sha256.Sum256([]byte(device))
	return (int(h[0])*256 + int(h[1])) % 100
}
func ruleForDevice(q *request, db networkReader, device string) (*api.RuleManifest, error) {
	if device == "" || q.r == nil || q.r.Header.Get("X-FCP-Rules") != "1" {
		return nil, nil
	}
	var m api.RuleManifest
	e := db.QueryRow(q, `SELECT manifest FROM rule_releases WHERE (platform='' OR platform=coalesce(nullif($1,''),(SELECT platform FROM devices WHERE id=$2))) AND percent>$3 ORDER BY revision DESC LIMIT 1`, reportedPlatform(q), device, ruleBucket(device)).Scan(&m)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &m, nil
}
func (s *Server) ruleFile(q *request) (any, error) {
	id := q.r.PathValue("digest")
	if _, e := hex.DecodeString(id); e != nil || len(id) != 64 {
		return nil, bad
	}
	if !s.throttle(q.r, "rule-file/"+q.device, 30) {
		return nil, api.Error{Code: "retry_later"}
	}
	var raw []byte
	e := s.DB.QueryRow(q, `SELECT body FROM rule_objects WHERE digest=$1 AND EXISTS(SELECT FROM rule_releases r WHERE r.manifest->'files' @> jsonb_build_array(jsonb_build_object('digest',$1::text)))`, id).Scan(&raw)
	if e != nil {
		return nil, e
	}
	q.w.Header().Set("Content-Type", "application/octet-stream")
	q.w.Header().Set("ETag", `"`+id+`"`)
	q.w.WriteHeader(http.StatusOK)
	_, _ = q.w.Write(raw)
	return nil, nil
}
