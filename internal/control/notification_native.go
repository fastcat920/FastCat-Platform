package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

const nativeNotificationPath = "/v1/account/notifications"

func (s *Server) nativeInboxRoutes(m *http.ServeMux) {
	m.HandleFunc("POST "+nativeNotificationPath+"/sync", s.wrap(s.nativeSync, "user"))
	m.HandleFunc("GET "+nativeNotificationPath+"/push/status", s.wrap(s.pushStatus, "user"))
	m.HandleFunc("POST "+nativeNotificationPath+"/push/register", s.wrap(s.registerPush, "user"))
	m.HandleFunc("POST "+nativeNotificationPath+"/push/unregister", s.wrap(s.unregisterPush, "user"))
}

// Signed clients without an APNs/FCM endpoint can retrieve actionable
// notifications while the app runs. The caller cannot choose an endpoint,
// a recipient, or a URL. Delivery is independent from the read receipt.
func (s *Server) nativeSync(q *request) (any, error) {
	var input struct {
		Local    bool
		Platform string
	}
	if q.decode(&input) != nil || !slices.Contains([]string{"windows", "linux", "android", "ios", "tvos", "macos"}, input.Platform) {
		return nil, bad
	}
	now := time.Now().Unix()
	endpoint := "local/" + api.Hash([]byte("notice/"+q.token))
	var out struct {
		announcementDelta
		Sound         soundDelta      `json:"sound"`
		SilentAlerts  []int64         `json:"silentAlerts,omitempty"`
		SupportAlerts []int64         `json:"supportAlerts,omitempty"`
		MessageUnread int             `json:"messageUnread"`
		UnreadByTab   json.RawMessage `json:"unreadByTab"`
		Unread        int             `json:"unread"`
		Latest        int64           `json:"latest"`
		Alerts        []int64         `json:"alerts"`
		Rewards       bool            `json:"rewards"`
	}
	out.Alerts = []int64{}
	out.Rewards = true
	// Device-bound sessions only. No web session, service token or guest.
	var active bool
	if err := s.DB.QueryRow(q, `SELECT EXISTS(SELECT FROM sessions s JOIN devices d ON d.id=s.device_id
 WHERE s.digest=$1 AND s.expires>$2 AND NOT s.revoked AND NOT d.revoked AND d.account_id=$3)`, q.token, now, q.account).Scan(&active); err != nil {
		return nil, err
	}
	if !active {
		return nil, forbidden
	}
	if err := s.recordAnnClient(q, endpoint, input.Platform, now); err != nil {
		return nil, err
	}
	sound, prefs, err := s.clientSounds(q, q.account, []string{"user"}, endpoint, now)
	if err != nil {
		return nil, err
	}
	out.Sound = sound
	if input.Local {
		_, err := s.DB.Exec(q, `INSERT INTO notification_clients(endpoint,account_id,last_seen) SELECT $1,$2,$3 WHERE NOT EXISTS
    (SELECT FROM push_devices WHERE session_digest=$4 AND enabled AND last_seen>$3::bigint-2592000)
    ON CONFLICT(endpoint) DO UPDATE SET last_seen=excluded.last_seen WHERE notification_clients.last_seen<$3-20`, endpoint, q.account, now, q.token)
		if err != nil {
			return nil, err
		}
		for range 5 {
			j, err := s.claimNotice(q, now, endpoint, "push")
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				return nil, err
			}
			if j.id == 0 {
				continue
			}
			j.local = j.uid == q.account && j.channel == "push" && j.audience == "user"
			if !j.local {
				return nil, forbidden
			}
			res, err := s.dispatchNotice(q, j, now)
			if err != nil {
				return nil, err
			}
			if res.code == "CLIENT_FETCHED" {
				out.Alerts = append(out.Alerts, j.mid)
				if !prefs.audible(j.kind) {
					out.SilentAlerts = append(out.SilentAlerts, j.mid)
				}
				if supportSoundKind(j.kind) {
					out.SupportAlerts = append(out.SupportAlerts, j.mid)
				}
			}
		}
	} else {
		if _, err := s.DB.Exec(q, "DELETE FROM notification_clients WHERE endpoint=$1", endpoint); err != nil {
			return nil, err
		}
	}
	err = s.DB.QueryRow(q, `SELECT count(*),count(*) FILTER (WHERE destination <> 'announcement'),coalesce(max(id),0),`+noticeTabs+` FROM notification_messages m
 WHERE recipient=$1 AND audience='user' AND visible AND `+inboxOnly+` AND read_at=0 AND ann_inbox(recipient,$2,resource,ann_round,$3)`, q.account, q.device, now).Scan(&out.Unread, &out.MessageUnread, &out.Latest, &out.UnreadByTab)
	if err == nil {
		out.announcementDelta, err = s.announcementDelta(q, now)
	}
	return out, err
}
func (s *Server) expireNoticeClients(ctx context.Context, now int64) error {
	if _, err := s.DB.Exec(ctx, "UPDATE notification_legacy SET state='unknown' WHERE source='mail' AND state='sending' AND updated<$1", now-120); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, "DELETE FROM notification_clients WHERE last_seen<$1", now-300)
	return err
}
