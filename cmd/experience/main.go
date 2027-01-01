// Command experience runs an expiring private client and store acceptance environment.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/sdk/remote"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/internal/testenv"
)

// Optional integration fixture, linked only in fcplab builds.
var desktopExercise func(context.Context, experience.Scene) error

func main() {
	ip := flag.String("ip", "127.0.0.1", "test LAN or loopback")
	emulator := flag.Bool("android-emulator", false, "bind only to loopback and advertise 10.0.2.2 to one isolated Android emulator")
	dir := flag.String("out", "build/experience", "private directory to create")
	enableMail := flag.Bool("test-mailbox", false, "isolated loopback inbox for example.invalid test identities")
	offers := flag.Bool("test-offers", false, "seed the disposable loopback store with a renewal, a coupon and a private test gift")
	flag.Parse()
	if *offers && *ip != "127.0.0.1" {
		log.Fatal("Test offers require loopback")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, end := context.WithTimeout(ctx, 115*time.Minute)
	defer end()
	run := experience.RunDiagnostics
	if *emulator {
		if *ip != "127.0.0.1" || *enableMail {
			log.Fatal("Android emulator mode requires loopback without a test mailbox")
		}
		run = func(ctx context.Context, _ string, dsn string, fn func(experience.Scene) error) error {
			return experience.RunAndroidEmulator(ctx, dsn, fn)
		}
	}
	e := run(ctx, *ip, os.Getenv("FCP_TEST_DB"), func(s experience.Scene) error {
		if e := os.Mkdir(*dir, 0700); e != nil {
			return e
		}
		defer os.Remove(*dir)
		statsCtx, endStats := context.WithCancel(ctx)
		defer endStats()
		go s.API.RunDeviceStats(statsCtx)
		if *enableMail {
			if *ip != "127.0.0.1" {
				return errors.New("test mailbox requires loopback")
			}
			file := filepath.Join(*dir, "mail.json")
			s.API.Mailer = localMailbox(file)
			mailCtx, stop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); s.API.RunMail(mailCtx) }()
			defer func() { stop(); <-done; os.Remove(file); os.Remove(file + ".tmp") }()
		}
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		defer ln.Close()
		web := &http.Server{Handler: s.Mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
		go web.Serve(ln)
		defer web.Close()
		cfg := s.Config
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		now := time.Now()
		bootstrap := remote.Bootstrap{Deployment: "fcp-lab", URLs: []string{cfg.Base + "/oss/fastcat.json"}, PublicKey: pub, Minimum: 1}
		doc := remote.Document{Format: remote.Format, Deployment: bootstrap.Deployment, Revision: 1, Issued: now.Unix(), Expires: now.Add(2 * time.Hour).Unix(), API: cfg.Base, Sites: []string{cfg.Base}, Terms: cfg.Base + "/terms", Privacy: cfg.Base + "/privacy", Features: remote.Features{Registration: true, Support: true, Latency: "number"}, Releases: []remote.Release{}}
		signed, e := remote.Sign(doc, priv)
		if e != nil {
			return e
		}
		if e = s.API.ConfigurePublic(bootstrap); e != nil {
			return e
		}
		if e = s.Admin.Do(ctx, "POST", "/v1/admin/releases", api.PublishConfig{Digest: doc.Digest(), Document: string(signed)}, nil); e != nil {
			return e
		}
		doc.Revision++
		doc.Features.Latency = "icon"
		candidate, e := remote.Sign(doc, priv)
		if e != nil {
			return e
		}
		if desktopExercise != nil && *ip == "127.0.0.1" && !*emulator {
			if e := desktopExercise(ctx, s); e != nil {
				return e
			}
		}
		if *offers {
			card, err := nativeOffers(ctx, s.Admin)
			if err != nil {
				return err
			}
			path := filepath.Join(*dir, "test.gift")
			if err = os.WriteFile(path, []byte(card), 0600); err != nil {
				return err
			}
			defer os.Remove(path)
		}
		operators := map[string]string{}
		for _, role := range []string{"manager", "support"} {
			v := api.StaffWrite{Name: "演练 " + role, Email: role + "@example.invalid", Password: testenv.Random(24), Role: role}
			if e := s.Admin.Do(ctx, "POST", "/v1/admin/staff", v, nil); e != nil {
				return e
			}
			operators[role] = v.Password
		}
		for k, v := range map[string]any{
			"operators": operators,
			"candidate": json.RawMessage(candidate),
			"public":    json.RawMessage(signed),
			"client":    map[string]any{"oss": bootstrap, "base": cfg.Base, "root": cfg.DER, "test_target": cfg.Target},
			"test":      map[string]string{"email": cfg.Email, "password": cfg.Password, "web": "http://" + ln.Addr().String()},
		} {
			b, e := json.Marshal(v)
			if e != nil {
				return e
			}
			path := filepath.Join(*dir, k+".json")
			if e = os.WriteFile(path, b, 0600); e != nil {
				return e
			}
			defer os.Remove(path)
		}
		workerCtx, stopWorker := context.WithCancel(ctx)
		workerDone := make(chan error, 1)
		go func() {
			workerDone <- (operations.Worker{DB: s.API.DB, Cloud: operations.Lab{DB: s.API.DB}, Delivery: operations.Mailbox{DB: s.API.DB}, MonthlyBudget: s.API.MonthlyBudget}).Run(workerCtx)
			close(workerDone)
		}()
		defer func() { stopWorker(); <-workerDone }()
		log.Print("Isolated client environment ready on ", ln.Addr())
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case e := <-workerDone:
				return e
			case e := <-s.Done:
				return e
			case <-t.C:
				if err := s.API.Maintain(ctx, time.Now().Unix()); err != nil && !errors.Is(err, context.Canceled) {
					return err
				}
			}
		}
	})
	if e != nil && !errors.Is(e, context.Canceled) {
		log.Fatal(e)
	}
}

type localMailbox string

func (path localMailbox) Send(_ context.Context, _ string, data any) error {
	v, ok := data.(control.VerificationMessage)
	if !ok || !strings.HasSuffix(v.Recipient, "@example.invalid") {
		return errors.New("only synthetic account mail is supported")
	}
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e = os.WriteFile(string(path)+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(string(path)+".tmp", string(path))
}
