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

func TestForegroundSignalIsBoundToLoginAndNeverBlocksVPN(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	now := time.Now().UnixMilli()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/devices/presence" || r.Header.Get("Authorization") != "Bearer member" || r.Header.Get("X-FCP-Proof") == "" {
			t.Errorf("unexpected request %s", r.URL)
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["foreground"] != false || body["at_ms"] != float64(now) {
			t.Errorf("unexpected signal %+v", body)
		}
		close(started)
		<-finish
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"unauthorized"}`)
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "member", HTTP: server.Client(), Platform: "ios", Key: device{testKey("ios")}}}
	call := func(scope string, at int64) string {
		return m.Invoke("devicePresence", fmt.Sprintf(`{"foreground":false,"scope":%q,"at_ms":%d}`, scope, at))
	}
	for _, s := range []string{call("old", now), call(memberScope("member"), now-65000), m.Invoke("devicePresence", "{}")} {
		if !strings.Contains(s, "invalid_input") {
			t.Fatal(s)
		}
	}
	result := make(chan string, 1)
	go func() { result <- call(memberScope("member"), now) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(finish)
		t.Fatal("missing signed request")
	}
	if !m.mu.TryLock() {
		close(finish)
		t.Fatal("presence serialized VPN commands")
	}
	m.c.Token = "new"
	m.mu.Unlock()
	close(finish)
	if s := <-result; !strings.Contains(s, "error") || m.c.Token != "new" {
		t.Fatal(s)
	}
}
