package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"fastcat.local/platform/sdk/client"
)

func TestMemberTrafficHistory(t *testing.T) {
	const report = `{"quota":1024,"used":30,"days":[{"day":"2026-12-30","up":10,"down":5,"billed":30}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/v1/account/traffic" {
			t.Errorf("unexpected traffic request: %s %s", r.Method, r.URL.RequestURI())
		}
		io.WriteString(w, report)
	}))
	defer server.Close()
	m := Engine{c: client.Client{Base: server.URL, Token: "customer", Platform: "ios", Key: device{testKey("ios")}}}
	data, err := m.run(t.Context(), "traffic", json.RawMessage(`{"account":"ignored"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(data)
	if err != nil || string(body) != report {
		t.Fatalf("unexpected traffic response %s: %v", body, err)
	}
}
