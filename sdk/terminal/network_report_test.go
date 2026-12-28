package terminal

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLocalDiagnosticProbes(t *testing.T) {
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/wait":
			close(entered)
			<-r.Context().Done()
		case "/trace":
			fmt.Fprintln(w, "ip=192.0.2.5\nloc=JP")
		case "/redirect":
			http.Redirect(w, r, "/ok", 302)
		case "/ok":
			w.WriteHeader(204)
		case "/short":
			io.Copy(w, strings.NewReader(strings.Repeat("a", 70000)))
		case "/speed":
			io.Copy(w, strings.NewReader(strings.Repeat("a", 4<<20)))
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		path, stage string
		code        int
		success     bool
	}{
		{"/trace", "region", 200, true}, {"/redirect", "test", 204, false}, {"/ok", "ipv4", 204, true},
		{"/short", "download", 200, false}, {"/speed", "download", 200, true},
	} {
		r := webProbe(t.Context(), nil, webTarget{"test", tc.stage, server.URL + tc.path, tc.code})
		if (r.Status == "ok") != tc.success || tc.stage == "region" && r.Region != "JP" || tc.path == "/speed" && !strings.HasSuffix(r.Value, " Mbps") {
			t.Fatalf("%s: %+v", tc.path, r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := new(Engine)
	m.stopTool.Store(&cancel)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		webProbe(ctx, nil, webTarget{"test", "test", server.URL + "/wait", 204})
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not start")
	}
	m.Invoke("stopTool", "")
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("stop queued behind request")
	}
}
