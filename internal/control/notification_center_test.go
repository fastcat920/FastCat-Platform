package control_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type noticeMailer struct {
	sent   atomic.Int64
	outage atomic.Bool
}

func (m *noticeMailer) Send(ctx context.Context, key string, v any) error {
	m.sent.Add(1)
	if m.outage.Load() {
		return errors.New("do not save provider details")
	}
	if data, ok := v.(map[string]string); !ok || data["subject"] == "" || data["recipient"] == "" || data["text"] == "" {
		return errors.New("invalid notice")
	}
	return nil
}
func noticeExec(t *testing.T, f *fixture, q string, a ...any) {
	t.Helper()
	_, err := f.db.Exec(t.Context(), q, a...)
	must(t, err)
}
func noticeCount(t *testing.T, f *fixture, q string, want int, a ...any) {
	t.Helper()
	var n int
	must(t, f.db.QueryRow(t.Context(), q, a...).Scan(&n))
	if n != want {
		t.Fatalf("wanted %d, got %d for %s", want, n, q)
	}
}
func noticeDrain(t *testing.T, f *fixture, ts int64) {
	t.Helper()
	for _, run := range []func(context.Context, int64) (bool, error){f.svc.ExpandOneNotice, f.svc.DeliverOneNotice} {
		for i := 0; i < 500; i++ {
			yes, err := run(t.Context(), ts)
			must(t, err)
			if !yes {
				break
			}
			if i == 499 {
				t.Fatal("queue did not drain")
			}
		}
	}
}
func TestNoticeCenterQueue(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	now := time.Now().Unix()
	m := &noticeMailer{}
	f.svc.Mailer = m
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","push","mail"],"mode":"priority"}',0)`)
	const simulate = "/v1/admin/notifications/simulate"
	var no int64
	must(t, f.db.QueryRow(ctx, "SELECT member_no FROM accounts WHERE email=$1", mail).Scan(&no))
	input := map[string]any{"kind": "system.test", "revision": 1, "member": no}
	var out struct {
		Channels []struct {
			Channel, Reason string
			Count           int
		}
	}
	must(t, f.admin.Do(ctx, "POST", simulate, input, &out))
	expect(t, len(out.Channels) == 3 && out.Channels[1].Reason != "" && out.Channels[1].Count == 0 && out.Channels[2].Count == 1, "simulation %+v", out)
	staff, _ := f.staffAccount(t, "deskpreview", "support")
	expect(t, staff.Do(ctx, "POST", simulate, input, nil) != nil, "simulation exposed to support")
	input["revision"] = 0
	expect(t, f.admin.Do(ctx, "POST", simulate, input, nil) != nil, "accepted old rule")
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.test'", 0)
	stmt := `SELECT notify_enqueue('system.test',$1,id,'{}',$2) FROM accounts WHERE email=$3`
	tx, err := f.db.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, stmt, "rolled-back", now, mail)
	must(t, err)
	must(t, tx.Rollback(ctx))
	noticeCount(t, f, "SELECT count(*) FROM notification_events WHERE kind='system.test'", 0)
	for range 3 {
		noticeExec(t, f, stmt, "first", now, mail)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for _, run := range []func(context.Context, int64) (bool, error){f.svc.ExpandOneNotice, f.svc.DeliverOneNotice} {
				for range 5 {
					if _, err := run(ctx, now); err != nil {
						t.Error(err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	noticeCount(t, f, "SELECT count(*) FROM notification_messages m JOIN notification_events e ON m.event_id=e.id WHERE e.kind='system.test'", 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail' AND state='accepted'", 1)
	expect(t, m.sent.Load() == 1, "duplicate transport")
	m.outage.Store(true)
	noticeExec(t, f, stmt, "second", now, mail)
	noticeDrain(t, f, now)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE code='MAIL_ERROR' AND state='queued'", 1)
	m.outage.Store(false)
	noticeDrain(t, f, now+6)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail' AND attempts=2 AND state='accepted'", 1)
	noticeExec(t, f, stmt, "revoked", now, mail)
	_, err = f.svc.ExpandOneNotice(ctx, now)
	must(t, err)
	noticeExec(t, f, "UPDATE accounts SET suspended=true WHERE email=$1", mail)
	noticeDrain(t, f, now)
	expect(t, m.sent.Load() == 3, "suspended account delivered")
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries WHERE channel='mail' AND code='REVOKED'", 1)
	must(t, f.svc.Migrate(ctx))
	noticeCount(t, f, "SELECT count(*) FROM notification_attempts WHERE code LIKE '%provider details%'", 0)
}

type noticeHTTP func(*http.Request) (*http.Response, error)

func (f noticeHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestNoticeCenterLegacyBot(t *testing.T) {
	mockCloud(t)
	f := newFixture(t, time.Minute)
	ctx := t.Context()
	var bot int64
	const secret = "123456:test-only-never-send-bot-credential"
	must(t, f.admin.Do(ctx, "POST", cloudDesk+"notify-channel-save", map[string]any{"name": "通知测试", "enabled": true, "token": secret, "chat_id": "-10019", "thread_id": 8}, &bot))
	noticeExec(t, f, "UPDATE notification_service_bot SET bot=$1,identity_id=123456", bot)
	noticeExec(t, f, "INSERT INTO notification_bindings SELECT id,$1,'30017',9,123456 FROM accounts WHERE email=$2", bot, mail)
	noticeExec(t, f, `INSERT INTO notification_rules VALUES('system.test',1,'{"enabled":true,"channels":["inbox","telegram","mail"],"mode":"priority"}',0)`)
	m := &noticeMailer{}
	f.svc.Mailer = m
	sent := 0
	f.svc.TelegramTransport = noticeHTTP(func(r *http.Request) (*http.Response, error) {
		sent++
		b, _ := io.ReadAll(r.Body)
		expect(t, strings.Contains(r.URL.Path, secret) && strings.Contains(string(b), "30017") && !strings.Contains(string(b), "thread_id"), "wrong chat")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	now := time.Now().Unix()
	noticeExec(t, f, `SELECT notify_enqueue('system.test','telegram',id,'{}',$1) FROM accounts WHERE email=$2`, now, mail)
	noticeDrain(t, f, now)
	expect(t, sent == 1 && m.sent.Load() == 0, "fallback duplicated telegram")
	noticeCount(t, f, `SELECT count(*) FROM notification_deliveries WHERE code='FALLBACK_NOT_NEEDED'`, 1)
	noticeCount(t, f, "SELECT count(*) FROM notification_deliveries d WHERE to_jsonb(d)::text LIKE $1", 0, "%"+secret+"%")
}
