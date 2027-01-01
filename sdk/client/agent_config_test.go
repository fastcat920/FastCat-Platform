package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"fastcat.local/platform/api"
)

func TestAgentConfigCompatibility(t *testing.T) {
	live := api.Deployment{Agent: "exit-a", Revision: 7, Spec: json.RawMessage(`{"port":30501}`)}
	next := api.Deployment{Agent: "exit-a", Revision: 8, Spec: json.RawMessage(`{"port":30502}`)}
	other, empty := live, live
	other.Agent = "exit-b"
	empty.Spec = nil
	const tag = `"exit-a-7"`
	for _, tc := range []struct {
		name                 string
		cached               api.Deployment
		requestTag, replyTag string
		status               int
		want                 api.Deployment
		reject               bool
	}{
		{"unchanged", live, tag, tag, 304, live, false},
		{"legacy-panel", live, tag, "", 200, next, false},
		{"other-service", other, "", "", 200, next, false},
		{"no-spec", empty, "", "", 200, next, false},
		{"missing-tag", live, tag, "", 304, api.Deployment{}, true},
		{"wrong-tag", live, tag, `"exit-b-7"`, 304, api.Deployment{}, true},
		{"cold-start", api.Deployment{}, "", tag, 304, api.Deployment{}, true},
		{"revoked", live, tag, tag, 401, api.Deployment{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-FCP-Agent") != live.Agent || r.Header.Get("If-None-Match") != tc.requestTag || r.URL.Path != "/v1/agent/config" {
					t.Error("unexpected agent, conditional header or path")
				}
				if tc.replyTag != "" {
					w.Header().Set("ETag", tc.replyTag)
				}
				w.WriteHeader(tc.status)
				if tc.status == 200 {
					_ = json.NewEncoder(w).Encode(next)
				}
			}))
			defer srv.Close()
			c := Client{Base: srv.URL, Agent: live.Agent}
			got, err := c.AgentConfig(t.Context(), tc.cached)
			if (err != nil) != tc.reject || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("deployment %+v error %v", got, err)
			}
		})
	}
}

func TestAgentPresenceNegotiation(t *testing.T) {
	var advertised atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"exit-1"`)
		if advertised.Load() {
			w.Header().Set("X-FCP-Device-Presence", "1")
		}
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(304)
			return
		}
		_, _ = w.Write([]byte(`{"agent":"exit","revision":1,"spec":{"port":23456}}`))
	}))
	defer srv.Close()
	c := Client{Base: srv.URL, Agent: "exit"}
	var d api.Deployment
	for _, want := range []bool{true, true, false, true} {
		advertised.Store(want)
		var e error
		d, e = c.AgentConfig(t.Context(), d)
		if e != nil || d.DevicePresence != want || d.Revision != 1 {
			t.Fatal(d, e)
		}
	}
}
