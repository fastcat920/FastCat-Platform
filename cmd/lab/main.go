// Test-only LAN fixture. It echoes bounded payloads and has no forwarding path.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"fastcat.local/platform/internal/lab"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:0", "private or loopback IP and ephemeral UDP port")
	output := flag.String("out", "", "new launch config file (not a URL)")
	ttl := flag.Duration("ttl", 45*time.Minute, "lab peer lifetime, max 2h")
	flag.Parse()
	if *output == "" {
		log.Fatal("set -out to a new private file")
	}
	peer, e := lab.New(*addr, *ttl)
	if e != nil {
		log.Fatal(e)
	}
	file, e := os.OpenFile(*output, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if e != nil {
		log.Fatal(e)
	}
	if _, e = fmt.Fprintln(file, peer.Config.Encode()); e != nil {
		log.Fatal(e)
	}
	if e = file.Close(); e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("echo-only peer listening on %s for %s", peer.Config.Address, *ttl)
	if e = peer.Serve(ctx, func(id string) { log.Printf("verified receipt device=%s", id) }); e != nil {
		log.Fatal(e)
	}
}
