package main

import (
	"context"
	"net/http/httptest"
	"testing"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		return context.DeadlineExceeded
	}
	return f.err
}
func TestReadiness(t *testing.T) {
	for _, v := range []struct {
		db     database
		status int
	}{{nil, 503}, {fakeDB{context.DeadlineExceeded}, 503}, {fakeDB{}, 204}} {
		w := httptest.NewRecorder()
		ready(v.db)(w, httptest.NewRequest("GET", "/v1/ready", nil))
		if w.Code != v.status {
			t.Fatal(w.Code)
		}
	}
	for _, v := range []struct {
		addr            string
		compose, db, ok bool
	}{
		{"127.0.0.1:8080", false, false, true}, {"[::1]:3000", false, false, true}, {"0.0.0.0:8080", false, true, false}, {":8080", false, true, false},
		{"127.0.0.1:8080", true, false, false}, {"127.0.0.1:8080", true, true, true}, {"10.0.0.1:8080", true, true, false},
	} {
		addr, ok := endpoint(v.addr, v.compose, v.db)
		if v.ok != ok || ok && v.compose && addr != "0.0.0.0:8080" {
			t.Fatalf("%v: %q %v", v, addr, ok)
		}
	}
}
