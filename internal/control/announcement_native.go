package control

import (
	"encoding/json"
	"fastcat.local/platform/api"
)

// The lightweight sync carries only the most prominent unread headline.
// A signed, freshly authorized request is required to display its body.
type announcementDelta struct {
	Stamp  string          `json:"announcementVersion"`
	Banner json.RawMessage `json:"announcement,omitempty"`
}

func (s *Server) announcementDelta(q *request, now int64) (out announcementDelta, err error) {
	var keys string
	err = s.DB.QueryRow(q, `WITH feed AS (
 SELECT a.id,a.title,a.number,a.revision,a.pinned,a.starts,a.ends,a.policy->>'level' AS level,a.round,coalesce(r.read_at,0) AS seen
 FROM announcement_list a LEFT JOIN announcement_receipts r ON r.account_id=$2 AND r.article=a.id AND r.round=a.round
 WHERE `+announcementOpen+` AND ann_can_read(a.policy,$2,$3,$1)
 )
 SELECT coalesce(string_agg(concat(number,':',revision,':',seen),',' ORDER BY number),''),
 (SELECT to_jsonb(b) FROM feed b WHERE seen=0 AND (pinned OR level IN ('important','urgent'))
 ORDER BY (level='urgent') DESC,pinned DESC,starts DESC,number DESC LIMIT 1) FROM feed`, now, q.account, q.device).Scan(&keys, &out.Banner)
	if err == nil {
		out.Stamp = api.Hash([]byte(keys))[:20]
	}
	return
}
