package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIOrigins(t *testing.T) {
	var n, m atomic.Int32
	a := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1); w.WriteHeader(503) }))
	defer a.Close()
	b := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.Add(1); w.WriteHeader(204) }))
	defer b.Close()
	c := Client{Base: a.URL, HTTP: a.Client(), Origins: &Origins{}}
	until := time.Now().Unix() + 120
	c.Origins.Set([]string{a.URL, b.URL}, until)
	call := func(method string) error { return c.Do(context.Background(), method, "/v1/ready", nil, nil) }
	if call("GET") != nil || call("GET") != nil || n.Load() != 1 || m.Load() != 2 {
		t.Fatal("failover or affinity")
	}
	c.Origins = &Origins{}
	c.Origins.Set([]string{a.URL, b.URL}, until)
	if call("POST") == nil || m.Load() != 2 || call("GET") != nil || m.Load() != 3 {
		t.Fatal("write replay")
	}
	c.Origins.Set([]string{a.URL}, until)
	if call("GET") == nil || !c.Origins.Exhausted() {
		t.Fatal("removed origin reused")
	}
	c.Origins.Set([]string{b.URL}, 1)
	if call("GET") == nil {
		t.Fatal("expired")
	}
}
