package control_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/mobilepush"
	"fastcat.local/platform/sdk/client"
)

type mobileMock struct {
	mu       sync.Mutex
	paths    []string
	payloads []string
	next     int
}

func (m *mobileMock) RoundTrip(r *http.Request) (*http.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, e := io.ReadAll(r.Body)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	reply := func(status int, text string) (*http.Response, error) {
		return &http.Response{Request: r, ProtoMajor: 2, StatusCode: status, Header: http.Header{"Retry-After": {"75"}}, Body: io.NopCloser(strings.NewReader(text))}, nil
	}
	if r.URL.Scheme != "https" || r.Method != "POST" {
		return nil, fmt.Errorf("wrong request")
	}
	if r.URL.Host == "oauth2.googleapis.com" && r.URL.Path == "/token" && strings.Contains(string(body), "assertion=") {
		return reply(200, `{"access_token":"fake-fcm","expires_in":3600}`)
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("unexpected body")
	}
	switch r.URL.Host {
	case "api.push.apple.com", "api.sandbox.push.apple.com":
		if !strings.HasPrefix(r.Header.Get("Authorization"), "bearer ") || r.Header.Get("apns-topic") != "com.example.support" || r.Header.Get("apns-push-type") != "alert" {
			return nil, fmt.Errorf("missing APNs headers")
		}
		if strings.HasSuffix(r.URL.Path, strings.Repeat("0", 64)) {
			return reply(400, `{"reason":"BadDeviceToken"}`)
		}
	case "fcm.googleapis.com":
		if r.Header.Get("Authorization") != "Bearer fake-fcm" || r.URL.Path != "/v1/projects/sample-firebase/messages:send" {
			return nil, fmt.Errorf("missing FCM headers")
		}
		if strings.Contains(string(body), `"validate_only":true`) {
			return reply(400, `{"error":{"status":"INVALID_ARGUMENT"}}`)
		}
	default:
		return nil, fmt.Errorf("unexpected host")
	}
	m.paths = append(m.paths, r.URL.Host)
	m.payloads = append(m.payloads, string(body))
	n := m.next
	m.next = 0
	if n == 410 {
		return reply(410, `{"reason":"Unregistered"}`)
	}
	if n != 0 {
		return reply(n, `{"error":{"message":"not for display"}}`)
	}
	return reply(200, `{"name":"sent"}`)
}

type pushData = map[string]any

func testPushConfig(t *testing.T, f *fixture) *mobileMock {
	t.Helper()
	mock := &mobileMock{}
	f.svc.Push.Transport = mock
	for _, key := range []string{"APNS_KEY_FILE", "USER_APNS_KEY_FILE", "USER_FCM_SERVICE_ACCOUNT_FILE"} {
		t.Setenv(key, "")
	}
	return mock
}
func appleKey(t *testing.T) string {
	t.Helper()
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, e)
	return testPrivateKey(t, k)
}
func testPrivateKey(t *testing.T, k any) string {
	t.Helper()
	raw, e := x509.MarshalPKCS8PrivateKey(k)
	must(t, e)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
}
func testFirebase(t *testing.T) string {
	t.Helper()
	k, e := rsa.GenerateKey(rand.Reader, 2048)
	must(t, e)
	raw, e := json.Marshal(pushData{"type": "service_account", "project_id": "sample-firebase", "client_email": "support@sample-firebase.iam.gserviceaccount.com", "private_key": testPrivateKey(t, k), "token_uri": "https://ignored.invalid/"})
	must(t, e)
	return string(raw)
}
func pushInput(rev int, credential string) pushData {
	return pushData{"enabled": true, "config": mobilepush.Metadata{KeyID: "123456789A", TeamID: "098765432B", Topic: "com.example.support"}, "revision": rev, "credential": credential}
}

const pushBase = "/v1/admin/push/"

func TestPushManagement(t *testing.T) {
	f := newFixture(t, time.Minute)
	mock := testPushConfig(t, f)
	ctx := t.Context()
	staff, _ := f.staffAccount(t, "helpdesk", "support")
	ops, _ := f.staffAccount(t, "infrastructure", "ops")
	var all []pushData
	for _, c := range []client.Client{staff, ops} {
		expect(t, c.Do(ctx, "GET", "/v1/admin/push", nil, nil) != nil, "nonadmin accessed settings")
		expect(t, c.Do(ctx, "POST", pushBase+"staff_apns/save", pushData{"enabled": false, "revision": 0}, nil) != nil, "nonadmin disabled channel")
	}
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/push", nil, &all))
	expect(t, len(all) == 3 && all[0]["source"] == "environment" && all[1]["configured"] == false, "unexpected defaults")
	key := appleKey(t)
	firebase := testFirebase(t)
	for _, ch := range []string{"staff_apns", "user_apns", "user_fcm"} {
		post := func(action string, data pushData, out any) error {
			return f.admin.Do(ctx, "POST", pushBase+ch+"/"+action, data, out)
		}
		var v pushData
		expect(t, post("save", pushInput(0, ""), nil) != nil, "enabled without credentials")
		expect(t, post("save", pushInput(0, "bad"), nil) != nil, "invalid key accepted")
		credential := key
		if ch == "user_fcm" {
			credential = firebase
		}
		must(t, post("save", pushInput(0, credential), &v))
		expect(t, v["configured"] == true && v["has_credential"] == true && v["source"] == "database" && v["revision"] == float64(1), "incomplete save")
		raw, _ := json.Marshal(v)
		expect(t, !strings.Contains(string(raw), "PRIVATE KEY") && !strings.Contains(string(raw), `"credential"`), "credential leak")
		var sealed []byte
		must(t, f.db.QueryRow(ctx, "SELECT sealed FROM push_channels WHERE channel=$1", ch).Scan(&sealed))
		expect(t, len(sealed) > 80 && !strings.Contains(string(sealed), "PRIVATE KEY"), "key stored as plaintext")
		expect(t, post("save", pushInput(0, credential), nil) != nil, "stale overwrite")
		must(t, post("test", pushData{"revision": 1}, &v))
		expect(t, v["test_code"] == "PROVIDER_REACHED", "probe failed %v", v["test_code"])
		must(t, post("save", pushData{"revision": 1, "enabled": false}, &v))
		expect(t, v["configured"] == false && v["has_credential"] == true && v["test_code"] == "", "disable lost credential or retained probe")
		expect(t, post("test", pushData{"revision": 2}, nil) != nil, "probe while disabled")
		must(t, post("save", pushInput(2, ""), &v))
		expect(t, v["configured"] == true, "could not reenable")
		expect(t, post("reset", pushData{"revision": 3}, nil) != nil, "reset without confirmation")
		must(t, post("reset", pushData{"revision": 3, "confirmed": true}, &v))
		expect(t, v["revision"] == float64(4) && v["source"] == "environment" && v["configured"] == false, "reset did not restore environment")
		expect(t, post("save", pushInput(0, credential), nil) != nil, "revision reused")
	}
	expect(t, len(mock.payloads) == 0, "probe sent a notification")
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	must(t, os.WriteFile(path, []byte(key), 0600))
	t.Setenv("APNS_KEY_FILE", path)
	t.Setenv("APNS_TEAM_ID", "098765432B")
	t.Setenv("APNS_KEY_ID", "123456789A")
	t.Setenv("APNS_TOPIC", "com.example.support")
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/push", nil, &all))
	expect(t, all[0]["configured"] == true && all[1]["configured"] == false, "environment fallback failed")
}

func TestPushDelivery(t *testing.T) {
	f := newFixture(t, time.Minute)
	mock := testPushConfig(t, f)
	ctx := t.Context()
	desk, _ := f.staffAccount(t, "pushdesk", "support")
	guest := f.guestClient(t)
	other := f.guestClient(t)
	var thread api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	staff := client.SupportPush{Client: desk, Staff: true}
	user := client.SupportPush{Client: guest}
	foreign := client.SupportPush{Client: other}
	ios := api.PushRegistration{DeviceID: "staff_installation_01", Provider: "apns", Token: strings.Repeat("fe", 32), Enabled: true, Environment: "sandbox"}
	android := api.PushRegistration{DeviceID: "user_installation_01", Provider: "fcm", Token: strings.Repeat("test-fcm-00", 6), Thread: thread.ID, Enabled: true}
	_, e := foreign.Register(ctx, android)
	expect(t, e != nil, "another guest bound to a foreign thread")
	result, e := user.Register(ctx, android)
	must(t, e)
	expect(t, !result.Configured["fcm"], "unexpected provider")
	_, e = staff.Register(ctx, ios)
	must(t, e)
	var token []byte
	must(t, f.db.QueryRow(ctx, "SELECT sealed FROM push_devices WHERE channel='user_fcm'").Scan(&token))
	expect(t, !strings.Contains(string(token), android.Token), "device token stored in plaintext")
	send := func(by client.Client, key string) api.ChatMessage {
		t.Helper()
		path := "/v1/support/send"
		if by.Token == desk.Token {
			path = "/v1/admin/support/send"
		}
		var out api.ChatMessage
		must(t, by.Do(ctx, "POST", path, api.ChatPost{Thread: thread.ID, Key: key, Text: "private-message-do-not-forward"}, &out))
		return out
	}
	step := func(want bool) {
		t.Helper()
		got, err := control.ProcessOnePush(f.svc, ctx)
		must(t, err)
		expect(t, got == want, "unexpected claim %t", got)
	}
	state := func(seq int64, expected string, attempts int) {
		t.Helper()
		var got string
		var n int
		must(t, f.db.QueryRow(ctx, "SELECT state,attempts FROM push_jobs WHERE seq=$1", seq).Scan(&got, &n))
		expect(t, got == expected && n == attempts, "job %d state %s attempts %d", seq, got, n)
	}
	force := func() {
		t.Helper()
		_, e := f.db.Exec(ctx, "UPDATE push_jobs SET due=0 WHERE state='queued'")
		must(t, e)
	}
	msg := send(guest, "hello")
	send(guest, "hello")
	step(true)
	state(msg.Seq, "queued", 0)
	key := appleKey(t)
	for ch, credential := range map[string]string{"staff_apns": key, "user_apns": key, "user_fcm": testFirebase(t)} {
		must(t, f.admin.Do(ctx, "POST", pushBase+ch+"/save", pushInput(0, credential), nil))
	}
	force()
	step(true)
	step(false)
	state(msg.Seq, "sent", 1)
	expect(t, mock.paths[0] == "api.sandbox.push.apple.com" && strings.Contains(mock.payloads[0], "conversation.message"), "staff APNs")
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
	reply := send(desk, "reply")
	result, e = user.Status(ctx)
	must(t, e)
	expect(t, result.Configured["fcm"] && result.Unread == 1, "unread or configuration missing")
	_, e = user.Register(ctx, android)
	must(t, e)
	mock.next = 429
	step(true)
	state(reply.Seq, "queued", 1)
	step(false)
	force()
	step(true)
	state(reply.Seq, "sent", 2)
	expect(t, mock.paths[2] == "fcm.googleapis.com" && strings.Contains(mock.payloads[2], "support.reply"), "FCM")
	_, e = user.Presence(ctx, api.PushPresence{DeviceID: android.DeviceID, Thread: thread.ID, Foreground: true})
	must(t, e)
	send(desk, "visible")
	step(false)
	_, e = user.Presence(ctx, api.PushPresence{DeviceID: android.DeviceID})
	must(t, e)
	msg = send(desk, "seen")
	must(t, guest.Do(ctx, "POST", "/v1/support/read", api.ChatRead{Thread: thread.ID, Seq: msg.Seq}, nil))
	step(true)
	state(msg.Seq, "skipped", 0)
	send(desk, "binding")
	var next api.Thread
	must(t, other.Do(ctx, "POST", "/v1/support/open", nil, &next))
	android.Thread = next.ID
	_, e = foreign.Register(ctx, android)
	must(t, e)
	_, e = user.Unregister(ctx, android.DeviceID)
	must(t, e)
	step(false)
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM push_devices WHERE owner=$1", next.ID).Scan(&n))
	expect(t, n == 1, "old session removed the new binding")
	msg = send(guest, "retire")
	mock.next = 410
	step(true)
	state(msg.Seq, "failed", 1)
	send(guest, "retired")
	step(false)
	for _, payload := range mock.payloads {
		expect(t, !strings.Contains(payload, "private-message-do-not-forward"), "chat leaked to provider")
	}
}

func TestPushSessionRevocation(t *testing.T) {
	f := newFixture(t, time.Minute)
	mock := testPushConfig(t, f)
	ctx := t.Context()
	member := f.device(t)
	_, e := member.Login(ctx, mail, pass, "iOS")
	must(t, e)
	desk, _ := f.staffAccount(t, "named", "support")
	var thread api.Thread
	must(t, member.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	must(t, member.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: "ask", Text: "question"}, nil))
	must(t, desk.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
	must(t, f.admin.Do(ctx, "POST", pushBase+"user_apns/save", pushInput(0, appleKey(t)), nil))
	p := client.SupportPush{Client: member}
	_, e = p.Register(ctx, api.PushRegistration{DeviceID: "registered-device-001", Thread: thread.ID, Token: strings.Repeat("aa", 32), Provider: "apns", Enabled: true})
	must(t, e)
	for _, key := range []string{"before", "after"} {
		must(t, desk.Do(ctx, "POST", "/v1/admin/support/send", api.ChatPost{Thread: thread.ID, Key: key, Text: "reply"}, nil))
		if key == "after" {
			must(t, member.Do(ctx, "POST", "/v1/auth/logout", nil, nil))
		}
		var group sync.WaitGroup
		worker, cancel := context.WithCancel(ctx)
		for range 2 {
			group.Go(func() { f.svc.RunPush(worker) })
		}
		var n int
		for range 150 {
			must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM push_jobs WHERE state IN ('queued','sending')").Scan(&n))
			if n == 0 {
				break
			}
			time.Sleep(time.Millisecond * 20)
		}
		cancel()
		group.Wait()
		expect(t, n == 0, "job was never processed")
	}
	expect(t, len(mock.paths) == 1 && mock.paths[0] == "api.push.apple.com", "logout, concurrent claim or iOS callback failed")
}

type heldPushProbe struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *heldPushProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	h.once.Do(func() { close(h.started) })
	select {
	case <-h.release:
		return (&mobileMock{}).RoundTrip(r)
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

func TestPushConcurrentReplacement(t *testing.T) {
	f := newFixture(t, time.Minute)
	testPushConfig(t, f)
	h := &heldPushProbe{started: make(chan struct{}), release: make(chan struct{})}
	f.svc.Push.Transport = h
	ctx := t.Context()
	path := pushBase + "user_apns/"
	must(t, f.admin.Do(ctx, "POST", path+"save", pushInput(0, appleKey(t)), nil))
	result := make(chan error, 1)
	go func() { result <- f.admin.Do(ctx, "POST", path+"test", pushData{"revision": 1}, nil) }()
	release := sync.OnceFunc(func() { close(h.release) })
	defer release()
	select {
	case <-h.started:
	case <-time.After(3 * time.Second):
		t.Fatal("probe never started")
	}
	e := f.admin.Do(ctx, "POST", path+"test", pushData{"revision": 1}, nil)
	expect(t, errors.Is(e, api.Error{Code: "conflict"}), "overlapping probes allowed")
	must(t, f.admin.Do(ctx, "POST", path+"save", pushInput(1, appleKey(t)), nil))
	release()
	expect(t, errors.Is(<-result, api.Error{Code: "conflict"}), "obsolete probe saved")
	var views []pushData
	must(t, f.admin.Do(ctx, "GET", "/v1/admin/push", nil, &views))
	expect(t, views[1]["revision"] == float64(2) && views[1]["test_code"] == "" && views[1]["tested_at"] == float64(0), "probe applied to replacement")
}

func TestPushAssignmentAndRetries(t *testing.T) {
	f := newFixture(t, time.Minute)
	mock := testPushConfig(t, f)
	ctx := t.Context()
	must(t, f.admin.Do(ctx, "POST", pushBase+"staff_apns/save", pushInput(0, appleKey(t)), nil))
	agent, _ := f.staffAccount(t, "firstdesk", "support")
	second, _ := f.staffAccount(t, "seconddesk", "support")
	for i, c := range []client.Client{agent, second} {
		_, e := (client.SupportPush{Client: c, Staff: true}).Register(ctx, api.PushRegistration{
			DeviceID: fmt.Sprintf("staff-installation-%d", i), Provider: "apns", Token: strings.Repeat(fmt.Sprintf("%02x", 40+i), 32), Enabled: true,
		})
		must(t, e)
	}
	guest := f.guestClient(t)
	var thread api.Thread
	must(t, guest.Do(ctx, "POST", "/v1/support/open", nil, &thread))
	message := func(key string) int64 {
		var reply api.ChatMessage
		must(t, guest.Do(ctx, "POST", "/v1/support/send", api.ChatPost{Thread: thread.ID, Key: key, Text: "testing"}, &reply))
		return reply.Seq
	}
	drain := func(count int) {
		t.Helper()
		for i := 0; i <= count; i++ {
			ready, e := control.ProcessOnePush(f.svc, ctx)
			must(t, e)
			expect(t, ready == (i < count), "unexpected queue length, expected %d", count)
		}
	}
	must(t, second.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "busy", "capacity": 3}, nil))
	seqBusy := message("busy")
	noticeCount(t, f, "SELECT count(*) FROM push_jobs WHERE seq=$1", 1, seqBusy)
	must(t, second.Do(ctx, "POST", "/v1/admin/support/duty", map[string]any{"mode": "on", "revision": 1, "capacity": 3}, nil))
	message("start")
	must(t, agent.Do(ctx, "POST", "/v1/admin/support/"+thread.ID+"/claim", nil, nil))
	drain(3)
	expect(t, len(mock.paths) == 2, "assignment change ignored")
	seq := message("transient")
	for range 5 {
		mock.next = 503
		_, e := f.db.Exec(ctx, "UPDATE push_jobs SET due=0 WHERE seq=$1", seq)
		must(t, e)
		drain(1)
	}
	var n int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM push_jobs WHERE seq=$1 AND state='failed' AND attempts=5", seq).Scan(&n))
	expect(t, n == 1 && len(mock.paths) == 7, "retry limit ignored")
	seq = message("expire")
	_, e := f.db.Exec(ctx, "UPDATE push_jobs SET created=created-3601 WHERE seq=$1", seq)
	must(t, e)
	drain(1)
	expect(t, len(mock.paths) == 7, "expired alert sent")
	seq = message("visible")
	_, e = (client.SupportPush{Client: agent, Staff: true}).Presence(ctx, api.PushPresence{DeviceID: "staff-installation-0", Thread: thread.ID, Foreground: true})
	must(t, e)
	drain(0)
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM push_jobs WHERE seq=$1 AND state='skipped' AND code='VISIBLE'", seq).Scan(&n))
	expect(t, n == 1, "foreground transition did not cancel queued push")
}
