package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"fastcat.local/platform/network/exit"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "QUIC listener")
	pem := flag.String("cert", "", "server chain PEM")
	key := flag.String("key", "", "server key PEM")
	spool := flag.String("spool", ".local/spool", "persistent local metering queue")
	targets := flag.String("allow", "", "comma separated operator-approved destinations host:port")
	managed := flag.String("managed", "", "directory with enrolled FastCat identity")
	self := flag.Bool("self-test", false, "check binary without starting a service")
	flag.Parse()
	if *self {
		if protocol.ALPN != "fcp/1" || !service.ValidAddress("127.0.0.1:8080") {
			log.Fatal("agent self-check failed")
		}
		log.Print("fastcat-agent fcp/1 ready")
		return
	}
	if *managed != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if e := service.RunManaged(ctx, *managed); e != nil {
			log.Fatal(e)
		}
		return
	}
	cert, err := tls.LoadX509KeyPair(*pem, *key)
	if err != nil {
		log.Fatal(err)
	}
	allowed := map[string]bool{}
	for t := range strings.SplitSeq(*targets, ",") {
		if t != "" {
			allowed[t] = true
		}
	}
	if len(allowed) == 0 {
		log.Fatal("no destinations provisioned")
	}
	public, e := hex.DecodeString(os.Getenv("FCP_PUBLIC"))
	if e != nil || len(public) != ed25519.PublicKeySize {
		log.Fatal("invalid FCP_PUBLIC")
	}
	remote := client.Client{Base: os.Getenv("FCP_API"), Agent: os.Getenv("FCP_AGENT"), Token: os.Getenv("FCP_AGENT_SECRET")}
	meter := &exit.Ledger{Dir: *spool, Remote: remote}
	n := exit.Node{Public: public, Remote: remote, Meter: meter, Dial: exit.Only(allowed)}
	l, e := protocol.Listen(*listen, cert)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e = n.Run(ctx, l); e != nil {
		log.Fatal(e)
	}
	final, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if e = meter.Flush(final); e != nil {
		log.Printf("usage remains queued (%T)", e)
	}
}
