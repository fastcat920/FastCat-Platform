package control

import (
	"context"
	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/mobilepush"
	"github.com/jackc/pgx/v5"
)

var (
	pushInstallation = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,128}$`)
	appleDevice      = regexp.MustCompile(`^(?:[a-fA-F0-9]{2}){16,256}$`)
	androidDevice    = regexp.MustCompile(`^[a-zA-Z0-9_:.-]+$`)
)

func installationKey(q *request, device string) (string, error) {
	if !pushInstallation.MatchString(device) {
		return "", bad
	}
	scope := "user"
	if q.staff.ID != "" {
		if q.staff.ID == "bootstrap" {
			return "", forbidden
		}
		scope = "staff"
	}
	return api.Hash([]byte("push/" + scope + "/" + device)), nil
}

func (s *Server) registerPush(q *request) (any, error) {
	var in api.PushRegistration
	if q.decode(&in) != nil {
		return nil, bad
	}
	installation, e := installationKey(q, in.DeviceID)
	if e != nil {
		return nil, e
	}
	if in.Environment == "" {
		in.Environment = "production"
	}
	if in.Language == "" {
		in.Language = "zh"
	}
	if in.Language != "zh" && in.Language != "en" || in.Environment != "production" && in.Environment != "sandbox" {
		return nil, bad
	}
	native := q.r.Pattern == "POST "+nativeNotificationPath+"/push/register"
	if native {
		if in.Thread != "" || q.account == "" || !in.Enabled {
			return nil, bad
		}
		var valid bool
		if err := s.DB.QueryRow(q, "SELECT EXISTS(SELECT FROM sessions t JOIN devices d ON d.id=t.device_id WHERE t.digest=$1 AND d.account_id=$2 AND NOT t.revoked AND NOT d.revoked AND t.expires>$3)", q.token, q.account, time.Now().Unix()).Scan(&valid); err != nil || !valid {
			return nil, forbidden
		}
		switch in.Platform {
		case "android":
			if in.Provider != "fcm" {
				return nil, bad
			}
		case "ios", "tvos", "macos", "macos-vpn":
			if in.Provider != "apns" {
				return nil, bad
			}
		default:
			return nil, bad
		}
	} else if in.Platform != "" {
		return nil, bad
	}
	var ch string
	switch in.Provider {
	case "apns":
		if !appleDevice.MatchString(in.Token) {
			return nil, bad
		}
		in.Token = strings.ToLower(in.Token)
		ch = mobilepush.UserAPNs
		if q.staff.ID != "" {
			ch = mobilepush.StaffAPNs
		}
	case "fcm":
		if q.staff.ID != "" || in.Environment != "production" || len(in.Token) < 20 || len(in.Token) > 4096 || !androidDevice.MatchString(in.Token) {
			return nil, bad
		}
		ch = mobilepush.UserFCM
	default:
		return nil, bad
	}
	if in.ChatPreview && !(ch == mobilepush.StaffAPNs || ch == mobilepush.UserAPNs && native && in.Platform == "ios") {
		return nil, bad
	}
	if !s.throttle(q.r, "push-register:"+q.token, 30) {
		return nil, api.Error{Code: "retry_later"}
	}
	token := api.Hash([]byte("push/" + ch + "/" + in.Token))
	now := time.Now().Unix()
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		owner := q.staff.ID
		if native {
			owner = q.account
			if _, err := tx.Exec(q, "DELETE FROM notification_clients WHERE endpoint=$1", "local/"+api.Hash([]byte("notice/"+q.token))); err != nil {
				return err
			}
		} else if owner == "" {
			if _, e := threadFor(q, tx, in.Thread); e != nil {
				return e
			}
			owner = in.Thread
		} else if in.Thread != "" {
			return bad
		}
		// Serialize registration only. Concurrent workers and message writes never
		// take this lock. Repeating a healthy binding preserves its pending jobs.
		if _, e := tx.Exec(q, `SELECT pg_advisory_xact_lock(62381137)`); e != nil {
			return e
		}
		tag, e := tx.Exec(q, `UPDATE push_devices SET language=$6,last_seen=$7,chat_preview=$10 WHERE installation=$1 AND token_digest=$2
   AND session_digest=$3 AND owner=$4 AND environment=$5 AND enabled=$8 AND platform=$9`, installation, token, q.token, owner, in.Environment, in.Language, now, in.Enabled, in.Platform, in.ChatPreview)
		if e != nil || tag.RowsAffected() == 1 {
			return e
		}
		if _, e = tx.Exec(q, `DELETE FROM push_devices WHERE installation=$1 OR token_digest=$2`, installation, token); e != nil {
			return e
		}
		var count int
		if e = tx.QueryRow(q, `SELECT count(*) FROM push_devices WHERE session_digest=$1`, q.token).Scan(&count); e != nil {
			return e
		}
		if count >= 8 {
			return api.Error{Code: "device_limit"}
		}
		binding := id()
		sealed := s.pushCipher().Seal(nil, nil, []byte(in.Token), []byte("device/"+binding))
		_, e = tx.Exec(q, `INSERT INTO push_devices(binding,installation,token_digest,channel,owner,session_digest,sealed,environment,language,enabled,last_seen,platform,chat_preview)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, binding, installation, token, ch, owner, q.token, sealed, in.Environment, in.Language, in.Enabled, now, in.Platform, in.ChatPreview)
		return e
	})
	if e != nil {
		return nil, e
	}
	return s.pushStatus(q)
}

func (s *Server) presencePush(q *request) (any, error) {
	var in api.PushPresence
	if q.decode(&in) != nil {
		return nil, bad
	}
	key, e := installationKey(q, in.DeviceID)
	if e != nil {
		return nil, e
	}
	if !in.Foreground {
		in.Thread = ""
	}
	now := time.Now().Unix()
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if in.Thread != "" {
			if _, e := threadFor(q, tx, in.Thread); e != nil {
				return e
			}
		} else if in.Foreground && q.staff.ID == "" {
			return bad
		}
		var binding string
		e := tx.QueryRow(q, `UPDATE push_devices SET active_thread=$3,visible_until=$4,last_seen=$5
   WHERE installation=$1 AND session_digest=$2 RETURNING binding`, key, q.token, in.Thread, now+60, now).Scan(&binding)
		if e != nil {
			return e
		}
		if in.Thread != "" {
			_, e = tx.Exec(q, `UPDATE push_jobs j SET state='skipped',code='VISIBLE' FROM support_messages m
    WHERE j.binding=$1 AND j.state='queued' AND m.seq=j.seq AND m.thread_id=$2`, binding, in.Thread)
		}
		return e
	})
	if e != nil {
		return nil, e
	}
	return s.pushStatus(q)
}

func (s *Server) unregisterPush(q *request) (any, error) {
	var in struct {
		DeviceID string `json:"device_id"`
	}
	if q.decode(&in) != nil {
		return nil, bad
	}
	key, e := installationKey(q, in.DeviceID)
	if e != nil {
		return nil, e
	}
	if _, e = s.DB.Exec(q, "DELETE FROM push_devices WHERE installation=$1 AND session_digest=$2", key, q.token); e != nil {
		return nil, e
	}
	return s.pushStatus(q)
}

func (s *Server) pushStatus(q *request) (any, error) {
	if q.staff.ID == "bootstrap" {
		return nil, forbidden
	}
	channels := map[string]string{"apns": mobilepush.UserAPNs, "fcm": mobilepush.UserFCM}
	if q.staff.ID != "" {
		channels = map[string]string{"apns": mobilepush.StaffAPNs}
	}
	result := api.PushStatus{Configured: make(map[string]bool)}
	for provider, ch := range channels {
		v, _, err := s.pushChannel(q, ch)
		if err != nil {
			return nil, err
		}
		result.Configured[provider] = v.Configured
		if provider == "apns" && (q.staff.ID != "" || strings.Contains(q.r.Pattern, nativeNotificationPath+"/push/")) {
			result.ChatPreviewSupported = true
			if v.Configured {
				result.APNsTopic = v.Config.Topic
			}
		}
	}
	if strings.Contains(q.r.Pattern, nativeNotificationPath+"/push/") {
		inbox, chat, err := s.memberDeviceUnread(q, q.account, "", q.device, time.Now().Unix())
		result.Unread = inbox + chat
		return result, err
	}
	owner := q.staff.ID
	if owner == "" {
		err := s.DB.QueryRow(q, `SELECT COALESCE((SELECT id FROM support_threads WHERE account_id=$1 OR guest_digest=$2),'')`, q.account, q.token).Scan(&owner)
		if err != nil {
			return nil, err
		}
	}
	n, e := s.pushUnread(q, owner, q.staff.ID != "")
	result.Unread = n
	return result, e
}
func (s *Server) pushUnread(ctx context.Context, owner string, staff bool) (int, error) {
	var n int
	query := `SELECT count(*) FROM support_threads t JOIN support_messages m ON m.thread_id=t.id
  WHERE t.id=$1 AND m.from_staff AND m.seq>t.member_seen`
	if staff {
		query = `SELECT count(*) FROM support_threads t JOIN support_messages m ON m.thread_id=t.id
  WHERE NOT t.closed AND (t.assigned IS NULL OR t.assigned=$1) AND NOT m.from_staff AND m.seq>t.staff_seen`
	}
	err := s.DB.QueryRow(ctx, query, owner).Scan(&n)
	return n, err
}
