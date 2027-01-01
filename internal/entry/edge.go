package entry

import (
	"crypto/tls"
	"errors"
	"fastcat.local/platform/internal/devicegeo"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Edge serves only explicitly bound surfaces. A separate public gateway need
// not receive a database password, control key or staff domain.
type roles map[string]bool

func (roles roles) permits(p string, read bool) bool {
	if p == "/v1/public/entry" || p == "/v1/public/features" {
		return read && (roles["website"] || roles["member"] || roles["admin"] || roles["api"])
	}
	if p == "/agent-dist/managed/sha256" && roles["admin"] {
		return read
	}
	if strings.HasPrefix(p, "/agent-dist/") {
		return roles["agent"] && read
	}
	if p == "/oss/fastcat.json" || p == "/oss/fastcat-v2.json" || p == "/v1/health" || p == "/v1/ready" {
		return roles["api"] && read
	}
	if p == "/v1/enroll" {
		return roles["agent"] && !read
	}
	rest, ok := strings.CutPrefix(p, "/v1/")
	if !ok {
		return false
	}
	root, _, _ := strings.Cut(rest, "/")
	switch root {
	case "admin", "staff":
		return roles["admin"]
	case "agent":
		return roles["agent"]
	case "payments":
		return roles["payment"]
	case "public":
		return read && (roles["website"] || roles["member"] || roles["api"])
	case "client":
		return roles["api"]
	case "web", "auth", "account", "devices", "store", "wallet", "coupons", "orders", "support":
		return roles["api"] || roles["member"]
	}
	return false
}

// Handler also works in-process. The upstream is fixed at deployment, never
// selected by a request header, URL parameter or a link saved by an editor.
func Handler(origins map[string]string, static, backend http.Handler) (http.Handler, error) {
	hosts := map[string]roles{}
	if len(origins) == 0 || static == nil || backend == nil {
		return nil, errors.New("edge needs explicit origins and handlers")
	}
	for name, raw := range origins {
		switch name {
		case "website", "member", "api", "agent", "payment", "admin":
		default:
			return nil, errors.New("unknown edge role")
		}
		origin, ok := Origin(raw, false)
		if !ok {
			return nil, errors.New("invalid HTTPS edge origin")
		}
		host := strings.TrimPrefix(origin, "https://")
		if hosts[host] == nil {
			hosts[host] = roles{}
		}
		hosts[host][name] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(strings.TrimSuffix(r.Host, ":443"))
		allowed := hosts[host]
		p := r.URL.Path
		read := r.Method == "GET" || r.Method == "HEAD"
		if len(allowed) == 0 || r.URL.IsAbs() || r.URL.RawPath != "" || p != path.Clean(p) || strings.ContainsAny(p, "\\%\x00") || !strings.HasPrefix(p, "/") || (!read && r.Method != "POST" && r.Method != "DELETE") {
			http.NotFound(w, r)
			return
		}
		if read && (allowed["website"] || allowed["member"] || allowed["admin"]) && (p == "/" || p == "/mark.svg" || strings.HasPrefix(p, "/assets/")) {
			static.ServeHTTP(w, r)
			return
		}
		// Alibaba Cloud submits GTM notifications on the API origin only.
		// Keep all other non-payment routes query-free, including admin APIs.
		if leaf, ok := strings.CutPrefix(p, "/v1/hooks/aliyun/"); ok {
			n, err := strconv.ParseInt(leaf, 10, 64)
			if !allowed["api"] || r.Method != "POST" || err != nil || n <= 0 || strconv.FormatInt(n, 10) != leaf {
				http.NotFound(w, r)
				return
			}
			backend.ServeHTTP(w, r)
			return
		}
		if !allowed.permits(p, read) || r.URL.RawQuery != "" && !strings.HasPrefix(p, "/v1/payments/") {
			http.NotFound(w, r)
			return
		}
		backend.ServeHTTP(w, r)
	}), nil
}

func Proxy(address string, transport http.RoundTripper) (http.Handler, error) {
	return ProxyWithPeers(address, transport, nil)
}
func ProxyWithPeers(address string, transport http.RoundTripper, trusted devicegeo.Proxies) (http.Handler, error) {
	origin, ok := Origin(address, true)
	if !ok {
		return nil, errors.New("upstream requires HTTPS or loopback HTTP")
	}
	u, _ := url.Parse(origin)
	if transport == nil {
		dialer := &net.Dialer{Timeout: 8 * time.Second}
		transport = &http.Transport{DialContext: dialer.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 25 * time.Second}
	}
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(u)
			p.Out.Host = p.In.Host
			// Preserve the bytes of signed callback queries. Never forward cookies
			// or an untrusted claim about a browser's network address.
			p.Out.URL.RawQuery = p.In.URL.RawQuery
			p.Out.Header.Del("X-Forwarded-For")
			// Send a single canonical source to the local panel for device-authenticated APIs only.
			if len(trusted) > 0 && p.In.Header.Get("X-FCP-Platform") != "" && p.In.Header.Get("X-FCP-Proof") != "" && p.In.Header.Get("Authorization") != "" &&
				!strings.HasPrefix(p.In.URL.Path, "/v1/admin/") && !strings.HasPrefix(p.In.URL.Path, "/v1/agent/") && !strings.HasPrefix(p.In.URL.Path, "/v1/web/") {
				if peer := trusted.Source(p.In); peer.IsValid() {
					p.Out.Header.Set("X-Forwarded-For", peer.String())
				}
			}
			for _, key := range []string{"Cookie", "CF-Connecting-IP", "X-Real-IP", "X-Original-URL", "X-Rewrite-URL", "Proxy-Authorization"} {
				p.Out.Header.Del(key)
			}
		},
		ModifyResponse: func(r *http.Response) error { r.Header.Del("Set-Cookie"); return nil },
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}, nil
}
