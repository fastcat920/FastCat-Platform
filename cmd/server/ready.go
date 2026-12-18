package main

import (
	"context"
	"net"
	"net/http"
	"time"
)

// The non-loopback listener is reserved for the container entrypoint. The
// host port in deploy/compose.yaml is bound to 127.0.0.1 for a TLS proxy.
func endpoint(address string, container, configured bool) (string, bool) {
	if container {
		if address != "127.0.0.1:8080" || !configured {
			return "", false
		}
		return "0.0.0.0:8080", true
	}
	host, _, e := net.SplitHostPort(address)
	return address, e == nil && net.ParseIP(host).IsLoopback()
}

type database interface{ Ping(context.Context) error }

func ready(db database) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		defer cancel()
		if db == nil || db.Ping(ctx) != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
func probe() bool {
	cli := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := cli.Get("http://127.0.0.1:8080/v1/ready")
	if err != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode == http.StatusNoContent
}
