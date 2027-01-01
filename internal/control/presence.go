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
	// Only accepted, visible heartbeats can extend an existing native session.
	// Return the committed deadline again after a missed response without rewriting it.
	var expires int64
	err = s.DB.QueryRow(q, `WITH recorded AS (
 INSERT INTO notification_desk_presence(session_digest,view_id,sequence_no,visible,until_at)
 SELECT x.digest,$2,$3,$4,$5::bigint+90 FROM staff_sessions x
 WHERE x.digest=$1 AND x.staff_id=$6 AND x.expires>$5
 ON CONFLICT(session_digest,view_id) DO UPDATE SET
 sequence_no=excluded.sequence_no,visible=excluded.visible,until_at=excluded.until_at
 WHERE notification_desk_presence.sequence_no<excluded.sequence_no
 RETURNING visible
 ), seen AS (
 UPDATE staff SET desk_seen=$5 WHERE id=$6 AND enabled AND desk_seen<$5::bigint-20
 AND EXISTS(SELECT FROM recorded WHERE visible)
 ), renewed AS (
 UPDATE staff_sessions SET expires=$5::bigint+$7::bigint
 WHERE digest=$1 AND staff_id=$6 AND desk_app AND expires>$5
 AND expires<=$5::bigint+$7::bigint-900 AND EXISTS(SELECT FROM recorded WHERE visible)
 RETURNING expires
 )
 SELECT coalesce((SELECT expires FROM renewed),
 (SELECT expires FROM staff_sessions WHERE digest=$1 AND staff_id=$6 AND desk_app AND expires>$5),0)`,
		q.token, in.View, in.Sequence, *in.Visible, time.Now().Unix(), q.staff.ID, int64(deskSessionTTL/time.Second)).Scan(&expires)
	if err != nil || !*in.Visible {
		return true, err
	}
	status, err := s.deskDutyStatus(q, uid, roles)
	if err == nil && expires > 0 {
		status["session_expires"] = expires
	}
	return status, err
}
