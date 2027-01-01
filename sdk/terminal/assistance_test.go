package terminal

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestAssistReportRedaction(t *testing.T) {
	now := time.Now()
	at := func(n time.Duration) string { return now.Add(-n).Format("2006-01-02 15:04:05") }
	events := []toolEvent{{Action: "connect", Code: "timeout", At: at(time.Minute), Count: 1},
		{Action: "disconnect", At: at(time.Hour), Count: 1, OK: true}, {Action: "session-secret", At: at(time.Second), Count: 1, OK: true},
		{Action: "connect", At: at(time.Second), Code: "private@example.invalid", Count: 1}}
	logs := assistLogs(events, now)
	if len(logs) != 1 || logs[0].Code != "timeout" {
		t.Fatal(logs)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/account":
			json.NewEncoder(w).Encode(api.Account{Email: "private@example.invalid", Plan: "private", Quota: 100})
		case "/v1/client/network":
			json.NewEncoder(w).Encode(api.Network{Lines: []api.Line{}})
		default:
			t.Error("unexpected probe", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	m := Engine{}
	s := assistSnapshot{c: client.Client{Base: server.URL}, configOK: true, events: logs}
	for _, scope := range []string{"basic", "deep"} {
		out, _ := m.assistReport(t.Context(), s, scope, func() bool { return true })
		raw, _ := json.Marshal(out)
		if !out.Valid(scope) || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte("127.0.0.1")) || (scope == "deep") != (len(out.Events) == 1) {
			t.Fatal(string(raw))
		}
	}
	p := displayPage(api.Thread{}, nil, false, api.ChatPage{Remote: &api.AssistState{Tasks: []api.AssistTask{{ID: "work"}}}})
	if p.Remote != nil {
		t.Fatal("task in cache")
	}
	if (api.AssistLog{Action: "connect", Count: 1, Code: strings.Repeat("a", 500)}).Valid() {
		t.Fatal("log injection")
	}
}
