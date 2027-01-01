package terminal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/sdk/client"
)

func menuBody(id, op string) string {
	b, _ := json.Marshal(menuRequest{ID: id, Scope: memberScope("member"), Op: op, Args: json.RawMessage(`{"page":2,"guideReader":true}`)})
	return string(b)
}

func TestMenuDoesNotSerializePageIO(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer member" || r.Header.Get("X-FCP-Proof") == "" {
			t.Error("no member proof")
		}
		switch r.URL.Path {
		case "/v1/devices/roster":
			close(started)
			<-r.Context().Done()
		case "/v1/account/traffic":
			fmt.Fprint(w, `{"used":92}`)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "member", Platform: "android", Key: device{testKey("android")}, HTTP: server.Client()}}
	defer m.cancelMenus()
	read := make(chan string, 1)
	go func() { read <- m.Invoke("menuRead", menuBody("a", "devices")) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("device request not started")
	}
	second := make(chan string, 1)
	go func() { second <- m.Invoke("menuRead", menuBody("b", "traffic")) }()
	select {
	case got := <-second:
		if got != `{"used":92}` {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("traffic blocked by devices")
	}
	if !strings.Contains(m.Invoke("menuRead", menuBody("a", "orders")), "error") {
		t.Error("duplicate ID accepted")
	}
	m.Invoke("menuCancel", `"a"`)
	select {
	case got := <-read:
		if !strings.Contains(got, "error") {
			t.Error("cancel delivered data")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("left page still running")
	}
	if _, ok := m.menuReads.Load("a"); ok {
		t.Error("request leaked")
	}
	if m.c.Token != "member" {
		t.Error("canceled read changed session")
	}
}
func TestMenuReadOnlyAndAccountBoundary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected %s", r.URL); w.WriteHeader(500) }))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "member", HTTP: server.Client()}}
	for _, op := range []string{"cancel", "checkout", "pay", "logout", "revoke", "noticeSave", "toolChange", "connect", "admin", "quote"} {
		if !strings.Contains(m.Invoke("menuRead", menuBody("a", op)), "error") {
			t.Fatal(op)
		}
	}
	m.options.Desk = true
	if !strings.Contains(m.Invoke("menuRead", menuBody("a", "devices")), "error") {
		t.Fatal("staff allowed")
	}
	m.options.Desk = false
	m.c.Token = "other"
	if !strings.Contains(m.Invoke("menuRead", menuBody("a", "devices")), "error") {
		t.Fatal("account changed")
	}
}
func TestMenuExpiredSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"code":"unauthorized"}`)
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "member", HTTP: server.Client()}}
	if got := m.Invoke("menuRead", menuBody("a", "devices")); got != `{"error":"unauthorized"}` || m.SavedSession() != "" {
		t.Fatal(got)
	}
}

func TestMenuOldUnauthorizedCannotClearNextSession(t *testing.T) {
	started, respond := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-respond
		w.WriteHeader(401)
		fmt.Fprint(w, `{"code":"unauthorized"}`)
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "member", HTTP: server.Client()}}
	result := make(chan string, 1)
	go func() { result <- m.Invoke("menuRead", menuBody("stale", "traffic")) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(respond)
		t.Fatal("no request")
	}
	m.mu.Lock()
	m.c.Token = "second"
	m.mu.Unlock()
	close(respond)
	if strings.Contains(<-result, "unauthorized") || m.c.Token != "second" {
		t.Error("stale request invalidated the active account")
	}
}
