package control

import (
	_ "embed"
	"encoding/json"
	"time"
)

// A web page view counts a rendered public detail, never an account. There
// are no cookies, IP addresses or identifiers in the aggregate. Never return
// the affected row count for expired, hidden or private announcements.
func (s *Server) announcementPublicView(q *request) (any, error) {
	var r struct {
		ID              string
		Round, Revision int64
	}
	if q.decode(&r) != nil || !shortName.MatchString(r.ID) || r.Round < 0 || r.Revision <= 0 {
		return nil, bad
	}
	_, err := s.DB.Exec(q, `INSERT INTO announcement_page_views(article,round,views)
 SELECT id,round,1 FROM announcement_list WHERE `+announcementOpen+`
 AND id=$2 AND round=$3 AND revision=$4 AND (policy->>'site')::boolean
 ON CONFLICT(article,round) DO UPDATE SET views=announcement_page_views.views+1`, time.Now().Unix(), r.ID, r.Round, r.Revision)
	return true, err
}

//go:embed announcement_stats.sql
var announcementStatsQuery string

func (s *Server) announcementStats(q *request) (any, error) {
	id := q.r.PathValue("article")
	if !shortName.MatchString(id) {
		return nil, bad
	}
	var result json.RawMessage
	err := s.DB.QueryRow(q, announcementStatsQuery, id).Scan(&result)
	return result, err
}
