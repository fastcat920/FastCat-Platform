package control

import (
	"net/http/httptest"
	"testing"
)

func TestDeskBrowserVersion(t *testing.T) {
	for _, tc := range []struct{ ua, os, version string }{
		{"Mozilla/5.0 (Windows NT 10.0) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.1.3", "Windows", "Edge 131.0.1.3"},
		{"Mozilla/5.0 (iPhone) Version/18.2 Mobile Safari/604.1", "iOS", "Safari 18.2"},
		{"Mozilla/5.0 (Linux; Android 14) Chrome/123.0.0.0 Mobile Safari/537.36", "Android", "Chrome 123.0.0.0"},
		{"private token", "", ""},
	} {
		q := &request{r: httptest.NewRequest("POST", "/", nil)}
		q.r.Header.Set("User-Agent", tc.ua)
		if e := messageEnvironment(q); e.OS != tc.os || e.Version != tc.version || e.Kind != "web" {
			t.Errorf("%+v", e)
		}
	}
}
