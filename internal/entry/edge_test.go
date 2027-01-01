package entry

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fastcat.local/platform/internal/devicegeo"
)

func TestOrigin(t *testing.T) {
	for _, v := range []string{"https://u@example.test", "https://example.test:", "https://a.test?q", "https://a.test/", "https://a.test#", "https://a.test:65536", "http://example.test", "https://0177.1", "https://[garbage]", "https://a..test", "https://a\\@b", "https://a%40b", "https://[::ffff:127.0.0.1]", "http://127.0.0.1:8080"} {
		if _, ok := Origin(v, false); ok {
			t.Fatalf("invalid %s", v)
		}
	}
	for v, want := range map[string]string{"http://127.0.0.1:8080": "http://127.0.0.1:8080", "https://A.B:443": "https://a.b", "https://[::1]:5443": "https://[::1]:5443", "https://10.20.1.2": "https://10.20.1.2"} {
		if got, ok := Origin(v, true); !ok || got != want {
			t.Fatalf("canonical %s: %s", v, got)
		}
	}
}

func TestEdgeSurfaces(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "forbidden")
		if r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-FCP-Proof") != "test" {
			t.Error("wrong headers")
		}
		io.WriteString(w, r.Host+r.RequestURI)
		io.Copy(w, r.Body)
	}))
	defer server.Close()
	proxy, e := Proxy(server.URL, server.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	static := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	hosts := map[string]string{"website": "https://www.invalid", "member": "https://web.invalid", "api": "https://app.invalid", "admin": "https://ops.invalid", "agent": "https://node.invalid", "payment": "https://pay.invalid"}
	h, e := Handler(hosts, static, proxy)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct {
		host, path string
		code       int
	}{
		{"www", "/", 204}, {"www", "/v1/public/downloads", 200}, {"www", "/v1/auth/web", 404},
		{"web", "/v1/admin/me", 404}, {"web", "/v1/web/overview", 200}, {"web", "/v1/auth/web", 200},
		{"app", "/v1/client/network", 200}, {"app", "/v1/agent/config", 404}, {"app", "/v1/staff/login", 404},
		{"app", "/oss/fastcat.json", 200}, {"app", "/oss/fastcat-v2.json", 200}, {"ops", "/oss/fastcat-v2.json", 404},
		{"ops", "/v1/staff/login", 200}, {"ops", "/v1/orders", 404},
		{"ops", "/agent-dist/managed/sha256", 200}, {"ops", "/v1/admin/me", 200}, {"node", "/v1/admin/me", 404},
		{"node", "/agent-dist/install.sh", 200}, {"node", "/v1/enroll", 200}, {"node", "/v1/agent/usage", 200},
		{"app", "/v1/hooks/aliyun/12?key=callback", 200}, {"ops", "/v1/hooks/aliyun/12?key=callback", 404},
		{"web", "/v1/hooks/aliyun/12?key=callback", 404}, {"app", "/v1/hooks/aliyun/0", 404},
		{"app", "/v1/hooks/aliyun/12/nested", 404}, {"app", "/v1/hooks/aliyun/12", 404},
		{"pay", "/v1/payments/epay/notify?a=1&c=%2B", 200}, {"pay", "/v1/payments/callback", 200},
		{"pay", "/v1/public/entry", 404}, {"pay", "/", 404}, {"other", "/", 404},
		{"www", "/v1/public/../admin/me", 404}, {"web", "/v1/auth/%2e%2e/admin", 404},
		{"www", "/v1/public%2fadmin", 404}, {"ops", "/v1/admin/me?auth=wrong", 404},
	} {
		method := "GET"
		if strings.HasSuffix(v.path, "/enroll") || (strings.HasPrefix(v.path, "/v1/hooks/") && v.path != "/v1/hooks/aliyun/12") {
			method = "POST"
		}
		req := httptest.NewRequest(method, v.path, strings.NewReader("bytes"))
		req.Host = v.host + ".invalid"
		for _, key := range []string{"X-Forwarded-For", "Cookie", "X-Real-IP", "X-FCP-Proof"} {
			req.Header.Set(key, "test")
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != v.code || out.Header().Get("Set-Cookie") != "" || out.Code == 200 && out.Body.String() != req.Host+v.path+"bytes" {
			t.Fatalf("%+v got %d %q", v, out.Code, out.Body.String())
		}
	}
	if _, e := Proxy("http://public.invalid", nil); e == nil {
		t.Fatal("untrusted upstream")
	}
	if _, e := Handler(map[string]string{"all": "https://any.invalid"}, static, proxy); e == nil {
		t.Fatal("unknown surface")
	}
}

func TestDevicePeerProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Real-IP") != "" || r.Header.Get("CF-Connecting-IP") != "" || len(r.Header.Values("X-Forwarded-For")) > 1 {
			t.Error("unexpected network headers")
		}
		_, _ = io.WriteString(w, r.Header.Get("X-Forwarded-For"))
	}))
	defer upstream.Close()
	peers, err := devicegeo.Trusted("127.0.0.1/32,10.10.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := ProxyWithPeers(upstream.URL, nil, peers)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, platform, proof, xff, want string }{
		{"/v1/devices", "ios", "signed", "1.1.1.1, 8.8.8.8, 10.10.0.1", "8.8.8.8"},
		{"/v1/client/network", "android", "signed", "2606:4700:4700::1111", "2606:4700:4700::1111"},
		{"/v1/devices", "macos", "signed", "1.1.1.1, 192.168.1.2", ""},
		{"/v1/devices", "ios", "", "8.8.8.8", ""},
		{"/v1/devices", "", "signed", "8.8.8.8", ""},
		{"/v1/admin/me", "ios", "signed", "8.8.8.8", ""},
		{"/v1/agent/config", "ios", "signed", "8.8.8.8", ""},
		{"/v1/web/overview", "ios", "signed", "8.8.8.8", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.RemoteAddr = "127.0.0.1:5678"
		req.Header.Set("X-Forwarded-For", tc.xff)
		req.Header.Set("X-Real-IP", "1.1.1.1")
		req.Header.Set("CF-Connecting-IP", "1.1.1.1")
		req.Header.Set("X-FCP-Proof", tc.proof)
		req.Header.Set("X-FCP-Platform", tc.platform)
		req.Header.Set("Authorization", "Bearer test")
		out := httptest.NewRecorder()
		proxy.ServeHTTP(out, req)
		if out.Code != 200 || out.Body.String() != tc.want {
			t.Errorf("%s got %d %q", tc.path, out.Code, out.Body.String())
		}
	}
}
