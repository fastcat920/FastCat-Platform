//go:build web

// Command edge is an optional stateless web + API gateway, listening on
// loopback behind a TLS terminator. No database or platform credentials.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	webui "fastcat.local/platform/apps/web"
	"fastcat.local/platform/internal/devicegeo"
	"fastcat.local/platform/internal/entry"
	"fastcat.local/platform/internal/strictjson"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8081", "loopback HTTP address behind TLS")
	origins := flag.String("origins", "", "JSON mapping roles to public HTTPS origins")
	upstream := flag.String("upstream", "", "fixed platform HTTPS origin or loopback HTTP")
	flag.Parse()
	a, e := net.ResolveTCPAddr("tcp", *listen)
	if e != nil || !a.IP.IsLoopback() || a.Port == 0 {
		log.Fatal("loopback listener required")
	}
	var bindings map[string]string
	raw, e := os.ReadFile(*origins)
	if e != nil || strictjson.Decode(raw, &bindings, 4096) != nil {
		log.Fatal("invalid origin file")
	}
	trusted, e := devicegeo.Trusted(os.Getenv("FCP_DEVICE_PROXIES"))
	if e != nil {
		log.Fatal(e)
	}
	proxy, e := entry.ProxyWithPeers(*upstream, nil, trusted)
	if e != nil {
		log.Fatal(e)
	}
	ui := http.NewServeMux()
	webui.Register(ui)
	h, e := entry.Handler(bindings, ui, proxy)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := http.Server{Addr: a.String(), Handler: h, ReadHeaderTimeout: 6 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if e := s.Shutdown(shutdown); e != nil {
			_ = s.Close()
		}
	}()
	log.Printf("serving %d configured entry points on %s", len(bindings), s.Addr)
	if e := s.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
		log.Fatal(e)
	}
	<-drained
}
