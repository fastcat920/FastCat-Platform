package control

import (
	"slices"
	"time"
)

// deskHeartbeat tracks the workspace, independently of a specific conversation.
// An explicit hidden event leaves a short-lived tombstone so a delayed earlier
// request cannot put the tab back on duty. Staff identity and time are server-side.
func (s *Server) deskHeartbeat(q *request) (any, error) {
	var in struct {
		View     string `json:"view"`
		Sequence int64  `json:"sequence"`
		Visible  *bool  `json:"visible"`
	}
	if q.decode(&in) != nil || !shortName.MatchString(in.View) || in.Sequence < 1 || in.Visible == nil {
		return nil, bad
	}
	uid, roles, err := s.noticeIdentity(q)
	if err != nil {
		return nil, err
	}
	if q.seatDisabled || !slices.Contains(roles, "support") {
		return s.deskDutyStatus(q, uid, roles)
	}
	_, err = s.DB.Exec(q, `WITH recorded AS (
 INSERT INTO notification_desk_presence(session_digest,view_id,sequence_no,visible,until_at)
 SELECT x.digest,$2,$3,$4,$5::bigint+90 FROM staff_sessions x
 WHERE x.digest=$1 AND x.staff_id=$6 AND x.expires>$5
 ON CONFLICT(session_digest,view_id) DO UPDATE SET
 sequence_no=excluded.sequence_no,visible=excluded.visible,until_at=excluded.until_at
 WHERE notification_desk_presence.sequence_no<excluded.sequence_no
 RETURNING visible
 )
 UPDATE staff SET desk_seen=$5 WHERE id=$6 AND enabled AND desk_seen<$5::bigint-20
 AND EXISTS(SELECT FROM recorded WHERE visible)`, q.token, in.View, in.Sequence, *in.Visible, time.Now().Unix(), q.staff.ID)
	if err != nil || !*in.Visible {
		return true, err
	}
	return s.deskDutyStatus(q, uid, roles)
}
