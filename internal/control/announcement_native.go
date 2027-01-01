package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
)

// The lightweight sync carries a bounded home feed with a legacy headline.
// A signed, freshly authorized request is required to display its body.
type announcementDelta struct {
	Banners json.RawMessage `json:"announcements,omitempty"`
	Stamp   string          `json:"announcementVersion"`
	Store   json.RawMessage `json:"storeAnnouncement,omitempty"`
	Banner  json.RawMessage `json:"announcement,omitempty"`
}

func (s *Server) announcementDelta(q *request, now int64) (out announcementDelta, err error) {
	var keys string
	err = s.DB.QueryRow(q, `WITH feed AS (
 SELECT a.id,a.title,a.title_en,a.number,a.revision,a.pinned,CASE WHEN a.starts=0 THEN a.updated ELSE a.starts END AS starts,a.ends,a.policy->>'level' AS level,a.round,coalesce(r.read_at,0) AS seen,coalesce(r.dismissed,false) AS dismissed
 FROM localized_announcements a LEFT JOIN announcement_receipts r ON r.account_id=$2 AND r.article=a.id AND r.round=a.round
 WHERE `+announcementOpen+` AND ann_can_read(a.policy,$2,$3,$1)
 )
 SELECT coalesce(string_agg(concat(number,':',revision,':',round,':',pinned,':',seen,':',dismissed),',' ORDER BY number),''),
 (SELECT to_jsonb(b) FROM feed b WHERE seen=0 AND NOT dismissed AND level IN ('important','urgent','maintenance')
 ORDER BY (level='urgent') DESC,(level='important') DESC,pinned DESC,starts DESC,number DESC LIMIT 1),
 (SELECT jsonb_agg(to_jsonb(h) ORDER BY pinned DESC,(seen=0) DESC,(level='urgent') DESC,(level='important') DESC,starts DESC,number DESC) FROM (SELECT * FROM feed WHERE NOT dismissed AND level IN ('normal','important','urgent','maintenance')
 ORDER BY pinned DESC,(seen=0) DESC,(level='urgent') DESC,(level='important') DESC,starts DESC,number DESC LIMIT 5) h),
 (SELECT to_jsonb(b) FROM feed b WHERE seen=0 AND NOT dismissed AND level='marketing'
 ORDER BY pinned DESC,starts DESC,number DESC LIMIT 1) FROM feed`, now, q.account, q.device).Scan(&keys, &out.Banner, &out.Banners, &out.Store)
	if err == nil {
		out.Stamp = api.Hash([]byte("home3/" + keys))[:20]
	}
	return
}
