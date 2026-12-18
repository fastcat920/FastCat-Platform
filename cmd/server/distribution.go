package main

import (
	"crypto/sha256"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

// Never expose the directory itself, signing keys, or arbitrary files.
func nodeDistribution(m *http.ServeMux, dir string, managed bool) {
	script, e := os.ReadFile(filepath.Join(dir, "install.sh"))
	if e != nil || len(script) == 0 {
		log.Fatal("missing node installer")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(script))
	checksum := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, sum)
	}
	m.HandleFunc("GET /agent-dist/sha256", checksum)
	// A single-role installer must never consume a host enrollment ticket.
	m.HandleFunc("GET /agent-dist/managed/sha256", func(w http.ResponseWriter, r *http.Request) {
		if !managed {
			http.NotFound(w, r)
			return
		}
		checksum(w, r)
	})
	m.HandleFunc("GET /agent-dist/install.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(script)
	})
	for _, arch := range []string{"amd64", "arm64"} {
		for _, name := range []string{"agent.json", "agent", "fastcat"} {
			path := filepath.Join(dir, arch, name)
			if info, e := os.Stat(path); e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				log.Fatal("incomplete node distribution")
			}
			m.HandleFunc("GET /agent-dist/"+arch+"/"+name, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				http.ServeFile(w, r, path)
			})
		}
	}
}
