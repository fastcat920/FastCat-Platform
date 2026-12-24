//go:build web

// Package webui embeds the two first-party web surfaces in the control server.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed dist
var assets embed.FS

// Empty for normal builds. Local preview builds opt in for one loopback origin.
var previewHost string

func Register(m *http.ServeMux) {
	dir, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	h := http.FileServerFS(dir)
	serve := func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "..") || strings.HasSuffix(r.URL.Path, "/") && r.URL.Path != "/" || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Scratch images do not include system MIME mappings for module workers.
			if strings.HasSuffix(r.URL.Path, ".mjs") {
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			}
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		}
		style := "style-src 'self'"
		if previewHost != "" && r.Host == previewHost && r.URL.Path == "/" {
			style += " 'unsafe-inline'"
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none';script-src 'self';connect-src 'self';img-src 'self' data: blob:;"+style+";form-action 'self';frame-ancestors 'none';base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		h.ServeHTTP(w, r)
	}
	m.HandleFunc("GET /{$}", serve)
	m.HandleFunc("GET /mark.svg", serve)
	m.HandleFunc("GET /assets/{asset}", serve)
}
