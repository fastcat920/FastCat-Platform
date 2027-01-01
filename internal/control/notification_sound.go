package control

import (
	"encoding/json"
	"slices"
)

// Old profiles omitted both fields. A missing preference means sound is on,
// and a silent alert is still delivered and counted.
func supportSoundKind(kind string) bool {
	switch kind {
	case "support.reply", "desk.new", "desk.message", "desk.assignment", "desk.handoff":
		return true
	}
	return false
}

func (p noticePreferences) audible(kind string) bool {
	enabled := p.MessageSound
	if supportSoundKind(kind) {
		enabled = p.SupportSound
	}
	return enabled == nil || *enabled
}

type soundDelta struct {
	Cursor  int64  `json:"cursor"`
	Message int64  `json:"message,omitempty"`
	Support int64  `json:"support,omitempty"`
	Thread  string `json:"thread,omitempty"`
}

type soundCandidate struct {
	ID             int64
	Kind, Resource string
	Rule           noticeRule
}

// A device starts at the current cursor. Advancing it even during quiet hours
// prevents old items from sounding on a refresh or after a preference change.
// Eligibility is bounded to the latest visible messages. The ordinary inbox
// and the legacy chat transport must never both signal the same device.
// tvOS remote notifications only update the badge. An active TV app can
// still chime for those events through the foreground inbox.
func (s *Server) clientSounds(q *request, uid string, scopes []string, endpoint string, now int64) (out soundDelta, prefs noticePreferences, err error) {
	owner := uid
	if q.account == "" {
		owner = preferenceOwner(uid, "support")
	}
	var candidates []soundCandidate
	err = s.DB.QueryRow(q, `WITH recent AS MATERIALIZED (
 SELECT m.id,m.event_id,m.destination,m.resource,m.read_at,m.ann_round,m.created
 FROM notification_messages m WHERE `+noticeScope+` ORDER BY m.id DESC LIMIT 16
 )
 SELECT coalesce((SELECT config FROM notification_preferences WHERE account_id=$3),'{}'::jsonb),
 coalesce((SELECT max(id) FROM recent),0),
 coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.id,'kind',e.kind,'resource',m.resource,'rule',r.config) ORDER BY m.id DESC)
 FROM recent m JOIN notification_events e ON e.id=m.event_id LEFT JOIN notification_rules r ON r.kind=e.kind
 WHERE m.read_at=0 AND m.created BETWEEN $4::bigint-90 AND $4
 AND ann_inbox($1,$5,m.resource,m.ann_round,$4)
 AND (m.destination NOT IN ('desk','support') OR NOT notification_viewing($1,m.resource,$4,m.destination='desk'))
 AND NOT EXISTS(SELECT FROM notification_deliveries d WHERE d.message_id=m.id AND d.channel='push' AND
 (d.endpoint=$6 OR EXISTS(SELECT FROM push_devices b WHERE b.binding=d.endpoint AND b.session_digest=$7 AND b.platform<>'tvos')))
 AND NOT EXISTS(SELECT FROM push_jobs j JOIN push_devices b ON b.binding=j.binding
 WHERE b.session_digest=$7 AND b.platform<>'tvos' AND j.seq=CASE WHEN e.kind IN ('desk.message','desk.new','desk.handoff','support.reply') THEN (e.fields->>'seq')::bigint END)
 ),'[]'::jsonb)`, uid, scopes, owner, now, q.device, endpoint, q.token).Scan(&prefs, &out.Cursor, &candidates)
	if err != nil {
		return
	}
	prefs.normalizeTopics()
	for _, item := range candidates {
		if !prefs.audible(item.Kind) || slices.Contains(prefs.Muted, item.Kind) || noticeDue(now, item.Rule, prefs) > now {
			continue
		}
		if supportSoundKind(item.Kind) {
			if out.Support == 0 {
				out.Support, out.Thread = item.ID, item.Resource
			}
		} else if out.Message == 0 {
			out.Message = item.ID
		}
	}
	return
}

// Only staff clients use the full feed to poll. Member clients use nativeSync.
func (s *Server) withStaffSounds(q *request, uid string, scopes []string, raw json.RawMessage, now int64) (any, error) {
	sound, _, err := s.clientSounds(q, uid, scopes, "", now)
	if err != nil {
		return nil, err
	}
	var data map[string]json.RawMessage
	if err = json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	data["sound"], err = json.Marshal(sound)
	return data, err
}
