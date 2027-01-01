package control_test

import (
	"testing"
	"time"

	"fastcat.local/platform/api"
)

func TestDeskHeartbeatAvailability(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c, staff := f.staffAccount(t, "heartbeat", "support")
	const heartbeat = "/v1/admin/support/heartbeat"
	const duty = "/v1/admin/support/duty"
	type payload = map[string]any
	type view struct {
		Allowed, Active, Available, Foreground, Pushable bool
	}
	beat := func(tab string, seq int, visible bool) view {
		t.Helper()
		var v view
		var out any
		if visible {
			out = &v
		}
		must(t, c.Do(ctx, "POST", heartbeat, payload{"view": tab, "sequence": seq, "visible": visible}, out))
		return v
	}
	check := func(expected view) {
		t.Helper()
		var current view
		must(t, c.Do(ctx, "GET", duty, nil, &current))
		if current != expected {
			t.Fatalf("desk status = %+v, want %+v", current, expected)
		}
	}
	save := func(revision int, mode string) {
		t.Helper()
		must(t, c.Do(ctx, "POST", duty, payload{"mode": mode, "start": 1380, "end": 420, "capacity": 1, "autoAssign": true, "revision": revision}, nil))
	}
	expect(t, c.Do(ctx, "POST", heartbeat, payload{"view": "a", "sequence": 1}, nil) != nil, "missing visibility accepted")
	expect(t, c.Do(ctx, "POST", heartbeat, payload{"view": "a", "sequence": 1, "visible": true, "staff_id": "other"}, nil) != nil, "identity override accepted")
	save(0, "auto")
	must(t, c.Do(ctx, "GET", "/v1/admin/support", nil, nil))
	check(view{Allowed: true}) // Reading the queue is not a foreground heartbeat.
	now := time.Now().Unix()
	noticeExec(t, f, `INSERT INTO push_devices(binding,installation,token_digest,channel,owner,session_digest,sealed,environment,language,enabled,last_seen)
 VALUES('desk-heartbeat','desk-heartbeat','desk-heartbeat','staff_apns',$1,$2,'','sandbox','zh',true,$3)`, staff.ID, api.Hash([]byte(c.Token)), now)
	background := view{Allowed: true, Pushable: true}
	check(background)
	noticeCount(t, f, "SELECT count(*) WHERE notification_desk_receiving($1,$2)", 1, staff.ID, now)
	online := view{Allowed: true, Pushable: true, Active: true, Foreground: true, Available: true}
	if got := beat("a", 1, true); got != online {
		t.Fatalf("foreground response = %+v, want %+v", got, online)
	}
	beat("b", 1, true)
	beat("a", 3, false)
	beat("a", 2, true)
	check(online) // The second tab is still visible.
	beat("b", 2, false)
	check(background) // Late arrival from tab A was ignored.
	beat("a", 4, true)
	noticeCount(t, f, "SELECT count(*) WHERE notification_foreground($1,$2)", 0, staff.ID, time.Now().Unix()+91)
	guest := f.guestClient(t)
	var th api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &th))
	must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: th.ID, Key: "first", Text: "人工"}, nil))
	noticeCount(t, f, "SELECT count(*) FROM support_threads WHERE id=$1 AND assigned=$2", 1, th.ID, staff.ID)
	online.Available = false
	check(online) // At capacity.
	save(1, "off")
	online.Active = false
	check(online)
	noticeCount(t, f, "SELECT count(*) WHERE notification_desk_receiving($1,$2)", 0, staff.ID, now)
	beat("a", 5, false)
	save(2, "schedule")
	const midnight int64 = 86400 - 8*3600
	noticeCount(t, f, "SELECT count(*) WHERE notification_on_duty($1,$2)", 1, staff.ID, midnight)
	noticeCount(t, f, "SELECT count(*) WHERE notification_on_duty($1,$2)", 0, staff.ID, midnight+7*3600)
	save(3, "on")
	noticeExec(t, f, "UPDATE notification_duty SET seat_enabled=false WHERE staff_id=$1", staff.ID)
	noticeCount(t, f, "SELECT count(*) WHERE notification_on_duty($1,$2) OR notification_desk_receiving($1,$2)", 0, staff.ID, now)
	noticeExec(t, f, "DELETE FROM staff_sessions WHERE staff_id=$1", staff.ID)
	noticeCount(t, f, "SELECT count(*) FROM notification_desk_presence WHERE session_digest=$1", 0, api.Hash([]byte(c.Token)))
	noticeCount(t, f, "SELECT count(*) WHERE notification_pushable($1,$2)", 0, staff.ID, now)
}

func TestDeskAppSession(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	c, staff := f.staffAccount(t, "native-desk", "support")
	pub, err := c.Key.PublicKey()
	must(t, err)
	const path = "/v1/admin/support/heartbeat"
	const ttl = int64(30 * 86400)
	now := time.Now().Unix()
	beat := func(seq int, visible bool) (int64, error) {
		var out struct {
			Expires int64 `json:"session_expires"`
		}
		var dest any
		if visible {
			dest = &out
		}
		err := c.Do(ctx, "POST", path, map[string]any{"view": "desk", "sequence": seq, "visible": visible}, dest)
		return out.Expires, err
	}
	// A generic staff token must not become renewable by sending app heartbeats.
	legacy, err := beat(1, true)
	must(t, err)
	expect(t, legacy == 0, "legacy was extended")
	login := func() api.StaffAuth {
		c.Token = ""
		var auth api.StaffAuth
		must(t, c.Do(ctx, "POST", "/v1/staff/login", map[string]any{"email": staff.Email, "password": "Dedicated-test-only-native-desk", "name": "app", "public_key": pub, "desk_app": true}, &auth))
		c.Token = auth.Token
		return auth
	}
	auth := login()
	expect(t, auth.Expires >= now+ttl && auth.Expires <= time.Now().Unix()+ttl, "initial lifetime")
	digest := api.Hash([]byte(c.Token))
	noticeExec(t, f, "UPDATE staff_sessions SET expires=$1 WHERE digest=$2", now+600, digest)
	_, err = beat(3, false)
	must(t, err)
	_, err = beat(2, true)
	must(t, err)
	noticeCount(t, f, "SELECT count(*) FROM staff_sessions WHERE digest=$1 AND expires=$2", 1, digest, now+600)
	renewed, err := beat(4, true)
	must(t, err)
	expect(t, renewed >= now+ttl && renewed <= time.Now().Unix()+ttl, "visible heartbeat failed")
	noticeExec(t, f, "UPDATE staff_sessions SET expires=$1 WHERE digest=$2", renewed-60, digest)
	repeated, err := beat(5, true)
	must(t, err)
	expect(t, repeated == renewed-60, "renewal not throttled")
	noticeExec(t, f, "UPDATE staff_sessions SET expires=$1 WHERE digest=$2", now-1, digest)
	_, err = beat(6, true)
	expect(t, err != nil, "expired session restored")
	login()
	must(t, f.admin.Do(ctx, "POST", "/v1/admin/staff/"+staff.ID+"/disable", nil, nil))
	_, err = beat(7, true)
	expect(t, err != nil, "disabled session restored")
	noticeCount(t, f, "SELECT count(*) FROM staff_sessions WHERE staff_id=$1", 0, staff.ID)
}
