package terminal

import (
	"context"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestGuestChatIsolation(t *testing.T) {
	for _, platform := range []string{"ios", "macos", "tvos", "windows", "linux"} {
		t.Run(platform, func(t *testing.T) {
			testGuestChatIsolation(t, platform)
		})
	}
}

func testGuestChatIsolation(t *testing.T, platform string) {
	var issued atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if r.Header.Get("X-FCP-Proof") == "" {
			t.Error("unsigned chat request")
		}
		switch r.URL.Path {
		case "/v1/support/guest":
			if auth != "" {
				t.Error("unexpected account")
			}
			issued.Add(1)
			fmt.Fprintf(w, `{"token":"visitor","expires":%d}`, time.Now().Unix()+7200)
		case "/v1/support/open", "/v1/support/status", "/v1/support/presence", "/v1/support/messages", "/v1/support/send", "/v1/support/read":
			if auth != "Bearer visitor" {
				t.Errorf("wrong session on %s", r.URL.Path)
			}
			fmt.Fprint(w, `{"id":"thread"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Platform: platform, Key: device{testKey(platform)}}}
	for _, denied := range []struct {
		name string
		desk bool
	}{{"unknown", false}, {platform, true}} {
		other := Engine{c: m.c}
		other.c.Platform = denied.name
		other.options.Desk = denied.desk
		if _, err := other.help(context.Background(), "supportOpen", nil, ""); err == nil || issued.Load() != 0 {
			t.Fatal("unexpected visitor request", denied)
		}
	}
	for _, op := range []string{"supportOpen", "supportStatus", "supportPresence", "supportMessages", "supportSend", "supportRead", "supportOpen"} {
		if _, err := m.help(context.Background(), op, nil, ""); err != nil {
			t.Fatal(op, err)
		}
	}
	if issued.Load() != 1 || m.c.Token != "" || m.sess.Session.Token != "" {
		t.Fatal("guest must stay separate and be reused")
	}
	for _, op := range []string{"supportConsent", "supportAssist", "supportSelfCheck"} {
		if _, err := m.help(context.Background(), op, nil, ""); err == nil {
			t.Fatal(op)
		}
	}
	m.guestChat.Expires = 1
	if _, err := m.help(context.Background(), "supportOpen", nil, ""); err != nil || issued.Load() != 2 {
		t.Fatal("expired guest", err)
	}
}
