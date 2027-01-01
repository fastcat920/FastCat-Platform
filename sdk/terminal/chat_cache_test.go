package terminal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func testMemberEngine(dir, token string) *Engine {
	m := &Engine{options: config{ChatDir: dir}}
	m.sess.Session = api.Session{Token: token, Expires: time.Now().Add(time.Hour).Unix()}
	m.c.Token = token
	m.startHistory(m.sess.Session, false)
	return m
}
func cachedWindow(t *testing.T, m *Engine, before int) memberSnapshot {
	t.Helper()
	var page memberSnapshot
	if json.Unmarshal([]byte(m.Invoke("supportCached", fmt.Sprintf(`{"thread":"thread","before":%d}`, before))), &page) != nil {
		t.Fatal("invalid window")
	}
	return page
}
func historyFixture(lo, hi int, more bool) api.ChatPage {
	p := api.ChatPage{Thread: api.Thread{ID: "thread", Round: 1, Owner: "seat", OwnerAvatar: []byte("avatar"), RefreshID: "secret", RefreshUntil: 1, DiagnoseUntil: 1, Note: "staffnote"}, More: more,
		Assistance: "diagnose", AssistanceSeq: 123, OwnKeys: map[string]string{"1": "test-key"}, Quotes: map[string]api.ChatMessage{}}
	for i := lo; i <= hi; i++ {
		p.Messages = append(p.Messages, api.ChatMessage{Seq: int64(i), At: 1, Name: "seat", Text: "text-fixture", Actor: "internal", Round: 1})
	}
	return p
}
func TestMemberHistoryWindowAndPersistence(t *testing.T) {
	dir := t.TempDir()
	m := testMemberEngine(dir, "session1")
	h := m.history.Load()
	thread := api.ChatCursor{Thread: "thread"}
	h.merge(thread, historyFixture(151, 210, true))
	for _, end := range []int{150, 90, 30} {
		h.merge(api.ChatCursor{Thread: "thread", Before: int64(end + 1)}, historyFixture(max(1, end-59), end, end > 60))
	}
	p := historyFixture(211, 212, false)
	p.Quotes["212"] = api.ChatMessage{Seq: 201, Text: "quoted", Actor: "forbidden"}
	h.merge(api.ChatCursor{Thread: "thread", After: 210}, p)
	h.merge(thread, historyFixture(153, 212, true))
	if len(h.data.Messages) != 200 || h.data.Messages[0].Seq != 13 {
		t.Fatal("trim", len(h.data.Messages))
	}
	for _, start := range []int{163, 113, 63, 13} {
		before := start + 50
		if start == 163 {
			before = 0
		}
		d := cachedWindow(t, m, before)
		if len(d.Messages) != 50 || d.Messages[0].Seq != int64(start) || !d.More {
			t.Fatal("window", start)
		}
	}
	if cachedWindow(t, m, 13).Thread.ID != "" || cachedWindow(t, m, 999).Thread.ID != "" {
		t.Fatal("unknown cursor served")
	}
	if m.Invoke("supportDraft", `{"thread":"thread","round":1,"text":"draft-fixture","reply_to":202}`) != "true" {
		t.Fatal("draft")
	}
	raw, e := os.ReadFile(h.file)
	stat, _ := os.Stat(h.file)
	if e != nil || stat.Mode().Perm()&0077 != 0 || strings.Contains(string(raw), "text-fixture") || strings.Contains(string(raw), "draft-fixture") {
		t.Fatal("cache file")
	}
	restored := testMemberEngine(dir, "session1")
	d := cachedWindow(t, restored, 0)
	if d.Draft == nil || d.Draft.Text != "draft-fixture" || d.Draft.Quote == nil || d.Draft.Quote.Seq != 202 || d.Quotes["212"].Text != "quoted" || d.Thread.Owner != "seat" || string(d.Thread.OwnerAvatar) != "avatar" {
		t.Fatal("missing presentation data")
	}
	for _, forbidden := range []string{"secret", "test-key", "staffnote", "internal", "forbidden", "assistance", "session1"} {
		if strings.Contains(restored.Invoke("supportCached", ""), forbidden) {
			t.Fatal("leak", forbidden)
		}
	}
	if d.Thread.RefreshUntil != 0 || d.Thread.DiagnoseUntil != 0 {
		t.Fatal("stale permission")
	}
	if cachedWindow(t, testMemberEngine(dir, "session2"), 0).Thread.ID != "" {
		t.Fatal("session leak")
	}
	raw[len(raw)/2] ^= 1
	if os.WriteFile(h.file, raw, 0600) != nil || cachedWindow(t, testMemberEngine(dir, "session1"), 0).Thread.ID != "" {
		t.Fatal("tampered history readable")
	}
	next := p.Thread
	next.Round++
	h.status(client.Client{}, next, false)
	if cachedWindow(t, m, 0).Draft != nil || m.Invoke("supportDraft", `{"thread":"thread","round":1,"text":"stale"}`) == "true" {
		t.Fatal("previous consultation")
	}
	m.clear()
	if _, err := os.Stat(h.file); !os.IsNotExist(err) || cachedWindow(t, m, 0).Thread.ID != "" {
		t.Fatal("logout retained chat")
	}
}
func TestMemberHistoryLocalReadsAndPrefetch(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	unblock := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-FCP-Assist") != "" {
			t.Error("silent preload advertised visible assistance")
		}
		if r.URL.Path != "/v1/support/messages" || r.Header.Get("Authorization") != "Bearer member" {
			t.Error("unexpected side effect", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-unblock:
		case <-r.Context().Done():
			return
		}
		p := historyFixture(1, 2, false)
		p.Thread.Latest = 1
		p.Thread.Unread = 1
		json.NewEncoder(w).Encode(p)
	}))
	defer server.Close()
	m := testMemberEngine(t.TempDir(), "member")
	h := m.history.Load()
	c := client.Client{Base: server.URL, HTTP: server.Client(), Token: "member", Key: device{testKey("user")}}
	c.LiveAssistance = true
	h.status(c, api.Thread{}, true)
	if calls.Load() != 0 || h.warm != nil {
		t.Fatal("created a chat")
	}
	thread := historyFixture(1, 2, false).Thread
	thread.Latest = 1
	thread.Unread = 1
	h.status(c, thread, true)
	h.status(c, thread, true)
	select {
	case <-started:
	case <-time.After(time.Second * 2):
		t.Fatal("prefetch failed")
	}
	m.mu.Lock()
	local := make(chan string, 1)
	go func() { local <- m.Invoke("supportCached", "") }()
	select {
	case <-local:
	case <-time.After(time.Second):
		t.Error("local read blocked")
	}
	m.mu.Unlock()
	close(unblock)
	for start := time.Now(); len(cachedWindow(t, m, 0).Messages) < 2; {
		if time.Since(start) > 2*time.Second {
			t.Fatal("sync")
		}
		time.Sleep(time.Millisecond)
	}
	h.status(c, thread, true)
	if calls.Load() != 1 || h.warm != nil || cachedWindow(t, m, 0).Thread.Unread != 1 {
		t.Fatal("duplicate fetch or changed receipt")
	}
	h.expires = 1
	if cachedWindow(t, m, 0).Thread.ID != "" {
		t.Fatal("expired")
	}
}
func TestMemberHistoryGuestAndStalePages(t *testing.T) {
	m := &Engine{options: config{ChatDir: t.TempDir()}}
	m.startHistory(api.Session{Token: "guest", Expires: time.Now().Unix() + 90}, true)
	h := m.history.Load()
	h.merge(api.ChatCursor{Thread: "thread"}, historyFixture(31, 90, true))
	h.merge(api.ChatCursor{Thread: "thread", Before: 5}, historyFixture(1, 4, false))
	h.merge(api.ChatCursor{Thread: "thread", After: 1}, historyFixture(2, 3, false))
	if h.file != "" || len(h.data.Messages) != 60 {
		t.Fatal("guest history")
	}
	h.merge(api.ChatCursor{Thread: "thread"}, historyFixture(160, 219, true))
	if len(h.data.Messages) != 60 || h.data.Messages[0].Seq != 160 {
		t.Fatal("gap merged")
	}
	h.data.Updated = time.Now().Add(-historyAge - time.Hour).Unix()
	if cachedWindow(t, m, 0).Thread.ID != "" {
		t.Fatal("stale")
	}
	m.startHistory(api.Session{Token: "member", Expires: time.Now().Unix() + 90}, false)
	if cachedWindow(t, m, 0).Thread.ID != "" {
		t.Fatal("visitor carried into signed-in state")
	}

}

func TestMemberHistoryUnreadReplayAndReceipts(t *testing.T) {
	dir := t.TempDir()
	m := testMemberEngine(dir, "example")
	h := m.history.Load()
	p := historyFixture(1, 3, true)
	for i := range p.Messages {
		p.Messages[i].Seq = int64(10 * (i + 1))
		p.Messages[i].Staff = true
	}
	p.Thread.Unread = 3
	h.merge(api.ChatCursor{Thread: "thread"}, p)
	// The requesting client rechecks from seq 20 with an after=19 cursor.
	// Global sequence 19 belongs to a different thread.
	p.Messages = append(p.Messages[1:], api.ChatMessage{Seq: 45, Staff: true, Round: 1, Text: "new"})
	p.Thread.Unread = 4
	p.More = false
	h.merge(api.ChatCursor{Thread: "thread", After: 19}, p)
	got := cachedWindow(t, m, 0)
	if len(got.Messages) != 4 || got.Messages[0].Seq != 10 || got.Messages[3].Seq != 45 || !got.More {
		t.Fatal("lost replay", got.Messages)
	}
	h.acknowledged(api.ChatRead{Thread: "other", Seq: 45})
	h.acknowledged(api.ChatRead{Thread: "thread", Seq: 20})
	h.acknowledged(api.ChatRead{Thread: "thread", Seq: 10})
	if d := cachedWindow(t, testMemberEngine(dir, "example"), 0); d.Thread.Seen != 20 || d.Thread.Unread != 2 {
		t.Fatal("failed to remember visible boundary")
	}
	text := strings.Repeat("早", 300)
	draft := fmt.Sprintf(`{"thread":"thread","round":1,"text":"draft","reply_to":5,"quote":{"round":1,"seq":5,"actor":"private","text":"%s"}}`, text)
	if m.Invoke("supportDraft", draft) != "true" {
		t.Fatal("draft rejected")
	}
	d := cachedWindow(t, testMemberEngine(dir, "example"), 0)
	if d.Draft == nil || d.Draft.Quote == nil || len([]rune(d.Draft.Quote.Text)) != 160 || d.Draft.Quote.Actor != "" {
		t.Fatal("missing safe older snippet")
	}
	h.data.Updated = time.Now().Add(-historyAge - time.Hour).Unix()
	p.Thread.Owner = "changed"
	h.status(client.Client{}, p.Thread, false)
	if got := cachedWindow(t, m, 0); got.Draft != nil || len(got.Messages) > 0 {
		t.Fatal("status revived stale content")
	}
}

func TestMemberHistoryPreloadRetriesSameSecond(t *testing.T) {
	m := testMemberEngine(t.TempDir(), "account")
	h := m.history.Load()
	p := historyFixture(1, 1, false)
	p.Thread.Latest = 1
	h.merge(api.ChatCursor{Thread: "thread"}, p)
	p.Thread.Unread = 1
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/support/messages" {
			t.Error("preload side effect")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		result := historyFixture(2, 2, false)
		result.Thread = p.Thread
		json.NewEncoder(w).Encode(result)
	}))
	defer srv.Close()
	c := client.Client{Base: srv.URL, HTTP: srv.Client(), Token: "account", Key: device{testKey("user")}}
	for start := time.Now(); len(cachedWindow(t, m, 0).Messages) < 2; {
		if time.Since(start) > 3*time.Second {
			t.Fatal("same-second retry was dropped")
		}
		h.status(c, p.Thread, true)
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected requests", calls.Load())
	}
}

func TestMemberHistoryExpiredPhoto(t *testing.T) {
	m := testMemberEngine(t.TempDir(), "member")
	h := m.history.Load()
	h.merge(api.ChatCursor{Thread: "thread"}, historyFixture(1, 2, false))
	file := strings.Repeat("b", 48)
	h.photos = map[string]json.RawMessage{file: json.RawMessage("123")}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/support/files/"+file {
			t.Error("unexpected request")
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, "{\"code\":\"not_found\"}")
	}))
	defer server.Close()
	c := client.Client{Base: server.URL, HTTP: server.Client(), Token: "member", Key: device{testKey("user")}}
	photo, err := m.memberRequest(context.Background(), c, "supportImage", nil, file)
	if err != nil || string(photo.(json.RawMessage)) != "123" || calls.Load() != 0 {
		t.Fatal("image cache missed")
	}
	h.data.Updated = time.Now().Add(-historyAge).Unix()
	if _, err := m.memberRequest(context.Background(), c, "supportImage", nil, file); err == nil || calls.Load() != 1 || len(h.photos) != 0 {
		t.Fatal("stale image restored")
	}
}

func BenchmarkMemberChatPreview(b *testing.B) {
	m := testMemberEngine("", "account")
	p := historyFixture(1, 200, true)
	for i := range p.Messages {
		p.Messages[i].Text = strings.Repeat("模拟历史消息", 15)
	}
	m.history.Load().merge(api.ChatCursor{Thread: "thread"}, p)
	b.ResetTimer()
	for b.Loop() {
		if len(m.Invoke("supportCached", "")) < 1000 {
			b.Fatal("empty preview")
		}
	}
}
