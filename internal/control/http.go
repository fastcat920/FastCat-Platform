package control

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/sdk/remote"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/authority"
	"fastcat.local/platform/internal/checkout"
	"fastcat.local/platform/internal/clouddesk"
	"fastcat.local/platform/internal/devicegeo"
	"fastcat.local/platform/internal/mobilepush"
	"fastcat.local/platform/internal/operations"
	"fastcat.local/platform/internal/release"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

//go:embed catalog_numbers.sql
var catalogNumbers string

//go:embed seats.sql
var seatSchema string

//go:embed notifications_presence.sql
var deskPresenceSchema string

type Server struct {
	MigrationOnly                      bool
	migration                          migrationSlot
	FCBoard                            *FCBoardBridge
	DeviceProxies                      devicegeo.Proxies
	DeviceGeo                          devicegeo.Resolver
	deviceReports                      reportGate
	ruleWake                           chan struct{}
	noticeWake, deliveryWake, pushWake chan struct{}
	events                             deskEvents
	Push                               mobilepush.Sender
	GTMZone                            string
	// Restrict deployment credentials to initial administrator provisioning.
	BootstrapManagerOnly bool
	mirrorDirs           map[string]string
	AgentReleases        map[string]release.Manifest
	Drafts               ReplyWriter
	// Optional transport for isolated integration tests. The normal client uses public-only dialing.
	ReleaseTransport http.RoundTripper
	// Public Ed25519 key for independently signed desktop packages.
	DesktopUpdateKey   string
	AssistantTransport http.RoundTripper
	TelegramTransport  http.RoundTripper
	Offers             operations.Catalog
	Mailer             VerificationSender
	Diagnostics        []api.DiagnosticTarget
	BootstrapSetup     bool
	distribution       atomic.Pointer[remote.Bootstrap]
	discoveryConfig    atomic.Pointer[discoveryConfig]
	downloadWake       chan struct{}
	cloudWake          chan struct{}
	MonthlyBudget      int64
	Simulation         bool
	BeginPayment       func(context.Context, api.Order) error
	PaymentKey         []byte
	Gateway            *checkout.Gateway
	SignupPlan         string
	CA                 *authority.CA
	DB                 *pgxpool.Pool
	Admin              string
	Key                ed25519.PrivateKey
	TTL                time.Duration
	limitMu            sync.Mutex
	attempts           map[string]int
	window             int64
}

func (s *Server) Migrate(ctx context.Context) error {
	if s.DB == nil || (s.Admin != "" && len(s.Admin) < 32) || len(s.Key) != ed25519.PrivateKeySize {
		return errors.New("missing database or credentials")
	}
	if !api.CheckTargets(s.Diagnostics) {
		return errors.New("invalid diagnostic targets")
	}
	if s.noticeWake == nil {
		s.noticeWake = make(chan struct{}, 1)
		s.deliveryWake = make(chan struct{}, 1)
		s.pushWake = make(chan struct{}, 1)
	}
	if s.ruleWake == nil {
		s.ruleWake = make(chan struct{}, 1)
	}
	if s.cloudWake == nil {
		s.cloudWake = make(chan struct{}, 1)
	}
	if s.TTL == 0 {
		s.TTL = time.Hour
	}
	if s.TTL < time.Second || s.TTL > time.Hour {
		return errors.New("bad grant lifetime")
	}
	// Live service reports can hold a table needed by a DDL statement.
	// Restart only a transaction PostgreSQL has explicitly aborted.
	for attempt := 0; ; attempt++ {
		err := s.migrateOnce(ctx)
		var pg *pgconn.PgError
		if attempt >= 2 || !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 150 * time.Millisecond):
		}
	}
}

func (s *Server) migrateOnce(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62381109)"); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, schema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, operationsSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, machineSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, storeSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, staffSchema); e != nil {
			return e
		}
		if s.Admin == "" {
			var configured bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM staff WHERE enabled AND role='manager')").Scan(&configured); err != nil {
				return err
			}
			if !configured {
				return errors.New("initial administrator required until a named manager is active")
			}
		}
		if _, e := tx.Exec(ctx, supportSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, mailSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, pushSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, clouddesk.Schema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, assistantSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, contentSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, operations.Schema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, identitySchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, memberRightsSchema); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, financeSchema); e != nil {
			return e
		}
		if e := upgradeLegacyOrders(ctx, tx); e != nil {
			return e
		}
		if _, err := tx.Exec(ctx, siteSchema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, marketingSchema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, notificationSchema+userNotificationSchema+deskNotificationSchema+seatSchema+deskPresenceSchema+deskRoundsSchema+deskStatsSchema+deskPolicySchema+deskWorkerSchema+deskAIGuard+opsNotificationSchema+businessNotificationSchema+noticeUpgradeSchema+announcementSchema+announcementFeedSchema+deviceSchema+deviceHistorySchema+assistanceSchema); err != nil {
			return err
		}
		if s.FCBoard != nil {
			if len(s.FCBoard.Key) != 32 {
				return errors.New("missing independent FCBoard migration key")
			}
			if _, err := tx.Exec(ctx, fcboardSchema); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, catalogNumbers); err != nil {
			return err
		}
		if err := upgradeFCBoardNumbers(ctx, tx); err != nil {
			return err
		}
		if err := restoreFCBoardCredit(ctx, tx); err != nil {
			return err
		}
		if s.BootstrapManagerOnly && s.Admin != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO panel_first_login(singleton)
 SELECT true WHERE EXISTS(SELECT FROM staff_sessions t JOIN staff s ON s.id=t.staff_id
 JOIN accounts a ON a.id=s.account_id WHERE s.enabled AND s.role='manager' AND NOT t.desk_app
 AND NOT a.suspended AND a.closed_at=0 AND t.expires>extract(epoch from now())) ON CONFLICT DO NOTHING`); err != nil {
				return err
			}
		}
		_, e := tx.Exec(ctx, registrySchema+";"+jobSchema+vaultSchema+driveSchema)
		return e
	})
}

func (s *Server) Register(m *http.ServeMux) {
	s.staffRoutes(m)
	s.vaultRoutes(m)
	m.HandleFunc("POST /v1/admin/backups/google", s.wrap(s.startDrive, "admin"))
	m.HandleFunc("GET /v1/backup/google/callback", s.driveCallback)
	m.HandleFunc("GET /v1/admin/system-jobs", s.wrap(s.jobList, "admin"))
	s.workspaceRoutes(m)
	s.seatAdminRoutes(m)
	s.deskPolicyRoutes(m)
	s.deskDispatchRoutes(m)
	s.deskQueueRoutes(m)
	s.deskStatsRoutes(m)
	s.deskContextRoutes(m)
	s.receptionRoutes(m)
	m.HandleFunc("POST /v1/admin/support/heartbeat", s.wrap(s.deskHeartbeat, "admin"))
	s.siteRoutes(m)
	s.supportRoutes(m)
	s.pushRoutes(m)
	s.mailRoutes(m)
	s.contentRoutes(m)
	s.cloudRoutes(m)
	s.publicationRoutes(m)
	s.webRoutes(m)
	s.managementRoutes(m)
	s.machineRoutes(m)
	s.taskRoutes(m)
	s.routeHandlers(m)
	s.identityRoutes(m)
	if s.FCBoard != nil && !s.MigrationOnly {
		m.HandleFunc("POST /v1/auth/fcboard/exchange", s.wrap(s.fcExchange, "login"))
		m.HandleFunc("/api/v1/guest/payment/notify/{method}/{uuid}", s.fcPaidReceipt)
		legacy := http.NewServeMux()
		s.fcRoutes(legacy)
		m.Handle("/api/v1/", s.legacyClients(legacy))
		m.Handle("/api/v1/server/", legacy)
		m.Handle("/api/v2/server/", legacy)
	}
	s.storeRoutes(m)
	s.marketingRoutes(m)
	s.notificationRoutes(m)
	s.botRoutes(m)
	s.feedRoutes(m)
	s.notificationDeskRoutes(m)
	s.financeRoutes(m)
	s.accessRoutes(m)
	m.HandleFunc("POST /v1/admin/quick-fronts", s.wrap(s.quickExit, "admin"))
	m.HandleFunc("POST /v1/admin/quick-exits", s.wrap(s.quickExit, "admin"))
	m.HandleFunc("POST /v1/admin/enrollments", s.wrap(s.inviteHost, "admin"))
	m.HandleFunc("POST /v1/enroll", s.wrap(s.redeemHost, "login"))
	m.HandleFunc("POST /v1/agent/renew", s.wrap(s.renewHost, "agent"))
	m.HandleFunc("POST /v1/admin/deployments", s.wrap(s.publish, "admin"))
	m.HandleFunc("GET /v1/admin/paths", s.wrap(s.pathHealth, "admin"))
	m.HandleFunc("POST /v1/admin/paths", s.wrap(s.path, "admin"))
	m.HandleFunc("GET /v1/admin/fleet", s.wrap(s.fleet, "admin"))
	m.HandleFunc("GET /v1/agent/config", s.wrap(s.config, "agent"))
	m.HandleFunc("POST /v1/agent/status", s.wrap(s.observe, "agent"))
	m.HandleFunc("POST /v1/admin/members/batch", s.wrap(s.batchMembers, "admin"))
	m.HandleFunc("POST /v1/admin/plans/sort", s.wrap(s.sortRecords, "admin"))
	m.HandleFunc("POST /v1/admin/lines/sort", s.wrap(s.sortRecords, "admin"))
	m.HandleFunc("POST /v1/admin/orders/assign", s.wrap(s.assignOrder, "admin"))
	if !s.FCBoard.dataOnly() {
		m.HandleFunc("GET /v1/admin/legacy-nodes", s.wrap(s.legacyCatalog, "admin"))
		m.HandleFunc("POST /v1/admin/legacy-nodes", s.wrap(s.legacySave, "admin"))
		m.HandleFunc("GET /v1/admin/legacy-config", s.wrap(s.legacySettings, "admin"))
		m.HandleFunc("POST /v1/admin/legacy-config", s.wrap(s.legacySettings, "admin"))
	}
	m.HandleFunc("GET /v1/admin/migration/status", s.wrap(s.migrationStatus, "admin"))
	m.HandleFunc("POST /v1/admin/migration/preview", s.wrap(s.migrationPreview, "admin"))
	for _, action := range []string{"stage", "commit", "rollback"} {
		m.HandleFunc("POST /v1/admin/migration/"+action, s.wrap(s.migrationAction, "admin"))
	}
	m.HandleFunc("GET /v1/admin/migration/groups", s.wrap(s.migrationGroups, "admin"))
	m.HandleFunc("GET /v1/admin/access-groups", s.wrap(s.accessGroups, "admin"))
	m.HandleFunc("POST /v1/admin/access-groups", s.wrap(s.saveAccess, "admin"))
	m.HandleFunc("POST /v1/admin/plans/remove", s.wrap(s.removePlan, "admin"))
	m.HandleFunc("POST /v1/admin/plans/switch", s.wrap(s.planSwitch, "admin"))
	m.HandleFunc("POST /v1/admin/plans/save", s.wrap(s.savePlan, "admin"))
	m.HandleFunc("POST /v1/admin/plans/edit", s.wrap(s.editPlan, "admin"))
	m.HandleFunc("POST /v1/admin/plans", s.wrap(s.plan, "admin"))
	m.HandleFunc("POST /v1/admin/accounts", s.wrap(s.account, "admin"))
	m.HandleFunc("POST /v1/admin/agents", s.wrap(s.agent, "admin"))
	m.HandleFunc("POST /v1/admin/lines", s.wrap(s.line, "admin"))
	m.HandleFunc("POST /v1/auth/login", s.wrap(s.login, "login"))
	m.HandleFunc("POST /v1/auth/logout", s.wrap(s.logout, "user"))
	m.HandleFunc("GET /v1/account", s.wrap(s.profile, "user"))
	m.HandleFunc("GET /v1/devices", s.wrap(s.devices, "user"))
	m.HandleFunc("GET /v1/devices/roster", s.wrap(s.deviceRoster, "user"))
	m.HandleFunc("POST /v1/devices/presence", s.wrap(s.devicePresence, "device"))
	m.HandleFunc("DELETE /v1/devices/{id}", s.wrap(s.revoke, "user"))
	m.HandleFunc("GET /v1/client/overview", s.wrap(s.overview, "device"))
	m.HandleFunc("GET /v1/client/rules/{digest}", s.wrap(s.ruleFile, "device"))
	m.HandleFunc("GET /v1/client/network", s.wrap(s.network, "device"))
	m.HandleFunc("POST /v1/client/grants", s.wrap(s.grant, "device"))
	m.HandleFunc("GET /v1/agent/state", s.wrap(s.state, "agent"))
	m.HandleFunc("POST /v1/agent/usage", s.wrap(s.usage, "agent"))
}
func id() string { var b [24]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

var shortName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var (
	bad          = api.Error{Code: "invalid_input"}
	unauthorized = api.Error{Code: "unauthorized"}
	forbidden    = api.Error{Code: "forbidden"}
	conflict     = api.Error{Code: "conflict"}
)

type reply func(*request) (any, error)
type request struct {
	zone         string
	installDraft bool
	context.Context
	w                                  http.ResponseWriter
	r                                  *http.Request
	raw                                []byte
	staff                              api.Staff
	seatOnly, supervisor, seatDisabled bool
	seatCaps                           []string
	auditID                            string
	task                               *taskContext
	visitor                            string
	token, account, device, agent      string
	key                                []byte
}

func (q *request) decode(v any) error {
	dec := json.NewDecoder(bytes.NewReader(q.raw))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return bad
	}
	return nil
}

func (s *Server) rate(r *http.Request) bool      { return s.throttle(r, "login", 60) }
func (s *Server) rateClaim(r *http.Request) bool { return s.throttle(r, "qr", 600) }
func (s *Server) throttle(r *http.Request, kind string, max int) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	if n := time.Now().Unix() / 60; n != s.window {
		s.window = n
		s.attempts = map[string]int{}
	}
	if len(s.attempts) > 20000 {
		return false
	}
	host = kind + ":" + host
	s.attempts[host]++
	return s.attempts[host] <= max
}
func (s *Server) wrap(fn reply, scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		limit := int64(64 << 10)
		if r.Pattern == "POST /v1/agent/status" || r.Pattern == "POST /v1/admin/legacy-nodes" {
			limit = 256 << 10
		}
		// Bound request memory independently of guide text length.
		if r.Pattern == "POST /v1/admin/content" || r.Pattern == "POST /v1/admin/support/check-links" {
			limit = 16 << 20
		}
		if r.Pattern == "POST /v1/admin/push/{id}/save" {
			limit = 160 << 10
		}
		if r.Pattern == deskPattern || r.Pattern == "POST /v1/admin/support/ai/documents" || r.Pattern == "POST /v1/admin/support/ai/import" || r.Pattern == "POST /v1/admin/reconcile" || r.Pattern == "POST /v1/admin/releases" || r.Pattern == "POST /v1/admin/releases/preview" {
			limit = 2 << 20
		}
		if r.Pattern == "POST /v1/account/avatar" || r.Pattern == "POST /v1/support/send" || r.Pattern == "POST /v1/admin/support/send" {
			limit = 768 << 10
		}
		var body []byte
		var e error
		if r.Pattern == "POST /v1/admin/migration/preview" {
			body = []byte(r.Header.Get("X-FCP-Files"))
			if len(body) != 192 && len(body) != 256 {
				sendError(w, bad)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 260<<20)
		} else {
			body, e = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		}
		if e != nil || r.URL.RawQuery != "" || r.URL.RawPath != "" {
			sendError(w, bad)
			return
		}
		q := &request{Context: r.Context(), zone: s.GTMZone, w: w, r: r, raw: body}
		if scope == "public" {
			if !s.throttle(r, "public", 600) {
				sendError(w, api.Error{Code: "retry_later"})
				return
			}
		} else if scope == "payment" {
			if e = s.verifyPayment(q); e != nil {
				sendError(w, e)
				return
			}
		} else if scope == "claim" {
			if !s.rateClaim(r) {
				sendError(w, api.Error{Code: "retry_later"})
				return
			}
		} else if scope == "login" {
			if !s.rate(r) {
				sendError(w, api.Error{Code: "retry_later"})
				return
			}
		} else {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || len(raw) < 32 || len(raw) > 256 {
				sendError(w, unauthorized)
				return
			}
			q.token = api.Hash([]byte(raw))
			switch scope {
			case "admin":
				e = s.operator(q, raw)
			case "agent":
				e = s.DB.QueryRow(q, `SELECT id FROM agents WHERE id=$1 AND enabled AND secret_hash=$2 AND ($3 OR NOT EXISTS(
 SELECT 1 FROM machine_services m JOIN machines h ON m.host_id=h.id WHERE m.agent_id=$1 AND (NOT m.enabled OR NOT h.enabled)))`, r.Header.Get("X-FCP-Agent"), q.token, r.Pattern == "POST /v1/agent/usage").Scan(&q.agent)
			case "user", "device", "chat":
				e = s.DB.QueryRow(q, `SELECT a.id,d.id,d.public_key FROM sessions s JOIN devices d ON s.device_id=d.id
    JOIN accounts a ON d.account_id=a.id WHERE s.digest=$1 AND s.expires>$2 AND NOT s.revoked AND NOT d.revoked AND NOT a.suspended`, q.token, time.Now().Unix()).Scan(&q.account, &q.device, &q.key)
				if scope != "device" && errors.Is(e, pgx.ErrNoRows) {
					e = s.DB.QueryRow(q, "SELECT a.id,w.public_key FROM web_sessions w JOIN accounts a ON a.id=w.account_id WHERE w.digest=$1 AND w.expires>$2 AND NOT a.suspended", q.token, time.Now().Unix()).Scan(&q.account, &q.key)
				}
				if scope == "chat" && errors.Is(e, pgx.ErrNoRows) {
					e = s.DB.QueryRow(q, "SELECT id,guest_key FROM support_threads WHERE guest_digest=$1 AND guest_until>$2", q.token, time.Now().Unix()).Scan(&q.visitor, &q.key)
				}
				if e == nil {
					e = s.proof(q, q.key, raw)
				}
			default:
				e = forbidden
			}
			if e != nil {
				sendError(w, e)
				return
			}
		}
		if q.device != "" && q.account != "" {
			s.recordDevice(q)
		}
		tracked := scope == "admin" && !q.deviceSummaryPoll() && r.Pattern != "POST /v1/admin/audit/search" && r.Pattern != "POST /v1/admin/tasks/search" && r.Pattern != "POST /v1/admin/alerts/search" && (r.Method != "GET" && r.Pattern != "POST /v1/admin/support/presence" && r.Pattern != "POST /v1/admin/support/heartbeat" && r.Pattern != "POST /v1/admin/support/queue" && r.Pattern != "POST /v1/admin/inbox/receipt" && r.Pattern != "POST /v1/admin/inbox/list" && r.Pattern != "POST /v1/admin/support/messages" && r.Pattern != "POST /v1/admin/support/read" && r.Pattern != "POST /v1/admin/support/push/presence" || r.Pattern == "GET /v1/admin/withdrawals/{id}" || r.Pattern == "GET /v1/admin/support/files/{id}" || r.Pattern == "GET /v1/admin/staff" || r.Pattern == "GET /v1/admin/members/{id}/entitlements" || r.Pattern == "GET /v1/admin/orders/{id}/history" || r.Pattern == "GET /v1/admin/members/{id}/traffic" || r.Pattern == "GET /v1/admin/members/{id}/activity")
		if tracked {
			if e = s.auditStart(q, "started"); e != nil {
				sendError(w, e)
				return
			}
		}
		v, e := fn(q)
		if tracked {
			if err := s.auditDone(q, e); err != nil {
				log.Printf("audit completion %s (%T)", q.auditID, err)
			}
		}
		// The caller is authenticated. A missing resource must not invalidate
		// the session in a client that uses 401 as a re-login signal.
		if errors.Is(e, pgx.ErrNoRows) && (scope == "admin" || scope == "user" || scope == "device" || scope == "chat") {
			e = api.Error{Code: "not_found"}
		}
		if e != nil {
			sendError(w, e)
			return
		}
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
}
func sendError(w http.ResponseWriter, e error) {
	code := http.StatusInternalServerError
	var user api.Error
	var cloudFault *clouddesk.Fault
	var coverage *missingCoverage
	var pg *pgconn.PgError
	switch {
	case errors.As(e, &cloudFault):
		w.WriteHeader(cloudFault.Status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": cloudFault.Error(), "message": cloudFault.Message, "details": cloudFault.Details})
		return
	case errors.As(e, &coverage):
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": coverage.Error(), "plans": coverage.Plans})
		return
	case errors.Is(e, context.Canceled):
		code = http.StatusRequestTimeout
		user.Code = "cancelled"
	case errors.Is(e, context.DeadlineExceeded):
		code = http.StatusGatewayTimeout
		user.Code = "timeout"
	case errors.Is(e, pgx.ErrNoRows):
		user = unauthorized
		code = 401
	case errors.As(e, &pg) && (pg.Code == "23505" || pg.Code == "FC001"):
		user = conflict
		code = 409
	case errors.As(e, &pg) && (pg.Code == "23503" || pg.Code == "23514"):
		user = bad
		code = 400
	case errors.As(e, &user):
		code = 400
		switch user.Code {
		case "unauthorized":
			code = 401
		case "not_found":
			code = 404
		case "forbidden", "no_access", "desk_review_required":
			code = 403
		case "conflict", "device_limit":
			code = 409
		case "retry_later":
			code = 429
		}
	default:
		log.Printf("request failed (%T)", e)
		user.Code = "internal"
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(user)
}
func (s *Server) proof(q *request, key []byte, rawToken string) error {
	nonce := q.r.Header.Get("X-FCP-Nonce")
	sig, e := base64.RawURLEncoding.DecodeString(q.r.Header.Get("X-FCP-Proof"))
	ts, randPart, ok := strings.Cut(nonce, ".")
	unix, te := strconv.ParseInt(ts, 10, 64)
	now := time.Now().Unix()
	if !ok || e != nil || te != nil || len(sig) > 80 || len(randPart) != 32 || !shortName.MatchString(randPart) || unix < now-60 || unix > now+60 {
		return unauthorized
	}
	raw, e := x509.ParsePKIXPublicKey(key)
	p, ok := raw.(*ecdsa.PublicKey)
	if e != nil || !ok || p.Curve != elliptic.P256() {
		return unauthorized
	}
	msg := api.Proof(q.r.Method, q.r.URL.EscapedPath(), rawToken, nonce, q.raw)
	h := sha256.Sum256(msg)
	if !ecdsa.VerifyASN1(p, h[:], sig) {
		return unauthorized
	}
	token := api.Hash(key) + "." + nonce
	res, e := s.DB.Exec(q, `INSERT INTO nonces VALUES($1,$2) ON CONFLICT DO NOTHING`, token, now+125)
	if e != nil {
		return fmt.Errorf("nonce store: %w", e)
	}
	if res.RowsAffected() != 1 {
		return unauthorized
	}
	if h[0] < 4 {
		_, _ = s.DB.Exec(q, "DELETE FROM nonces WHERE expires<$1", now)
	}
	return nil
}
