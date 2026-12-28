package control

import (
	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
	"net/http"
	"slices"
	"time"
)

type routingRelease struct {
	Policy   api.ClientRouting `json:"policy"`
	Platform string            `json:"platform"`
	Percent  int               `json:"percent"`
	Created  int64             `json:"created"`
}

func (s *Server) clientRouting(q *request) (any, error) {
	if q.r.Method == http.MethodGet {
		rows, e := s.DB.Query(q, "SELECT policy,platform,percent,created FROM client_routing_versions ORDER BY revision DESC LIMIT 20")
		if e != nil {
			return nil, e
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[routingRelease])
	}
	var in routingRelease
	if q.decode(&in) != nil || !in.Policy.Valid() || in.Percent < 1 || in.Percent > 100 || !slices.Contains([]string{"", "ios", "android", "macos", "windows", "tvos", "linux"}, in.Platform) {
		return nil, bad
	}
	tag, e := s.DB.Exec(q, `INSERT INTO client_routing_versions(revision,policy,platform,percent,created,actor)
 SELECT $1,$2,$3,$4,$5,$6 WHERE $1::bigint=(SELECT coalesce(max(revision),0)+1 FROM client_routing_versions)
 ON CONFLICT DO NOTHING`, in.Policy.Revision, in.Policy, in.Platform, in.Percent, time.Now().Unix(), q.staff.ID)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict
	}
	return api.Result{OK: true}, nil
}
func routeForDevice(q *request, db networkReader, device string) (*api.ClientRouting, error) {
	if device == "" {
		return nil, nil
	}
	bucket := ruleBucket(device)
	var r api.ClientRouting
	err := db.QueryRow(q, `SELECT policy FROM client_routing_versions WHERE (platform='' OR platform=coalesce(nullif($1,''),(SELECT platform FROM devices WHERE id=$2))) AND percent>$3 ORDER BY revision DESC LIMIT 1`, reportedPlatform(q), device, bucket).Scan(&r)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}
