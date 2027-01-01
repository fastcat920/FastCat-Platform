package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestAssistRepair(t *testing.T) {
	for _, tc := range []struct{ title, op, want string }{
		{"refresh", "refresh_routes", "done"}, {"reset", "reset_selection", "done"}, {"changed", "refresh_routes", "rolled_back"},
		{"refused", "refresh_routes", "failed"}, {"relogin", "reset_selection", "failed"}, {"new-choice", "reset_selection", "failed"},
		{"valid", "reset_selection", "failed"}, {"empty", "refresh_routes", "failed"}, {"restricted", "reset_selection", "failed"},
		{"stale", "refresh_routes", "failed"}, {"malformed", "refresh_routes", "failed"}, {"arbitrary", "cmd", "failed"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			old, next := api.Hash([]byte("before")), api.Hash([]byte("after"))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/client/network" || r.Header.Get("Authorization") != "Bearer signed" {
					t.Error("unexpected action")
					w.WriteHeader(400)
					return
				}
				n := api.Network{Version: next, Lines: []api.Line{{ID: "valid", Address: "demo.invalid:123", Name: "active", ServerName: "demo.invalid"}}}
				switch tc.title {
				case "changed":
					if r.Header.Get("If-None-Match") != "" {
						n.Version = old
					}
				case "empty":
					n.Lines = nil
				case "malformed":
					n.Version = "?"
				case "restricted":
					n.Groups = []api.Group{{ID: "explicit", ManualOnly: true, Lines: []string{"valid"}, Primary: []string{"valid"}}}
				}
				json.NewEncoder(w).Encode(n)
			}))
			defer srv.Close()
			m := &Engine{c: client.Client{Token: "signed", Base: srv.URL, HTTP: srv.Client()}}
			m.sess.PreferredLine = "gone"
			m.sess.PreferredName = "Old"
			if tc.title == "valid" {
				m.sess.PreferredLine = "valid"
			}
			m.networkCache = networkCache{view: api.Network{Version: old}, base: srv.URL}
			s := assistSnapshot{c: m.c, line: m.sess.PreferredLine, version: old, configOK: true}
			check := func() bool {
				switch tc.title {
				case "refused":
					return false
				case "relogin":
					m.c.Token = "other"
				case "new-choice":
					m.sess.PreferredLine = "new"
				case "stale":
					m.networkCache.view.Version = "newer"
				}
				return true
			}
			got := m.repairAssistance(t.Context(), s, tc.op, check)
			if got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
			if got == "done" {
				if m.networkCache.view.Version != next || m.networkCache.view.Lines[0].Address != "" {
					t.Fatal("bad commit")
				}
				if tc.op == "reset_selection" {
					for _, key := range []string{"gone", "other", ""} {
						args, _ := json.Marshal(map[string]string{"version": next, "line": key})
						var out struct {
							Reset bool `json:"reset_selection"`
						}
						if json.Unmarshal([]byte(m.Invoke("networkSync", string(args))), &out) != nil || out.Reset != (key == "gone") {
							t.Fatalf("host selection %s: %+v", key, out)
						}
					}
				}
				if tc.op == "refresh_routes" && m.sess.PreferredLine != "gone" || tc.op == "reset_selection" && (m.sess.PreferredLine != "" || m.sess.PreferredName != "") {
					t.Fatal("preference")
				}
			} else if m.networkCache.view.Version == next || m.sess.PreferredLine == "" {
				t.Fatal("partial commit")
			}
		})
	}
}
