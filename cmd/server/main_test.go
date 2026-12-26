package main

import (
	"encoding/json"
	"fastcat.local/platform/network/protocol"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	w := httptest.NewRecorder()
	health(w, httptest.NewRequest("GET", "/v1/health", nil))
	var m map[string]string
	if json.Unmarshal(w.Body.Bytes(), &m) != nil || m["status"] != "ok" || m["transport"] != protocol.ALPN {
		t.Fatal(w.Body.String())
	}
}
