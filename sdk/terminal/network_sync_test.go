package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func TestNetworkSync(t *testing.T) {
	first, second := api.Hash([]byte("first")), api.Hash([]byte("second"))
	var calls, mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/client/network" || r.Header.Get("Authorization") != "Bearer local" {
			t.Error("incorrect conditional request")
		}
		version, id := first, "first"
		switch mode.Load() {
		case 1:
			version, id = second, "second"
		case 2:
			http.Error(w, "retry", http.StatusServiceUnavailable)
			return
		case 3:
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(api.Error{Code: "unauthorized"})
			return
		case 4:
			json.NewEncoder(w).Encode(map[string]string{"version": second})
			return
		case 6:
			json.NewEncoder(w).Encode(api.Network{Version: "partial", Lines: []api.Line{}})
			return
		case 5:
			w.Header().Set("ETag", `"unexpected"`)
			w.WriteHeader(304)
			return
		}
		tag := `"` + version + `"`
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(304)
			return
		}
		if calls.Load() == 2 {
			t.Error("no ETag on foreground")
		}
		json.NewEncoder(w).Encode(api.Network{Version: version, Trust: []byte("test-ca"),
			Lines: []api.Line{{ID: id, Name: id, Address: "never-disclose:1234", ServerName: "private.example", Entrances: &api.Entrances{Fallback: []string{"alternate"}}}}})
	}))
	defer server.Close()
	m := &Engine{c: client.Client{Token: "local", Base: server.URL, HTTP: server.Client()}}
	m.sess.PreferredLine = "first"
	read := func(have string, force bool, want string, total int32) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"version": have, "force": force})
		raw := m.Invoke("networkSync", string(b))
		if !strings.Contains(raw, want) || strings.Contains(raw, "private.example") || strings.Contains(raw, "never-disclose") || strings.Contains(raw, "alternate") || strings.Contains(raw, "trust") || calls.Load() != total {
			t.Fatalf("wrong poll %d, want %d: %s", calls.Load(), total, raw)
		}
	}
	read("", false, first, 1)
	read(first, false, `"changed":false`, 1)
	read(first, true, `"changed":false`, 2)
	if m.sess.PreferredLine != "first" || m.networkCache.view.Lines[0].Address != "" {
		t.Fatal("stored raw network or lost selection")
	}
	m.networkCache.checked = time.Now().Add(-networkInterval)
	mode.Store(1)
	read(first, false, second, 3)
	if m.sess.PreferredLine != "first" {
		t.Fatal("a temporary withdrawal changed the choice to automatic")
	}
	read(first, false, second, 3) // a second view catches up to the tunnel
	for i, failure := range []int32{2, 4, 5, 6} {
		mode.Store(failure)
		read(second, true, "unavailable", int32(4+i))
		if m.networkCache.view.Version != second {
			t.Fatal("error discarded last network")
		}
	}
	mode.Store(3)
	read(second, true, "unauthorized", 8)
	if m.networkCache.view.Version != "" || m.c.Token != "" {
		t.Fatal("retained a revoked session")
	}
	read("", true, "unauthorized", 8)
}

func TestLegacyGroupDisplay(t *testing.T) {
	const id = "ln-b67570a528e9d2d4"
	n := api.Network{Version: api.Hash([]byte("legacy menu")), Lines: []api.Line{{ID: id, Name: "新加坡", Address: "private.example:443"}, {ID: "other", Name: "东京"}}, Groups: []api.Group{
		{ID: id, Lines: []string{id}},
		{ID: "asia", Lines: []string{id, "other"}},
		{ID: "ln-explicit", Lines: []string{"other"}},
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/client/overview":
			json.NewEncoder(w).Encode(map[string]any{"network": n, "test_extension": "intact"})
		case "/v1/client/network":
			json.NewEncoder(w).Encode(n)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	m := &Engine{c: client.Client{Token: "local", Base: server.URL, HTTP: server.Client()}}
	m.sess.PreferredGroup = id
	for _, op := range []string{"overview", "networkSync", "network"} {
		raw := m.Invoke(op, "{}")
		var display api.Network
		if op == "network" {
			if e := json.Unmarshal([]byte(raw), &display); e != nil {
				t.Fatal(e)
			}
		} else {
			var envelope struct {
				Network   api.Network
				Extension string `json:"test_extension"`
			}
			if e := json.Unmarshal([]byte(raw), &envelope); e != nil {
				t.Fatal(e)
			}
			if op == "overview" && envelope.Extension != "intact" {
				t.Fatal("overview fields lost")
			}
			display = envelope.Network
		}
		if display.Version != n.Version || len(display.Lines) != 2 || display.Lines[0].Name != "新加坡" || display.Lines[0].Address != "" || len(display.Groups) != 2 || display.Groups[0].ID != "asia" || display.Groups[1].ID != "ln-explicit" {
			t.Fatalf("incorrect %s display list: %s", op, raw)
		}
	}
	if m.sess.PreferredLine != id || m.sess.PreferredGroup != "" {
		t.Fatal("saved choice not converted to the exact line")
	}
}
