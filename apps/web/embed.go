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
		w.Header().Set("Content-Security-Policy", "default-src 'none';manifest-src 'self';script-src 'self';connect-src 'self';frame-src 'self';img-src 'self' data: blob:;"+style+";form-action 'self';frame-ancestors 'none';base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		h.ServeHTTP(w, r)
	}
	// srcdoc would inherit the application CSP. Keep the reader on an opaque
	// sandbox origin even when the URL is opened outside the application.
	m.HandleFunc("GET /assets/guide-reader.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-popups allow-downloads;default-src 'none';script-src 'unsafe-inline';style-src 'unsafe-inline';img-src https: data:;frame-src https:;base-uri 'none';form-action 'none';frame-ancestors 'self'")
		w.Write([]byte(`<!doctype html><meta charset="utf-8"><script>
 addEventListener('message',function receive(e){
 if(parent===window||e.source!==parent||e.origin!==location.origin||typeof e.data!=='string')return;
 removeEventListener('message',receive);
 document.open();document.write(e.data);document.close()
 })
 </script>`))
	})
	m.HandleFunc("GET /{$}", serve)
	manifest := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		serve(w, r)
	}
	m.HandleFunc("GET /fastcat.webmanifest", manifest)
	m.HandleFunc("GET /fastcat.zh.webmanifest", manifest)
	m.HandleFunc("GET /mark.svg", serve)
	m.HandleFunc("GET /assets/{asset}", serve)
}
