// Package terminal provides the application-facing API shared by the six first-party hosts.
package terminal

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/desktopvpn"
	"fastcat.local/platform/internal/membudget"
	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/internal/sysproxy"
	"fastcat.local/platform/internal/uplink"
	"fastcat.local/platform/network/packet"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/plantext"
	"fastcat.local/platform/sdk/remote"
)

// DeviceKey is implemented by the system keystore, never by a server session token.
type DeviceKey interface {
	PublicDER() []byte
	SignMessage(message []byte) []byte
}
type device struct{ key DeviceKey }

func (d device) PublicKey() ([]byte, error) {
	b := d.key.PublicDER()
	if len(b) == 0 {
		return nil, api.Error{Code: "key_unavailable"}
	}
	return b, nil
}
func (d device) Sign(msg []byte) ([]byte, error) {
	b := d.key.SignMessage(msg)
	if len(b) == 0 {
		return nil, api.Error{Code: "key_unavailable"}
	}
	return b, nil
}

type config struct {
	OSVersion    string            `json:"os_version,omitempty"`
	ChatDir      string            `json:"chat_dir,omitempty"`
	RuleDir      string            `json:"rule_dir,omitempty"`
	Preferences  string            `json:"preferences,omitempty"`
	UpdateDir    string            `json:"update_dir,omitempty"`
	OSS          *remote.Bootstrap `json:"oss,omitempty"`
	Cache        string            `json:"remote_cache,omitempty"`
	PeerCache    string            `json:"peer_cache,omitempty"`
	Target       remote.Target     `json:"target,omitempty"`
	Desk         bool              `json:"desk,omitempty"`
	SystemTunnel bool              `json:"system_tunnel,omitempty"`
	Base         string            `json:"base"`
	Name         string            `json:"name"`
	Root         []byte            `json:"root,omitempty"`
	TestTarget   string            `json:"test_target,omitempty"`
}
type saved struct {
	Tools          toolSettings       `json:"tools"`
	Events         []api.DesktopEvent `json:"update_events,omitempty"`
	Install        *pendingInstall    `json:"update_install,omitempty"`
	Restart        *restartTicket     `json:"desktop_restart,omitempty"`
	MutedBuild     int64              `json:"muted_build,omitempty"`
	MutedUntil     int64              `json:"muted_until,omitempty"`
	Downloaded     int64              `json:"downloaded,omitempty"`
	PreferredName  string             `json:"preferred_name,omitempty"`
	PreferredLine  string             `json:"preferred_line,omitempty"`
	PreferredGroup string             `json:"preferred_group,omitempty"`
	Desk           bool               `json:"desk,omitempty"`
	Device         string             `json:"device"`
	Session        api.Session        `json:"session"`
	Base           string             `json:"base"`
}
type panelFeatures struct {
	Links    remote.SiteLinks `json:"links"`
	Revision int64            `json:"revision"`
	Support  bool             `json:"support"`
	Store    bool             `json:"store"`
	Invite   bool             `json:"invite"`
	Latency  string           `json:"latency"`
}
type publicSignup struct {
	LegacyLoginUntil int64           `json:"legacy_login_until,omitempty"`
	Features         *panelFeatures  `json:"client_features,omitempty"`
	Catalog          *remote.Catalog `json:"client_releases,omitempty"`
	Enabled          *bool           `json:"signup"`
	Invite           bool            `json:"invite_required"`
	Verify           bool            `json:"verify_email"`
}

type Engine struct {
	assistResetLine, assistResetGroup                 string
	assistWorkers                                     sync.Map // task ID -> scoped cancellation
	reports                                           map[string]recentCheck
	mediaNames                                        []string
	menuReads                                         sync.Map // page ID -> context.CancelFunc
	history                                           atomic.Pointer[memberHistory]
	profiles                                          map[string]toolSettings
	progress                                          atomic.Pointer[toolProgress]
	lastMedia                                         mediaHistory
	stopTool                                          atomic.Pointer[context.CancelFunc]
	logPaused                                         bool
	logDropped                                        int
	toolEvents                                        []toolEvent
	draftStream                                       *draftRun
	guestChat                                         api.Session
	chatFeed                                          *chatFeed
	restoring                                         *restoreAttempt
	macFeed                                           *localInstaller
	panelBase                                         string
	panelChecked, panelAttempt, reported, reportRetry time.Time
	latencies                                         *latencyRun
	latencyID                                         int
	networkCache                                      networkCache
	marketingChecked                                  time.Time
	transfer                                          *staging.Transfer
	lease                                             *sysproxy.Lease
	proxyWarning                                      bool
	feed                                              *remote.Loader
	signup                                            publicSignup
	autoFailed                                        time.Time
	mu                                                sync.Mutex
	options                                           config
	c                                                 client.Client
	sess                                              saved
	policy                                            *liveTools
	previousTools                                     *toolSettings
	active                                            *client.Connection
	packets                                           atomic.Pointer[packet.Stack]
	releaseUplink                                     func()
	adapter                                           *desktopvpn.Session
	proxy                                             *proxy
	line                                              api.Line
}

var invalid = api.Error{Code: "invalid_input"}
var articleID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var id = regexp.MustCompile("^[a-f0-9]{48}$")

func New(settings string, key DeviceKey, stored string) (*Engine, error) {
	var opts config
	if json.Unmarshal([]byte(settings), &opts) != nil || key == nil || opts.Name == "" || len(opts.Name) > 96 {
		return nil, invalid
	}
	realm := opts.Base
	var feed *remote.Loader
	if opts.OSS != nil {
		if opts.OSS.Validate() != nil {
			return nil, invalid
		}
		opts.Target = remote.Host(opts.Target.Platform, opts.Target.Version, opts.Target.Build)
		if !opts.Target.Valid() {
			return nil, invalid
		}
		feed = &remote.Loader{Bootstrap: *opts.OSS}
		realm = opts.OSS.Realm()
		opts.Base = ""
	} else {
		u, e := url.Parse(opts.Base)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, invalid
		}
	}
	var roots *x509.CertPool
	if len(opts.Root) > 0 {
		cert, e := x509.ParseCertificate(opts.Root)
		if e != nil {
			return nil, invalid
		}
		roots = x509.NewCertPool()
		roots.AddCert(cert)
	}
	if opts.TestTarget != "" {
		host, _, e := net.SplitHostPort(opts.TestTarget)
		if e != nil || !net.ParseIP(host).IsLoopback() || roots == nil {
			return nil, invalid
		}
	}
	transport := &http.Transport{DialContext: uplink.Dial, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}, IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: 4}
	d := device{key}
	pub, e := d.PublicKey()
	if e != nil {
		return nil, e
	}
	c := client.Client{OSVersion: opts.OSVersion, Version: opts.Target.Version, Build: opts.Target.Build, Platform: opts.Target.Platform, Key: d, Base: opts.Base, HTTP: &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var s saved
	if json.Unmarshal([]byte(stored), &s) != nil || s.Desk != opts.Desk || s.Device != api.Hash(pub) || s.Base != realm {
		s = saved{Desk: opts.Desk, Device: api.Hash(pub), Base: realm}
	}
	profiles := map[string]toolSettings{}
	if !opts.Desk {
		_ = json.Unmarshal([]byte(opts.Preferences), &profiles)
		if profiles == nil {
			profiles = map[string]toolSettings{}
		}
		if s.Session.Device != "" {
			profiles[s.toolKey()] = s.Tools
		}
	}
	storedProfiles := opts.Preferences
	opts.Preferences = ""
	if s.Session.Expires <= time.Now().Unix() {
		s = saved{Desk: opts.Desk, Device: api.Hash(pub), Base: realm}
	}
	if a := s.Install; a != nil && (a.When > time.Now().Unix() || time.Since(time.Unix(a.When, 0)) > 24*time.Hour) {
		s.Install = nil
	}
	if !opts.Desk && s.Session.Token != "" {
		c.Rules = client.NewRuleCache(opts.RuleDir, realm+"|"+s.Session.Device)
	}
	c.Token = s.Session.Token
	c.EntryDNS = s.Tools.entryLookup()
	if feed != nil {
		c.Origins = &client.Origins{}
	}
	m := &Engine{profiles: profiles, options: opts, c: c, sess: s, feed: feed}
	m.startHistory(s.Session, false)
	m.restoreLogs(storedProfiles)
	m.restoreNotice()
	// Restore a stale, owned proxy before the first network operation, including
	// cold starts with no usable public configuration cache.
	if !opts.SystemTunnel && opts.TestTarget == "" && feed != nil && (opts.Target.Platform == "linux" || opts.Target.Platform == "windows" || opts.Target.Platform == "macos") {
		m.lease = sysproxy.Desktop()
		m.proxyWarning = m.lease.Recover() != nil
	}
	if feed != nil {
		now := time.Now()
		feed.Restore([]byte(opts.Cache), now)
		if opts.PeerCache != "" {
			// Each Apple process owns its cache slot. A stale writer cannot
			// overwrite a newer revision published by the other process.
			feed.Restore([]byte(opts.PeerCache), now)
		}
		if feed.Last.Fresh(now) {
			m.c.Base = feed.Last.API
			m.c.Origins.Set(feed.Last.APIs, feed.Last.Expires)
		} else if err := m.refreshConfig(context.Background(), time.Now()); err != nil {
			m.c.HTTP.CloseIdleConnections()
			return nil, err
		}
		m.options.Cache, m.options.PeerCache = "", ""
		if m.c.Token == "" || feed.Source != "cache" {
			_ = m.refreshPanel(context.Background(), true)
		}
	}
	return m, nil
}

// SavedSession must only be written to the operating system's protected storage.
func (m *Engine) SavedSession() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.c.Token == "" {
		return ""
	}
	b, _ := json.Marshal(m.sess)
	return string(b)
}
func (m *Engine) ReadPacket() []byte {
	p := m.packets.Load()
	if p == nil {
		return nil
	}
	return p.Read()
}
func (m *Engine) ReadInto(dst []byte, wait bool) int {
	p := m.packets.Load()
	if p == nil {
		return 0
	}
	return p.ReadInto(dst, wait)
}

// WritePacketN accepts a reusable host buffer. Stack.Write copies the
// valid prefix into the network stack before the host can reuse it.
func (m *Engine) WritePacketN(b []byte, n int) bool {
	return n > 0 && n <= len(b) && m.WritePacket(b[:n])
}
func (m *Engine) WritePacket(b []byte) bool { p := m.packets.Load(); return p != nil && p.Write(b) }
func (m *Engine) stop() {
	if m.policy != nil {
		m.policy.stop()
	}
	m.cancelLatency()
	if m.lease != nil && m.lease.Active() {
		m.proxyWarning = m.lease.Restore() != nil
	}
	if m.adapter != nil {
		m.adapter.Close()
		m.adapter = nil
	}
	if p := m.packets.Swap(nil); p != nil {
		p.Close()
	}
	if m.proxy != nil {
		m.proxy.close()
		m.proxy = nil
	}
	if m.active != nil {
		m.active.Close()
		m.policy = nil
		m.active = nil
	}
	if m.releaseUplink != nil {
		m.releaseUplink()
		m.releaseUplink = nil
		m.c.HTTP.CloseIdleConnections()
	}
	m.line = api.Line{}
}
func (m *Engine) Close() {
	m.cancelAssistance("")
	m.cancelMenus()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelAssistance("") // cover an action that was holding mu during Close
	m.history.Swap(nil).stop(false)
	m.stopChatFeed()
	m.stopDraft()
	m.stop()
	m.stopLocalInstaller()
	m.transfer.Stop()
	m.transfer = nil
	m.c.Rules.Close()
	m.c.HTTP.CloseIdleConnections()
}

// Never retain local credentials just because the server could not confirm
// revocation. The user can release an unconfirmed slot from another login.
func (m *Engine) finishLogout(confirmed bool) map[string]any {
	m.clear()
	state := m.status()
	if !confirmed && !m.options.Desk {
		state["logout_unconfirmed"] = true
	}
	return state
}

func (m *Engine) clear() {
	m.cancelAssistance("")
	m.cancelMenus()
	m.history.Swap(nil).stop(true)
	m.stopChatFeed()
	m.stopDraft()
	m.stop()
	m.cancelRestart()
	m.c.Rules.Close()
	m.c.Rules = nil
	m.guestChat = api.Session{}
	m.c.Token = ""
	m.networkCache = networkCache{}
	m.assistResetLine, m.assistResetGroup = "", ""
	m.marketingChecked = time.Time{}
	m.sess.Session = api.Session{}
	m.sess.Events = nil
	m.sess.Install = nil
	m.reportRetry, m.reported = time.Time{}, time.Time{}
	m.sess.Downloaded = 0
	m.sess.PreferredLine = ""
	m.sess.PreferredGroup = ""
	m.sess.PreferredName = ""
	m.previousTools = nil
	m.sess.Tools = toolSettings{}
	m.c.EntryDNS = nil
	m.logPaused = false
	m.logDropped = 0
	m.toolEvents = nil
	m.lastMedia = mediaHistory{}
	m.reports = nil
	m.mediaNames = nil
}

func encode(data any, e error) string {
	if e != nil {
		var a api.Error
		code := "unavailable"
		if errors.As(e, &a) {
			code = a.Code
		} else if errors.Is(e, client.ErrUnavailable) {
			code = "no_line"
		} else if errors.Is(e, context.DeadlineExceeded) {
			code = "timeout"
		}
		data = map[string]string{"error": code}
	}
	b, e := json.Marshal(data)
	if e != nil {
		return `{"error":"response"}`
	}
	return string(b)
}
func (m *Engine) Invoke(op, body string) string {
	if op == "toolProgress" {
		return encode(m.progress.Load(), nil)
	}
	if op == "stopTool" {
		if cancel := m.stopTool.Load(); cancel != nil {
			(*cancel)()
		}
		return "true"
	}
	if op == "chatWaitActive" {
		return m.chatWait(6 * time.Second)
	}
	if op == "chatWait" {
		return m.chatWait(25 * time.Second)
	}
	if op == "chatStop" {
		m.mu.Lock()
		m.stopChatFeed()
		m.mu.Unlock()
		return "true"
	}
	if len(body) > 768<<10 || len(body) > 65536 && op != "supportSend" && op != "avatar" {
		return encode(nil, invalid)
	}
	raw := json.RawMessage(body)
	if body == "" {
		raw = json.RawMessage("{}")
	}
	if !json.Valid(raw) {
		return encode(nil, invalid)
	}
	if op == "devicePresence" {
		return encode(m.devicePresence(raw))
	}
	if op == "menuCancel" {
		var key string
		if json.Unmarshal(raw, &key) != nil {
			return encode(nil, invalid)
		}
		if stop, ok := m.menuReads.Load(key); ok {
			stop.(context.CancelFunc)()
		}
		return "true"
	}
	if op == "menuRead" {
		return encode(m.readMenu(raw))
	}
	if (op == "supportCached" || op == "supportDraft") && !m.options.Desk {
		return encode(m.history.Load().local(op, raw))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	deadline := 20 * time.Second
	if op == "mediaCheck" || op == "lineCheck" {
		deadline = 55 * time.Second
		if op == "mediaCheck" {
			deadline = 70 * time.Second
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	if op == "mediaCheck" || op == "lineCheck" || op == "toolStatus" || op == "mediaList" {
		// Cancellation must not queue behind the diagnostic RPC holding mu.
		m.progress.Store(&toolProgress{Stage: "preparing"})
		defer m.progress.Store(nil)
		m.stopTool.Store(&cancel)
		defer m.stopTool.Store(nil)
	}
	data, e := m.run(ctx, op, raw)
	// Retry one transient read with a new proof. Never resubmit a purchase.
	if e != nil && op == "overview" && ctx.Err() == nil {
		var ne net.Error
		if errors.As(e, &ne) && ne.Timeout() || errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, io.EOF) {
			data, e = m.run(ctx, op, raw)
		}
	}
	var a api.Error
	if m.options.Desk && m.c.Token != "" && errors.As(e, &a) && a.Code == "forbidden" {
		var employee api.Staff
		if err := m.c.Do(ctx, "GET", "/v1/admin/me", nil, &employee); errors.Is(err, api.Error{Code: "unauthorized"}) || (err == nil && !employee.HasRole("support")) {
			e = api.Error{Code: "unauthorized"}
		}
	}
	if errors.As(e, &a) && a.Code == "unauthorized" && m.c.Token != "" && op != "password" {
		m.clear()
	}
	if settings, ok := data.(toolSettings); ok && e == nil {
		data = struct {
			toolSettings
			RulesHint string            `json:"rulesHint"`
			Library   client.RuleStatus `json:"library"`
		}{settings, m.rulesHint(), m.c.Rules.Status()}
	}
	m.noteTool(op, data, e)
	return encode(data, e)
}

var endpoints = map[string]string{
	"noticeArticleView": "POST account/announcements/view", "noticeAnnouncements": "GET account/announcements", "noticeArticleRead": "POST account/announcements/receipt",
	"noticeFeed": "GET account/notifications", "noticePage": "POST account/notifications/list", "noticeReceipt": "POST account/notifications/receipt",
	"noticePreferences": "GET account/notifications/preferences", "noticeSave": "POST account/notifications/preferences", "noticeSync": "POST account/notifications/sync",
	"noticeRegister": "POST account/notifications/push/register", "noticeUnregister": "POST account/notifications/push/unregister", "noticeStatus": "GET account/notifications/push/status",
	"noticeBot": "GET account/telegram", "noticeLink": "POST account/telegram/link", "noticeUnlink": "POST account/telegram/unlink",
	"recoverCode": "POST auth/recover/code", "recover": "POST auth/recover", "emailCode": "POST account/email/code", "emailChange": "POST account/email", "avatar": "POST account/avatar", "closeAccount": "POST account/close",
	"overview": "GET client/overview", "register": "POST auth/register", "registerCode": "POST auth/register/code", "account": "GET account", "devices": "GET devices/roster",
	"traffic":     "GET account/traffic",
	"giftPreview": "POST wallet/gifts/preview", "giftHistory": "GET wallet/gifts", "rewards": "GET wallet/rewards", "marketingRead": "POST marketing/read",
	"store": "GET store", "coupons": "GET coupons", "quote": "POST store/quote",
	"orders": "GET orders", "checkout": "POST orders", "wallet": "GET wallet", "history": "GET wallet/history",
	"invites": "POST wallet/invites", "withdrawals": "GET wallet/withdrawals", "withdraw": "POST wallet/withdraw", "transfer": "POST wallet/transfer",
	"redeem": "POST wallet/redeem", "advance": "POST account/advance", "approve": "POST auth/qr/approve",
	"password": "POST auth/password", "logout": "POST auth/logout",
}

func (m *Engine) checkMemberAccess(ctx context.Context, op string) error {
	if m.panelBase != m.c.Base {
		_ = m.refreshPanel(ctx, false)
	}
	d := m.feed.Last
	if (op == "register" || op == "registerCode") && !m.canRegister() {
		return api.Error{Code: "disabled"}
	}
	if !m.effectiveFeatures().Support && strings.HasPrefix(op, "support") && op != "supportConsent" {
		m.history.Swap(nil).stop(true)
		return api.Error{Code: "disabled"}
	}
	if update := m.targetUpdate(d); update != nil && update.Required && op != "health" && op != "content" {
		return api.Error{Code: "update_required"}
	}
	return nil
}

func (m *Engine) run(ctx context.Context, op string, b json.RawMessage) (any, error) {
	if op == "toolLog" || op == "toolLogClear" || op == "toolLogPause" || op == "toolLogResume" {
		if m.options.Desk || m.c.Token == "" {
			return nil, invalid
		}
		switch op {
		case "toolLogPause":
			m.logPaused = true
		case "toolLogResume":
			m.logPaused = false
		case "toolLogClear":
			m.logDropped = 0
			m.toolEvents = nil
		}
		return map[string]any{"events": m.toolEvents, "paused": m.logPaused, "dropped": m.logDropped}, nil
	}
	if op == "diagnosticHistory" || op == "mediaChoice" || op == "tools" || op == "toolChange" || op == "toolUndo" || op == "syncTools" || op == "dnsPreferences" || op == "checkResolvers" || op == "checkRule" {
		if m.c.Token == "" || m.options.Desk {
			return nil, invalid
		}
		if op == "tools" {
			return m.sess.Tools, nil
		}
		switch op {
		case "diagnosticHistory":
			return m.readCheck(b)
		case "mediaChoice":
			return m.changeMediaMode(b)
		case "checkRule":
			return m.checkRule(b)
		case "dnsPreferences":
			var req struct{ Defaults bool }
			if json.Unmarshal(b, &req) != nil {
				return nil, invalid
			}
			return m.sess.Tools.dnsPreferences(req.Defaults), nil
		case "checkResolvers":
			return checkResolvers(b)
		case "syncTools":
			return m.syncTools(b)
		case "toolUndo":
			if m.previousTools == nil {
				return nil, invalid
			}
			t := *m.previousTools
			m.previousTools = nil
			return m.installTools(t), nil
		}
		return m.changeTools(b)
	}
	switch op {
	case "updateArm", "updateResume", "updateReconnect", "updateDiscard", "updateFailed", "updateShutdown":
		return m.restart(ctx, op, b)
	case "select", "selectRoute", "connect", "disconnect", "logout", "login", "claim":
		m.lastMedia = mediaHistory{}
		m.reports = nil
		m.mediaNames = nil
		m.cancelRestart()
	}
	if op == "updateFeed" || op == "updateFeedClose" {
		return m.installerFeed(ctx, op, b)
	}
	if op == "updateLater" || op == "updateIgnore" {
		return m.muteRelease(ctx, op, b)
	}
	if op == "updateStart" || op == "updateState" || op == "updateCancel" || op == "updateReady" {
		return m.upgrade(ctx, op, b)
	}
	if op == "remote" || op == "foreground" || op == "updatePulse" {
		if m.feed == nil {
			return nil, invalid
		}
		// A panel-managed release doesn't require fetching a new signed bootstrap.
		if op == "remote" && m.feed.Last.Fresh(time.Now()) && m.signup.Catalog != nil {
			if err := m.refreshPanel(ctx, true); err != nil {
				return nil, err
			}
		} else {
			if e := m.configure(ctx, op); e != nil {
				return nil, e
			}
			if op == "updatePulse" && remote.DirectDesktop(m.updateTarget().Platform) && m.c.Base == m.panelBase && time.Since(m.panelChecked) < 30*time.Minute {
				m.reportRelease(ctx, false)
				return m.remoteView(), nil
			}
			if err := m.refreshPanel(ctx, op == "remote"); err != nil && op == "remote" && m.signup.Catalog != nil {
				return nil, err
			}
		}
		return m.remoteView(), nil
	}
	if m.feed != nil && op != "status" && op != "disconnect" && op != "latencyState" && op != "latencyCancel" {
		// Rendering local state never blocks. Serialize the first business
		// request with refresh so a retired API cannot invalidate the session.
		if op == "logout" && !m.feed.Last.Fresh(time.Now()) {
			return m.finishLogout(false), nil
		}
		if e := m.configure(ctx, op); e != nil {
			switch op {
			case "health":
				m.stop()
			case "logout":
				return m.finishLogout(false), nil
			}
			return nil, e
		}
		if !m.options.Desk && op != "logout" {
			if err := m.checkMemberAccess(ctx, op); err != nil {
				return nil, err
			}
		}
	}
	c := m.c
	var a struct {
		Email, Password, Line, Group, ID, Mode, Credential string
		System                                             bool
	}
	if json.Unmarshal(b, &a) != nil {
		return nil, invalid
	}
	if op == "status" {
		return m.status(), nil
	}
	if m.options.Desk {
		if op == "draftStart" || op == "draftNext" || op == "draftCancel" {
			return m.draftEvent(op, b)
		}
		return m.desk(ctx, op, b, a.ID, a.Email, a.Password)
	}
	if strings.HasPrefix(op, "support") || op == "content" {
		return m.help(ctx, op, b, a.ID)
	}
	switch op {
	case "disconnect":
		m.stop()
		return m.status(), nil
	case "login", "legacyLogin", "qr", "claim":
		if c.Token != "" {
			return nil, invalid
		}
		var s api.Session
		var e error
		if op == "qr" {
			pub, e := c.Key.PublicKey()
			if e != nil {
				return nil, e
			}
			var qr api.QR
			e = c.Do(ctx, "POST", "/v1/auth/qr/start", api.QRStart{Name: m.options.Name, Public: pub}, &qr)
			return qr, e
		}
		if op == "legacyLogin" {
			if !m.canExchangeLegacy() {
				return nil, api.Error{Code: "unauthorized"}
			}
			s, e = c.ExchangeFCBoard(ctx, a.Credential, m.options.Name)
		} else if op == "login" {
			s, e = c.Login(ctx, a.Email, a.Password, m.options.Name)
		} else {
			if !id.MatchString(a.ID) {
				return nil, invalid
			}
			e = c.Do(ctx, "POST", "/v1/auth/qr/claim", api.Code{Code: a.ID}, &s)
		}
		if e != nil {
			return nil, e
		}
		m.guestChat = api.Session{}
		m.c.Token = s.Token
		m.sess.Session = s
		m.startHistory(s, false)
		m.c.Rules = client.NewRuleCache(m.options.RuleDir, m.sess.Base+"|"+s.Device)
		m.sess.Tools = m.profiles[m.sess.toolKey()]
		m.c.EntryDNS = m.sess.Tools.entryLookup()
		m.reportRelease(ctx, true)
		return m.status(), nil
	}
	if c.Token != "" && (op == "recover" || op == "recoverCode") {
		return nil, invalid
	}
	if c.Token == "" && op != "register" && op != "registerCode" && op != "recoverCode" && op != "recover" {
		return nil, api.Error{Code: "unauthorized"}
	}
	switch op {
	case "latencyStart", "latencyState", "latencyCancel":
		return m.lineLatencies(op, b)
	case "noticeArticle":
		if !articleID.MatchString(a.ID) {
			return nil, invalid
		}
		var articles []map[string]json.RawMessage
		if err := m.c.Do(ctx, "GET", "/v1/account/announcements/"+a.ID, nil, &articles); err != nil {
			return nil, err
		}
		return nativeArticle(a.ID, articles)
	case "marketingSync":
		var input struct {
			Version string `json:"version"`
			Force   bool   `json:"force"`
		}
		if json.Unmarshal(b, &input) != nil {
			return nil, invalid
		}
		if input.Version == "" || (!input.Force && time.Since(m.marketingChecked) < time.Minute) {
			return map[string]bool{"changed": false}, nil
		}
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var result struct {
			Version string `json:"version"`
		}
		if err := c.Do(check, "GET", "/v1/marketing/version", nil, &result); err != nil {
			return nil, err
		}
		if result.Version == input.Version {
			m.marketingChecked = time.Now()
		}
		return map[string]bool{"changed": result.Version != "" && result.Version != input.Version}, nil
	case "ruleCheck":
		if c.Rules == nil || c.Token == "" {
			return nil, invalid
		}
		c.Rules.ForceNext()
		n, e := c.Network(ctx)
		if e != nil {
			return nil, e
		}
		m.rememberNetwork(n, true)
		deadline := time.Now().Add(2 * time.Second)
		for c.Rules.Status().State == "updating" && time.Now().Before(deadline) && ctx.Err() == nil {
			time.Sleep(50 * time.Millisecond)
		}
		return m.sess.Tools, nil
	case "networkSync":
		var input struct {
			Version string `json:"version"`
			Force   bool   `json:"force"`
		}
		if json.Unmarshal(b, &input) != nil {
			return nil, invalid
		}
		return m.syncNetwork(ctx, input.Version, input.Force, a.Line, a.Group)
	case "select", "checkSelection":
		if op == "select" {
			m.cancelLatency()
		}
		return m.selectRoute(ctx, a.Line, a.Group, op == "checkSelection")
	case "mediaCheck", "lineCheck", "mediaList", "toolStatus":
		if m.options.Desk || m.c.Token == "" {
			return nil, invalid
		}
		return m.toolCheck(ctx, op, b)
	case "network", "diagnose":
		n, e := c.Network(ctx)
		if e != nil {
			return nil, e
		}
		m.rememberNetwork(n, true)
		if op == "network" {
			return publicNetwork(n), nil
		}
		pool, e := m.roots(n)
		if e != nil {
			return nil, e
		}
		s, e := c.Choose(ctx, n.Lines, pool, "", 5*time.Second)
		if s == nil {
			return nil, e
		}
		if len(n.Checks) != 0 && api.CheckTargets(n.Checks) {
			s.Close()
			return append(s.Results, m.serviceChecks(ctx, n)...), nil
		}
		s.Close()
		return s.Results, nil
	case "connect":
		// Cancel joins the worker. Its final snapshot is now immutable.
		measured := m.latencies
		m.cancelLatency()
		if a.Line != "" && a.Group != "" {
			return nil, invalid
		}
		// A missing selection after a refresh or relaunch is not permission to
		// leave a previously selected group. Only an explicit select can do so.
		if a.Line == "" && a.Group == "" {
			a.Line, a.Group = m.sess.PreferredLine, m.sess.PreferredGroup
		}
		if m.active != nil {
			return nil, api.Error{Code: "already_connected"}
		}
		// Connection fetches the network snapshot once per grant cycle and
		// uses its current trust root. Keep only the explicit lab fallback.
		roots, e := m.roots(api.Network{})
		if e != nil {
			return nil, e
		}
		if a.Mode == "tun" {
			if a.System || m.options.TestTarget != "" || m.options.Desk || m.feed == nil || (m.options.Target.Platform != "windows" && m.options.Target.Platform != "linux") {
				return nil, invalid
			}
			release, err := uplink.Acquire()
			if err != nil {
				return nil, api.Error{Code: "adapter_unavailable"}
			}
			m.releaseUplink = release
			m.c.HTTP.CloseIdleConnections()
		}
		if a.Mode == "vpn" || a.Mode == "adapter" || a.Mode == "tun" || a.Mode == "proxy" {
			membudget.Start(m.options.Target.Platform)
		}
		live := &client.Connection{API: c, Timeout: 6 * time.Second, Line: a.Line, Group: a.Group, FallbackRoots: roots}
		if m.feed != nil {
			live.ApplyEndpoint(c.Base, time.Unix(m.feed.Last.Expires, 0))
		}
		if measured != nil && measured.err == nil && time.Since(measured.started) < networkInterval {
			live.Latencies = measured.snapshot.Lines
			live.LatencyVersion = measured.version
			live.LatencyAt = measured.started
		}
		policy := &liveTools{rules: c.Rules}
		live.OnRouting = policy.update
		line, e := live.Connect(ctx)
		if e != nil {
			live.Close()
			m.stop()
			return nil, e
		}
		m.active = live
		m.policy = policy
		m.applyTools(m.sess.Tools)
		live.StartRecovery()
		m.line = line
		switch a.Mode {
		case "vpn", "adapter", "tun":
			if a.Mode == "adapter" && (a.System || m.options.TestTarget != "" || m.options.Desk || m.feed == nil || (m.options.Target.Platform != "windows" && m.options.Target.Platform != "linux")) {
				m.stop()
				return nil, invalid
			}
			p, err := packet.NewWithDNS(m.policy.open, m.sess.Tools.NoAAAA || m.sess.Tools.NoIPv6)
			if err != nil {
				m.stop()
				return nil, err
			}
			m.policy.stack = p
			p.SetResolver(m.sess.Tools.realLookup(m.active))
			if a.Mode != "vpn" {
				m.adapter, err = desktopvpn.StartMode(p, a.Mode == "tun")
				if err != nil {
					m.stop()
					return nil, api.Error{Code: "adapter_unavailable"}
				}
			} else {
				m.packets.Store(p)
			}
		case "proxy":
			m.proxy, e = serveProxy(m.policy.open)
			if e == nil && a.System {
				if m.lease == nil || m.lease.Start(m.proxy.addr) != nil {
					e = api.Error{Code: "proxy_conflict"}
				}
			}
		case "probe":
			if m.options.TestTarget == "" {
				e = invalid
			}
		default:
			e = invalid
		}
		if e == nil && m.options.TestTarget != "" {
			e = m.echo(ctx)
		}
		if e != nil {
			m.stop()
			return nil, e
		}
		return m.status(), nil
	case "health":
		if m.adapter != nil && !m.adapter.Live() {
			m.stop()
			return nil, api.Error{Code: "adapter_unavailable"}
		}
		if m.active != nil {
			l, e := m.active.Health(ctx)
			if e != nil {
				m.stop()
				return nil, e
			}
			if l.ID != "" {
				m.line = l
			}
			// The system tunnel has its own engine on Apple devices. It must
			// observe new routes even while the main application is suspended.
			if err := m.checkNetwork(ctx, false); errors.Is(err, api.Error{Code: "unauthorized"}) {
				m.stop()
				return nil, err
			}
		}
		return m.status(), nil
	}
	endpoint := endpoints[op]
	if op == "olderOrders" || op == "order" || op == "revoke" || op == "inspect" || op == "cancel" || op == "pay" || op == "paymentMethods" {
		if !id.MatchString(a.ID) {
			return nil, invalid
		}
		switch op {
		case "olderOrders":
			endpoint = "GET orders/" + a.ID + "/older"
		case "order":
			endpoint = "GET orders/" + a.ID
		case "revoke":
			endpoint = "DELETE devices/" + a.ID
		case "inspect":
			endpoint = "GET auth/qr/" + a.ID
		case "paymentMethods":
			endpoint = "GET orders/" + a.ID + "/methods"
		case "pay":
			endpoint = "POST orders/" + a.ID + "/pay"
		case "cancel":
			endpoint = "POST orders/" + a.ID + "/cancel"
		}
		if op == "pay" {
			var choice struct {
				Channel  string `json:"channel"`
				Revision int64  `json:"revision"`
			}
			if json.Unmarshal(b, &choice) != nil || (choice.Channel == "") != (choice.Revision == 0) || choice.Revision < 0 {
				return nil, invalid
			}
			b = nil
			if choice.Channel != "" {
				b, _ = json.Marshal(choice)
			}
		} else {
			b = nil
		}
	}
	method, path, ok := strings.Cut(endpoint, " ")
	if !ok {
		return nil, invalid
	}
	var data json.RawMessage
	var request any
	if b != nil && method == "POST" {
		request = b
	}
	e := c.Do(ctx, method, "/v1/"+path, request, &data)
	if op == "devices" && e != nil && (errors.Is(e, api.Error{Code: "not_found"}) || e.Error() == "HTTP 404") {
		// An older panel only exposes the original list.
		e = c.Do(ctx, "GET", "/v1/devices", nil, &data)
	}
	if op == "overview" && e == nil {
		m.marketingChecked = time.Now()
		var snapshot struct {
			Network *api.Network `json:"network"`
			Store   []struct {
				Plan, Description string
				DescriptionEN     string `json:"description_en"`
			} `json:"store"`
			InviteURL string     `json:"invite_url"`
			Wallet    api.Wallet `json:"wallet"`
		}
		if json.Unmarshal(data, &snapshot) == nil {
			// Normalize the directory even with an older panel. Retain unknown
			// extensions elsewhere in the overview.
			needsURL := snapshot.InviteURL == "" && snapshot.Wallet.Code != "" && m.feed != nil && len(m.feed.Last.Sites) > 0
			var overview map[string]json.RawMessage
			if err := json.Unmarshal(data, &overview); err != nil {
				return nil, err
			}
			if needsURL {
				if u, err := url.Parse(m.feed.Last.Sites[0]); err == nil && u.Scheme == "https" && u.Host != "" {
					overview["invite_url"], _ = json.Marshal("https://" + u.Host + "/#/register?invite=" + url.QueryEscape(snapshot.Wallet.Code))
				}
			}
			if snapshot.Network != nil {
				n := *snapshot.Network
				c.Rules.Poll(c, n.Library, false)
				m.rememberNetwork(n, false)
				overview["network"], e = json.Marshal(publicNetwork(n))
				if e != nil {
					return nil, e
				}
			}
			// Generate runs locally so existing panels and saved plans work unchanged.
			descriptions := make(map[string][]plantext.Run)
			descriptionsEN := make(map[string][]plantext.Run)
			for _, p := range snapshot.Store {
				if p.DescriptionEN != "" {
					descriptionsEN[p.Plan] = plantext.Parse(p.DescriptionEN)
				}
				if p.Description != "" {
					descriptions[p.Plan] = plantext.Parse(p.Description)
				}
			}
			if len(descriptionsEN) > 0 {
				overview["planTextEN"], e = json.Marshal(descriptionsEN)
				if e != nil {
					return nil, e
				}
			}
			overview["planText"], e = json.Marshal(descriptions)
			if e != nil {
				return nil, e
			}
			data, e = json.Marshal(overview)
		}
	}
	if op == "logout" {
		return m.finishLogout(e == nil || errors.Is(e, api.Error{Code: "unauthorized"})), nil
	}
	if e == nil && (op == "password" || op == "closeAccount" || op == "emailChange" || op == "revoke" && m.sess.Session.Device == a.ID) {
		m.clear()
	}
	return data, e
}
func (m *Engine) roots(n api.Network) (*x509.CertPool, error) {
	if len(n.Trust) == 0 && len(m.options.Root) > 0 {
		cert, e := x509.ParseCertificate(m.options.Root)
		if e != nil {
			return nil, e
		}
		p := x509.NewCertPool()
		p.AddCert(cert)
		return p, nil
	}
	return client.Trust(n.Trust).Pool()
}
func (m *Engine) status() map[string]any {
	state := map[string]any{"library": m.c.Rules.Status(), "rulesHint": m.rulesHint(), "transport": m.sess.Tools.Transport, "route_mode": m.policy.effectiveMode(m.sess.Tools.Mode), "preferred_name": m.sess.PreferredName, "preferred_line": m.sess.PreferredLine, "preferred_group": m.sess.PreferredGroup, "logged": m.c.Token != "", "connected": m.active != nil, "line": m.line.ID, "name": m.line.Name, "lab": m.options.TestTarget != ""}
	if !m.options.Desk && m.c.Token != "" {
		// Local cache namespace only. Never expose the session credential to the UI.
		state["unreadScope"] = memberScope(m.c.Token)
	}
	if m.active != nil {
		state["capacity"] = m.active.Stats()
		state["recovering"] = m.active.Recovering()
		if m.adapter != nil {
			state["adapter"] = m.adapter.Stats()
			state["connected"] = m.adapter.Live()
		}
	}
	if m.feed != nil && m.feed.Last.Fresh(time.Now()) {
		state["remote"] = m.remoteView()
	}
	if m.lease != nil {
		state["system"] = m.lease.Active()
		state["proxy_warning"] = m.proxyWarning
	}
	if m.proxy != nil {
		state["proxy"] = m.proxy.addr
	}
	return state
}
func (m *Engine) echo(ctx context.Context) error {
	s, e := m.active.OpenProbe(ctx, "tcp", m.options.TestTarget)
	if e != nil {
		return e
	}
	defer s.CancelRead(0)
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(4 * time.Second))
	msg := bytes.Repeat([]byte("FCP1"), 128)
	if _, e = s.Write(msg); e != nil {
		return e
	}
	recv := make([]byte, len(msg))
	if _, e = io.ReadFull(s, recv); e != nil || !bytes.Equal(recv, msg) {
		return errors.New("echo")
	}
	return nil
}
