package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	webui "fastcat.local/platform/apps/web"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/internal/checkout"
	"fastcat.local/platform/internal/control"
	"fastcat.local/platform/internal/delivery"
	"fastcat.local/platform/internal/devicegeo"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/internal/strictjson"
	"fastcat.local/platform/network/protocol"
	"fastcat.local/platform/sdk/remote"
	"flag"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, "{\"status\":\"ok\",\"api\":\"v1\",\"transport\":%q}\n", protocol.ALPN)
}

func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	server := http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if e := server.Shutdown(shutdown); e != nil {
			_ = server.Close()
		}
	}()
	log.Printf("control listener %s", ln.Addr())
	if e := server.Serve(ln); !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	<-done
	return nil
}
func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "local control listener")
	container := flag.Bool("container", false, "dedicated container behind a loopback-only port mapping")
	probeOnly := flag.Bool("probe", false, "probe the local container API and database")
	checkAgent := flag.String("check-agent", "", "validate both architectures of an offline Agent distribution and exit")
	reset := flag.Bool("reset-manager", false, "local administrator password reset via stdin")
	flag.Parse()
	if *reset {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		input := bufio.NewScanner(os.Stdin)
		if !input.Scan() {
			log.Fatal("missing manager email")
		}
		addr := input.Text()
		if !input.Scan() || os.Getenv("FCP_DB") == "" {
			log.Fatal("missing input or database")
		}
		pool, err := pgxpool.New(ctx, os.Getenv("FCP_DB"))
		if err != nil {
			log.Fatal("database unavailable")
		}
		defer pool.Close()
		if (&control.Server{DB: pool}).ResetLocalManager(ctx, addr, input.Text()) != nil {
			log.Fatal("密码重置失败，请检查管理员邮箱、账号状态及密码长度")
		}
		return
	}
	if *checkAgent != "" {
		manifests := agentReleases(*checkAgent)
		if len(manifests) != 2 {
			log.Fatal("incomplete or untrusted Agent distribution")
		}
		fmt.Println(manifests["amd64"].Build)
		return
	}
	if *probeOnly {
		if !probe() {
			os.Exit(1)
		}
		return
	}
	address, ok := endpoint(*listen, *container, os.Getenv("FCP_DB") != "")
	if !ok {
		log.Fatal("invalid control listener")
	}
	ln, e := net.Listen("tcp", address)
	if e != nil {
		log.Fatal(e)
	}
	mux := http.NewServeMux()
	webui.Register(mux)
	dir := os.Getenv("FCP_NODE_DIR")
	releases := agentReleases(dir)
	if dir != "" {
		nodeDistribution(mux, dir, len(releases) == 2)
		if len(releases) != 2 {
			log.Print("machine enrollment disabled: publish a compatible signed Agent distribution")
		}
	}
	mux.HandleFunc("GET /v1/health", health)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var backend database
	if db := os.Getenv("FCP_DB"); db != "" {
		seed, err := hex.DecodeString(os.Getenv("FCP_SEED"))
		if err != nil || len(seed) != ed25519.SeedSize {
			log.Fatal("set FCP_SEED to 32 random bytes in hex")
		}
		pool, e := pgxpool.New(ctx, db)
		if e != nil {
			log.Fatal("bad database configuration")
		}
		defer pool.Close()
		backend = pool
		s := &control.Server{BootstrapManagerOnly: true, AgentReleases: releases, DB: pool, Admin: os.Getenv("FCP_ADMIN"), Key: ed25519.NewKeyFromSeed(seed)}
		if os.Getenv("FCP_FCBOARD_SERVE_LEGACY") != "1" {
			s.EnableDataImport()
			// Preserve previously imported password verifiers after retiring the gateway.
			if key := os.Getenv("FCP_FCBOARD_KEY_HEX"); key != "" {
				k, err := hex.DecodeString(key)
				if err != nil || len(k) != 32 {
					log.Fatal("invalid existing FCBoard import key")
				}
				s.FCBoard.Key = k
			}
		} else {
			key := os.Getenv("FCP_FCBOARD_KEY_HEX")
			k, err := hex.DecodeString(key)
			gateway, ge := hex.DecodeString(os.Getenv("FCP_FCBOARD_GATEWAY_KEY_HEX"))
			until, ue := strconv.ParseInt(os.Getenv("FCP_FCBOARD_UNTIL"), 10, 64)
			if err != nil || ge != nil || ue != nil || len(k) != 32 || len(gateway) < 32 || bytes.Equal(k, gateway) || until <= 0 {
				log.Fatal("invalid FCBoard migration configuration")
			}

			s.FCBoard = &control.FCBoardBridge{Key: k, GatewayKey: gateway, Until: until, RequireSettings: true}
			if dir := os.Getenv("FCP_FCBOARD_RUNTIME"); dir != "" && !s.MigrationOnly {
				if err := s.FCBoard.LoadLegacyRuntime(dir); err != nil {
					log.Fatal(err)
				}
			}
		}
		if s.DeviceProxies, e = devicegeo.Trusted(os.Getenv("FCP_DEVICE_PROXIES")); e != nil {
			log.Fatal(e)
		}
		if dir := os.Getenv("FCP_GEO_DIR"); dir != "" {
			geo := new(devicegeo.Store)
			s.DeviceGeo = geo
			go geo.Run(ctx, dir, os.Getenv("FCP_GEO_AUTO") == "1")
		}
		if raw := os.Getenv("FCP_DIAGNOSTIC_TARGETS"); raw != "" {
			if strictjson.Decode([]byte(raw), &s.Diagnostics, 8192) != nil {
				log.Fatal("invalid FCP_DIAGNOSTIC_TARGETS")
			}
		}
		s.Offers, e = operations.ReadCatalog(os.Getenv("FCP_CLOUD_OFFERS"))
		if e != nil {
			log.Fatal("invalid cloud catalog")
		}
		s.MonthlyBudget, e = operations.Budget(os.Getenv("FCP_MONTHLY_BUDGET"))
		if e != nil {
			log.Fatal(e)
		}
		if ca := os.Getenv("FCP_CA_SEED"); ca != "" {
			raw, err := hex.DecodeString(ca)
			if err != nil || string(raw) == string(seed) {
				log.Fatal("distinct FCP_CA_SEED required")
			}
			s.CA, err = authority.New(raw)
			if err != nil {
				log.Fatal("invalid FCP_CA_SEED")
			}
		}
		if e = s.Migrate(ctx); e != nil {
			log.Fatal("startup check failed: ", e)
		}
		if pay := os.Getenv("FCP_PAYMENT_KEY"); pay != "" {
			key, err := hex.DecodeString(pay)
			if err != nil || len(key) < 32 || string(key) == string(seed) || strings.EqualFold(pay, os.Getenv("FCP_CA_SEED")) {
				log.Fatal("invalid or reused payment key")
			}
			s.PaymentKey = key
			s.Gateway, e = checkout.New(os.Getenv("FCP_CHECKOUT_URL"), key)
			if e != nil {
				log.Fatal("configure an HTTPS checkout endpoint without credentials or query parameters")
			}
		}
		s.SignupPlan = os.Getenv("FCP_SIGNUP_PLAN")
		s.DesktopUpdateKey = os.Getenv("FCP_UPDATE_PUBLIC_KEY")
		if s.DesktopUpdateKey != "" {
			if _, err := remote.ParseDesktopKey(s.DesktopUpdateKey); err != nil {
				log.Fatal("invalid desktop update public key")
			}
		}
		if path := os.Getenv("FCP_OSS_BOOTSTRAP"); path != "" {
			raw, err := os.ReadFile(path)
			var cfg struct {
				OSS remote.Bootstrap `json:"oss"`
			}
			if err != nil || remote.Decode(raw, &cfg) != nil || s.ConfigurePublic(cfg.OSS) != nil {
				log.Fatal("invalid public bootstrap or reused trust root")
			}
			if public, err := remote.ParseDesktopKey(s.DesktopUpdateKey); err == nil && string(public) == string(cfg.OSS.PublicKey) {
				log.Fatal("use an independent desktop signing key")
			}
		}
		if path := os.Getenv("FCP_DISCOVERY_BOOTSTRAP"); path != "" {
			var cfg struct {
				OSS remote.Bootstrap `json:"oss"`
			}
			raw, e := os.ReadFile(path)
			if e != nil || remote.Decode(raw, &cfg) != nil || s.ConfigureDiscovery(cfg.OSS, os.Getenv("FCP_DISCOVERY_SEED_FILE")) != nil {
				log.Fatal("invalid discovery bootstrap or signing file")
			}
		}
		s.BootstrapSetup = os.Getenv("FCP_BOOTSTRAP_SETUP") == "1"
		if err := s.RestoreBootstrap(ctx); err != nil {
			log.Fatal("cannot restore imported public bootstrap")
		}
		if endpoint, token := os.Getenv("FCP_MAIL_URL"), os.Getenv("FCP_MAIL_TOKEN"); endpoint != "" || token != "" {
			if token == s.Admin || strings.EqualFold(token, os.Getenv("FCP_SEED")) || strings.EqualFold(token, os.Getenv("FCP_CA_SEED")) || strings.EqualFold(token, os.Getenv("FCP_PAYMENT_KEY")) {
				log.Fatal("mail requires separate credentials")
			}
			s.Mailer, e = delivery.New(endpoint, token)
			if e != nil {
				log.Fatal("invalid verification mail configuration")
			}
		}
		go s.RunMail(ctx)
		if url, token := os.Getenv("FCP_REPLY_URL"), os.Getenv("FCP_REPLY_TOKEN"); url != "" || token != "" {
			for _, key := range []string{"FCP_ADMIN", "FCP_SEED", "FCP_CA_SEED", "FCP_PAYMENT_KEY", "FCP_MAIL_TOKEN", "FCP_CLOUD_TOKEN"} {
				if strings.EqualFold(token, os.Getenv(key)) {
					log.Fatal("separate reply credentials required")
				}
			}
			s.Drafts, e = delivery.New(url, token)
			if e != nil {
				log.Fatal("invalid draft service")
			}
		}
		if err := s.ConfigureMirrors(os.Getenv("FCP_OSS_MIRRORS")); err != nil {
			log.Fatal("invalid fixed OSS mirror directory map")
		}
		if err := s.StartGTM(ctx, os.Getenv("FCP_GTM_LISTEN"), os.Getenv("FCP_GTM_ZONE"), os.Getenv("FCP_GTM_NS")); err != nil {
			log.Fatal(err)
		}
		s.Register(mux)
		go s.RunDeviceStats(ctx)
		go s.RunInventory(ctx)
		go s.RunVault(ctx)
		go s.RunJobWatch(ctx)
		go s.RunCloudMonitoring(ctx)
		go s.RunPush(ctx)
		go s.RunNotifications(ctx)
		go s.RunDeskAI(ctx)
		go s.RunDownloads(ctx)
		go s.RunRuleLibrary(ctx)
		go s.RunDiscovery(ctx)
		go s.RunReleaseControl(ctx)
		go s.RunRoutes(ctx)
		go func() {
			timer := time.NewTicker(time.Minute)
			defer timer.Stop()
			for {
				if err := s.TrackJob(ctx, "账户清理与流量周期重置", 60, func() error { return s.Maintain(ctx, time.Now().Unix()) }); err != nil && ctx.Err() == nil {
					log.Printf("maintenance failed (%T)", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
		}()
	}
	mux.HandleFunc("GET /v1/ready", ready(backend))
	if e = serve(ctx, ln, mux); e != nil {
		log.Fatal(e)
	}
}
