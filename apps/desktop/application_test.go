package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fastcat.local/platform/internal/control"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/sdk/remote"
)

type fakeVault struct{ value secrets }

func (v *fakeVault) Load() (secrets, error) { return v.value, nil }
func (v *fakeVault) Save(d secrets) error   { v.value = d; return nil }
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

type identityInbox struct{ message control.VerificationMessage }

func (inbox *identityInbox) Send(_ context.Context, _ string, value any) error {
	inbox.message = value.(control.VerificationMessage)
	return nil
}

func TestNativeDesktop(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("local lab only")
	}
	must(t, experience.Run(t.Context(), "127.0.0.1", dsn, true, func(s experience.Scene) error {
		p := s.Config
		pub, private, e := ed25519.GenerateKey(rand.Reader)
		must(t, e)
		boot := remote.Bootstrap{Deployment: "fcp-lab", PublicKey: pub, Minimum: 1, URLs: []string{p.Base + "/oss/fastcat.json"}}
		now := time.Now().Unix()
		doc := remote.Document{Deployment: boot.Deployment, Format: remote.Format, API: p.Base, Revision: 7, Issued: now, Expires: now + 1200, Sites: []string{p.Base}, Privacy: p.Base + "/privacy", Terms: p.Base + "/terms", Features: remote.Features{Support: true, Registration: true, Latency: "number"}, Releases: []remote.Release{}}
		raw, e := remote.Sign(doc, private)
		must(t, e)
		must(t, s.API.ConfigurePublic(boot))
		must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/releases", api.PublishConfig{Digest: doc.Digest(), Document: string(raw)}, nil))
		cfg, _ := json.Marshal(map[string]any{"test_target": p.Target, "root": p.DER, "oss": boot})
		for _, platform := range []string{"windows", "linux"} {
			v := &fakeVault{}
			dir := t.TempDir()
			initApp := func(build int64) *app {
				return &app{settings: cfg, lab: true, dir: dir, vault: v, target: remote.Host(platform, "1.0.0", build)}
			}
			a := initApp(1)
			must(t, a.setup())
			credentials := map[string]string{"email": nonce() + "@example.invalid", "password": nonce()}
			step := func(action string, fields map[string]string) page {
				t.Helper()
				page, e := a.handle(event{action: action, fields: fields})
				if e != nil || page.err {
					t.Fatalf("%s: %v %s", action, e, page.notice)
				}
				return page
			}
			if a.cache != string(raw) || a.status.Remote.Digest != doc.Digest() {
				t.Fatal("native app read a different document")
			}
			inbox := &identityInbox{}
			s.API.Mailer = inbox
			check := func(purpose string) string {
				ok, e := s.API.DispatchVerification(t.Context())
				must(t, e)
				if !ok || inbox.message.Purpose != purpose {
					t.Fatal("verification queue")
				}
				return inbox.message.Code
			}
			step("signup", credentials)
			deadline := time.Now().Add(7 * time.Second)
			for {
				p := step("inbox", nil)
				if a.alerts.unread > 0 {
					var action string
					for _, r := range p.rows {
						if strings.HasPrefix(r.id, "notice:") {
							action = r.id
							break
						}
					}
					if action == "" || step(action, nil).section != "notice" {
						t.Fatal("notice details")
					}
					step("noticeBack", nil)
					if len(a.alerts.ids) > 0 {
						step("noticeMark", nil)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("did not receive welcome")
				}
				time.Sleep(100 * time.Millisecond)
			}
			hasButton := func(p page, id string) bool {
				for _, row := range p.rows {
					if row.id == id {
						return true
					}
				}
				return false
			}
			inboxPage := step("inbox", nil)
			if !hasButton(inboxPage, "noticeMessages") || !hasButton(inboxPage, "noticeAnnouncements") || hasButton(inboxPage, "noticeSettings") {
				t.Fatal("unexpected inbox actions")
			}
			if a.alerts.messagesOnly || !hasButton(step("noticeMessages", nil), "inbox") || !a.alerts.messagesOnly {
				t.Fatal("inbox should default to all and allow filtering to messages")
			}
			if !hasButton(step("noticeAnnouncements", nil), "inbox") {
				t.Fatal("missing messages tab")
			}
			step("inbox", nil)
			if !hasButton(step("profile", nil), "content") {
				t.Fatal("documentation missing from profile")
			}
			docs := step("content", nil)
			if hasButton(docs, "noticeAnnouncements") || !hasButton(docs, "profile") || hasButton(docs, "tools") {
				t.Fatal("unexpected document actions")
			}
			step("profile", nil)
			menu := step("tools", nil)
			if !hasButton(menu, "noticeSettings") || hasButton(menu, "content") {
				t.Fatal("unexpected tools menu")
			}
			if !hasButton(step("noticeSettings", nil), "tools") {
				t.Fatal("preferences must return to tools")
			}
			step("noticeToggle:1", nil)
			if noticeOptions[1].on(&a.alerts.prefs) {
				t.Fatal("mail still enabled")
			}
			step("noticeToggle:1", nil)
			step("noticeQuiet", nil)
			step("noticeSave", map[string]string{"start": "22:30", "end": "07:16"})
			if a.alerts.prefs.Prefs.QuietStart != 1350 || a.alerts.prefs.Prefs.QuietEnd != 436 {
				t.Fatal("quiet hours")
			}
			step("noticeQuiet", nil)
			step("noticeSave", map[string]string{"start": "00:00", "end": "00:00"})
			step("profile", nil)
			file := filepath.Join(t.TempDir(), "image.png")
			var photo bytes.Buffer
			must(t, png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 180, 220))))
			must(t, os.WriteFile(file, photo.Bytes(), 0600))
			step("avatar", nil)
			step("save-avatar", map[string]string{"file": file})
			if len(a.thumbnail()) == 0 {
				t.Fatal("missing thumbnail")
			}
			step("avatar", nil)
			step("remove-avatar", nil)
			if len(a.thumbnail()) != 0 {
				t.Fatal("removed thumbnail still visible")
			}
			step("emailChange", nil)
			credentials["email"] = nonce() + "@example.invalid"
			step("send-code", credentials)
			credentials["code"] = check("email")
			step("verify", credentials)
			if a.status.Logged || v.value.Session != "" {
				t.Fatal("old session after changing address")
			}
			step("recover", nil)
			step("send-code", credentials)
			credentials["code"] = check("reset")
			credentials["password"] = nonce()
			step("verify", credentials)
			step("signin", credentials)
			if a.overview.Account.Email != credentials["email"] {
				t.Fatal("missing new address")
			}
			if a.status.Remote.Platform != platform || len(a.overview.Devices) != 1 || len(v.value.Device) != 32 || v.value.Session == "" {
				t.Fatal("native session")
			}
			step("store", nil)
			step("purchase:pair", nil)
			if a.checkout.Quote.Payable != 1900 {
				t.Fatal("unexpected price")
			}
			step("checkout", nil)
			var orders []api.Order
			must(t, a.call("orders", nil, &orders))
			if len(orders) != 1 {
				t.Fatal("order")
			}
			step("pay:"+orders[0].ID, nil)
			template := api.CouponTemplate{Trigger: "manual", Enabled: true, Days: 30, PerUser: 1, Offer: api.Coupon{Title: "Native renewal", Discount: api.Discount{Type: "amount", Value: 50}, Kinds: []string{"renew"}}}
			must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/coupon-templates", template, &template))
			batch := api.CouponBatch{Key: nonce(), TemplateID: template.ID, Revision: template.Revision, Scope: "emails", Emails: []string{credentials["email"]}, Offer: template.Offer}
			var review api.BatchReview
			must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/campaigns/preview", batch, &review))
			must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/campaigns/issue", api.BatchApproval{Batch: batch, Review: review}, nil))
			if hasButton(step("coupons", nil), "claimCoupon") {
				t.Fatal("retired code form")
			}
			step("news", nil)
			if a.overview.Marketing.Unread == 0 || len(a.overview.Coupons) == 0 {
				t.Fatal("no issued coupon or unread message")
			}
			step("markNews", nil)
			if a.overview.Marketing.Unread != 0 {
				t.Fatal("messages still unread")
			}
			step("rewards", nil)
			var created struct{ ID int64 }
			must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/gift-batches", api.GiftBatchWrite{Action: "create", Key: nonce(), Name: "Gift" + platform, Prefix: "lab", Until: now + 7200, Count: 1, Offer: api.GiftOffer{Kind: "balance", Amount: 77}}, &created))
			var cards []string
			must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/gift-batches/export", api.GiftExport{ID: created.ID, Revision: 1, Confirm: true}, &cards))
			step("wallet", nil)
			starting := a.overview.Wallet.Balance
			step("redeem", nil)
			step("submit:redeem", map[string]string{"code": cards[0]})
			if a.confirm == nil || a.overview.Wallet.Balance != starting {
				t.Fatal("missing gift preview")
			}
			step("wallet", nil)
			if a.confirm != nil || a.overview.Wallet.Balance != starting {
				t.Fatal("cancelled preview changed wallet")
			}
			step("redeem", nil)
			step("submit:redeem", map[string]string{"code": cards[0]})
			step("yes", nil)
			step("giftHistory", nil)
			step("wallet", nil)
			if a.overview.Wallet.Balance != starting+77 {
				t.Fatal("redemption did not credit wallet")
			}
			for _, row := range step("profile", nil).rows {
				if row.id == "diagnose" {
					t.Fatal("standalone diagnostic screen")
				}
			}
			step("tools", nil)
			if a.page != "tools" {
				t.Fatal("settings did not open a new page")
			}
			step("tool:theme", nil)
			step("tool:appearance:dark", nil)
			step("tool:auto", nil)
			step("tool:rules", nil)
			step("tool:direct", map[string]string{"destination": "www.example.org"})
			step("tool:proxy", map[string]string{"destination": "192.0.2.0/24"})
			step("tool:up:1", nil)
			step("tool:flip:0", nil)
			step("tool:dns", nil)
			step("tool:save", map[string]string{"resolver": "https://dns.example.org/dns-query,tls://1.1.1.1"})
			if len(a.tools.Rules) != 2 || !a.tools.Rules[0].Direct || a.tools.DNS == "" || a.theme != "dark" || !a.tools.Auto {
				t.Fatal("tools not applied")
			}
			step("tool:edit:0", nil)
			step("tool:changeProxy:0", map[string]string{"destination": "changed.example.org"})
			step("tool:down:0", nil)
			if a.tools.Rules[1].Host != "changed.example.org" || a.tools.Rules[1].Direct {
				t.Fatal("edit or move")
			}
			step("tool:defaults", nil)
			step("tool:remove:0", nil)
			step("tool:remove:0", nil)
			step("tool:auto", nil)
			step("tool:appearance:", nil)
			diagnostics := step("tool:network", nil)
			var report string
			for _, row := range diagnostics.rows {
				if row.id == "copy:report" {
					report = row.detail
				}
			}
			if report == "" || strings.Contains(report, credentials["email"]) {
				t.Fatal("missing or unsafe report")
			}
			if a.status.Remote.Features.Support {
				preview := step("tool:reportChat", map[string]string{"draft": report})
				found := false
				for _, row := range preview.rows {
					if row.id == "text" && row.detail == report {
						found = true
					}
				}
				if !found || preview.section != "support" {
					t.Fatal("missing support draft")
				}
				var sent int
				must(t, s.API.DB.QueryRow(t.Context(), "SELECT count(*) FROM support_messages WHERE body=$1", report).Scan(&sent))
				if sent != 0 {
					t.Fatal("draft sent without confirmation")
				}
				step("tools", nil)
			}
			step("tool:toolLog", nil)
			step("tool:toolLogClear", nil)
			step("tool:back", nil)
			step("profile", nil)
			step("devices", nil)
			countGrants := func() int {
				var count int
				must(t, s.API.DB.QueryRow(t.Context(), "SELECT count(*) FROM grants").Scan(&count))
				return count
			}
			before := countGrants()
			list := step("lines", nil)
			if len(a.overview.Network.Lines) == 0 {
				t.Fatal("no lines")
			}
			preferred := a.overview.Network.Lines[0].ID
			hasRow := false
			for _, row := range list.rows {
				if row.id == "diagnose" {
					t.Fatal("standalone diagnostic action")
				}
				if row.id == "choose:"+preferred && row.detail != "" {
					hasRow = true
				}
			}
			if !hasRow {
				t.Fatal("missing inline delay")
			}
			waitLatency := func() {
				t.Helper()
				for a.latency.Running {
					time.Sleep(10 * time.Millisecond)
					p := step("@latency", nil)
					if !p.keep || p.delays["choose:"+preferred] == "" {
						t.Fatal("measurement replaced list")
					}
				}
				if !strings.HasSuffix(a.delayLabel(preferred), " ms") {
					t.Fatal("missing latency")
				}
			}
			waitLatency()
			run := a.latency.Run
			if !step("latency", nil).keep || a.latency.Run == run {
				t.Fatal("missing in-place retest")
			}
			waitLatency()
			if countGrants() != before || a.status.Connected {
				t.Fatal("probe created a session")
			}
			prev := a.overview.Network.Version
			if prev == "" || !step("@networkSync", map[string]string{"force": "true"}).keep {
				t.Fatal("unchanged list redrawn")
			}
			_, e = s.API.DB.Exec(t.Context(), "UPDATE lines SET revision=revision+1 WHERE id=$1", preferred)
			must(t, e)
			if step("@networkSync", map[string]string{"force": "true"}).keep || a.overview.Network.Version == prev {
				t.Fatal("foreground kept stale list")
			}
			step("choose:"+preferred, nil)
			if _, err := a.handle(event{action: "choose:non-existing"}); err == nil || a.selected != preferred {
				t.Fatal("accepted invalid preference")
			}
			if a.latency.Running {
				t.Fatal("measurement still running after selection")
			}
			chat := step("support", nil)
			if chat.chat.Thread == "" {
				t.Fatal("chat page missing visibility data")
			}
			step("@presence", map[string]string{"thread": chat.chat.Thread, "visible": "true"})
			checkPresence := func(want int) {
				t.Helper()
				var count int
				must(t, s.API.DB.QueryRow(t.Context(), "SELECT count(*) FROM notification_presence WHERE thread_id=$1", chat.chat.Thread).Scan(&count))
				if count != want {
					t.Fatalf("visibility got %d, want %d", count, want)
				}
			}
			checkPresence(1)
			if a.chatSnapshot.State != "new" || !hasChatAction(chat, "chat-human") {
				t.Fatal("cannot request an agent on a new chat")
			}
			// The command is independent from both fields. In particular,
			// the attachment is not read, uploaded, or cleared.
			draft := map[string]string{"text": "Hello from " + platform, "file": "missing-file"}
			handoff := step("chat-human", draft)
			if !handoff.relabel || hasChatAction(handoff, "chat-human") || a.chatSnapshot.State != "waiting" {
				t.Fatal("handoff did not preserve the draft and enter the human queue")
			}
			// Simulate a stale window on another device. The server rejects
			// a repeated handoff and the controller refreshes the live chat.
			a.chatSnapshot.State = "new"
			if p := step("chat-human", draft); !p.relabel || a.chatSnapshot.State != "waiting" {
				t.Fatal("stale handoff did not reconcile")
			}
			var commands int
			must(t, s.API.DB.QueryRow(t.Context(), "SELECT count(*) FROM support_messages WHERE thread_id=$1 AND NOT from_staff AND body='转人工'", chat.chat.Thread).Scan(&commands))
			if commands != 1 {
				t.Fatal("handoff repeated or sent draft")
			}
			if p := step("send", map[string]string{"text": draft["text"]}); p.relabel {
				t.Fatal("a delivered message should clear the composer")
			}
			// Closing without another message must update the visible state.
			_, e = s.API.DB.Exec(t.Context(), "UPDATE support_threads SET closed=true WHERE id=$1", chat.chat.Thread)
			must(t, e)
			if p := step("@tick", nil); p.keep || !p.relabel || a.chatSnapshot.State != "closed" {
				t.Fatal("state-only chat change not rendered")
			}
			var alert int64
			must(t, s.API.DB.QueryRow(t.Context(), `WITH ev AS (
 INSERT INTO notification_events(kind,ref,target,processed) SELECT 'support.reply',id,account_id,1 FROM support_threads WHERE id=$1 RETURNING id,ref,target)
 INSERT INTO notification_messages(event_id,recipient,audience,title,body,destination,resource,visible,language,created)
 SELECT id,target,'user','客服','已回复','support',ref,true,'zh',1 FROM ev RETURNING id`, chat.chat.Thread).Scan(&alert))
			for _, prefix := range []string{"noticeAlert:", "notice:"} {
				step("home", nil)
				if p := step(prefix+strconv.FormatInt(alert, 10), nil); p.section != "support" || p.chat.Thread != chat.chat.Thread {
					t.Fatal("support notification did not open the signed-in conversation")
				}
			}
			step("@presence", map[string]string{"thread": chat.chat.Thread, "visible": "false"})
			checkPresence(0)
			step("home", nil)
			step("connect", nil)
			if a.status.Proxy == "" || a.status.System {
				t.Fatal("local proxy")
			}
			proxy := a.status.Proxy
			_, e = s.API.DB.Exec(t.Context(), "UPDATE lines SET name=$1,revision=revision+1 WHERE id=$2", "renamed-"+platform, preferred)
			must(t, e)
			if step("@networkSync", map[string]string{"force": "true"}).keep || a.status.Name != "renamed-"+platform {
				t.Fatal("connected title kept a stale name")
			}
			a.status.Line, a.status.Name = "previous", "previous"
			if step("@tick", nil).keep || a.status.Line != preferred || a.status.Name != "renamed-"+platform || a.status.Proxy != proxy {
				t.Fatal("health did not repaint the recovered line in place")
			}
			step("disconnect", nil)
			session := v.value
			a.close()
			a = initApp(2)
			must(t, a.setup())
			if !a.status.Logged || a.status.Remote.Source != "cache" || a.selected != preferred {
				t.Fatal("persist")
			}
			step("home", nil)
			if len(a.overview.Devices) != 1 || a.overview.Account.Plan != "pair" {
				t.Fatal("upgrade")
			}
			step("logout", nil)
			step("yes", nil)
			if a.status.Logged || v.value.Session != "" || v.value.Device == nil || a.cache == "" {
				t.Fatal("logout")
			}
			a.close()
			v.value = secrets{Session: session.Session}
			a = initApp(2)
			must(t, a.setup())
			if a.status.Logged {
				t.Fatal("copied session accepted with a different signing key")
			}
			a.close()
		}
		return nil
	}))
}

func TestProxyAndUsage(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("local lab only")
	}
	must(t, experience.Run(t.Context(), "127.0.0.1", dsn, true, func(s experience.Scene) error {
		p := s.Config
		pub, private, e := ed25519.GenerateKey(rand.Reader)
		must(t, e)
		boot := remote.Bootstrap{Deployment: "fcp-lab", PublicKey: pub, Minimum: 1, URLs: []string{p.Base + "/oss/fastcat.json"}}
		now := time.Now().Unix()
		doc := remote.Document{Deployment: boot.Deployment, Format: remote.Format, API: p.Base, Revision: 1, Issued: now, Expires: now + 1200, Sites: []string{p.Base}, Privacy: p.Base + "/privacy", Terms: p.Base + "/terms", Features: remote.Features{Support: true, Registration: true, Latency: "number"}, Releases: []remote.Release{}}
		raw, e := remote.Sign(doc, private)
		must(t, e)
		must(t, s.API.ConfigurePublic(boot))
		must(t, s.Admin.Do(t.Context(), "POST", "/v1/admin/releases", api.PublishConfig{Digest: doc.Digest(), Document: string(raw)}, nil))
		cfg, _ := json.Marshal(map[string]any{"test_target": p.Target, "root": p.DER, "oss": boot})
		a := &app{settings: cfg, lab: true, dir: t.TempDir(), vault: &fakeVault{}, target: remote.Host("linux", "1.0.0", 1)}
		must(t, a.setup())
		defer a.close()
		var res struct{ Reply json.RawMessage }
		call := func(op string, args, out any, want string) {
			t.Helper()
			e := a.call(op, args, &res.Reply)
			if e != nil {
				if e.Error() == want {
					return
				}
				t.Fatal(op, e)
			}
			if want != "" {
				t.Fatal(op, "expected", want)
			}
			if out != nil {
				must(t, json.Unmarshal(res.Reply, out))
			}
		}
		call("login", map[string]string{"email": p.Email, "password": p.Password}, nil, "")
		if a.saved.Session == "" || bytes.Contains(res.Reply, []byte("token")) {
			t.Fatal("session exposure")
		}

		call("account", nil, nil, "")
		call("overview", nil, nil, "")
		if bytes.Contains(res.Reply, []byte("address")) || !bytes.Contains(res.Reply, []byte("welcome")) {
			t.Fatal("overview")
		}
		call("network", nil, nil, "")
		if bytes.Contains(res.Reply, []byte(p.Target)) || bytes.Contains(res.Reply, []byte("address")) {
			t.Fatal("endpoint exposure")
		}
		call("diagnose", nil, nil, "")
		if !bytes.Contains(res.Reply, []byte(`"status":"ok"`)) {
			t.Fatal("probe")
		}
		call("connect", map[string]any{"mode": "proxy", "system": true}, nil, "proxy_conflict")
		call("connect", map[string]string{"mode": "vpn"}, nil, "")
		call("health", nil, nil, "")
		call("disconnect", nil, nil, "")
		var state struct{ Proxy string }
		call("connect", map[string]string{"mode": "proxy"}, &state, "")
		c, err := net.DialTimeout("tcp", state.Proxy, 2*time.Second)
		must(t, err)
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		_, err = io.WriteString(c, "CONNECT "+p.Target+" HTTP/1.1\r\nHost: "+p.Target+"\r\n\r\n")
		must(t, err)
		reader := bufio.NewReader(c)
		response, err := http.ReadResponse(reader, &http.Request{Method: "CONNECT"})
		must(t, err)
		if response.StatusCode != 200 {
			t.Fatal(response.StatusCode)
		}
		msg := strings.Repeat("fastcat!", 64)
		_, err = io.WriteString(c, msg)
		must(t, err)
		b := make([]byte, len(msg))
		_, err = io.ReadFull(reader, b)
		must(t, err)
		if string(b) != msg {
			t.Fatal("proxy content mismatch")
		}
		call("disconnect", nil, nil, "")
		if v, e := net.DialTimeout("tcp", state.Proxy, time.Second); e == nil {
			v.Close()
			t.Fatal("proxy stayed open")
		}
		var quote api.Quote
		cart := api.Cart{Plan: "pair", Action: "purchase", Months: 1}
		call("quote", cart, &quote, "")
		if quote.Payable != 1710 || quote.CouponID != "welcome" {
			t.Fatal("pricing")
		}
		var order api.Order
		call("checkout", api.Checkout{Cart: cart, Expected: quote.Version, Expires: quote.ValidUntil, Key: "first"}, &order, "")
		for range 2 {
			call("pay", map[string]string{"id": order.ID}, &order, "")
			if order.State != "paid" {
				t.Fatal("not paid")
			}
		}
		call("cancel", map[string]string{"id": "../account"}, nil, "invalid_input")
		call("admin", nil, nil, "invalid_input")
		call("logout", nil, nil, "")
		if a.saved.Session != "" {
			t.Fatal("logout retained credentials")
		}
		call("account", nil, nil, "unauthorized")
		check, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		for {
			var used int64
			must(t, s.API.DB.QueryRow(check, "SELECT used FROM accounts WHERE email=$1", p.Email).Scan(&used))
			if used == 3072 {
				t.Log("identity, login, probe, VPN, CONNECT, checkout, callback replay, logout, bytes=3072")
				return nil
			}
			select {
			case <-check.Done():
				t.Fatalf("usage %d", used)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}))
}

func TestLineAliasPreference(t *testing.T) {
	const id = "ln-b67570a528e9d2d4"
	a := &app{group: id}
	n := api.Network{Lines: []api.Line{{ID: id, Name: "新加坡"}, {ID: "other", Name: "东京"}}, Groups: []api.Group{{ID: "asia", Lines: []string{id}}}}
	a.applyLines(n)
	if a.selected != id || a.group != "" {
		t.Fatal("saved group alias was not mapped to its authorized line")
	}
	a.selected, a.group = "", "asia"
	a.applyLines(n)
	if a.selected != "" || a.group != "asia" {
		t.Fatal("named group was lost")
	}
	a.group = id
	n.Lines = n.Lines[1:]
	a.applyLines(n)
	if a.selected != "" || a.group != id {
		t.Fatal("lost unavailable preference and silently selected global")
	}
}

func TestDesktopPersonalPeriodsAndLabels(t *testing.T) {
	a := &app{}
	a.overview.Store = []api.CatalogItem{{
		Product: api.Product{Plan: "pair", Prices: []api.Price{{Months: 12}, {Months: 0}, {Months: 1}, {Months: 3}}},
		Offer:   &api.StoreOffer{Periods: []api.PeriodEstimate{{Months: 12}, {Months: 3}}},
	}}
	if terms := a.periods("pair"); len(terms) != 2 || terms[0] != 3 || terms[1] != 12 {
		t.Fatalf("personal periods: %v", terms)
	}
	a.overview.Store[0].Offer = nil
	if terms := a.periods("pair"); len(terms) != 3 || terms[0] != 1 {
		t.Fatalf("legacy price list: %v", terms)
	}
	a.group = "ln-abcd1234"
	a.status.PreferredName = a.group
	if a.choiceName() == a.group || groupName(api.Group{ID: a.group}) == a.group {
		t.Fatal("internal line identifier exposed")
	}
}

func TestMarketingCouponHeadings(t *testing.T) {
	a := &app{}
	a.overview.Coupons = []api.WalletCoupon{
		{State: "reserved", Coupon: api.Coupon{Title: "A", Discount: api.Discount{Type: "amount", Value: 120}}},
		{State: "pending", Coupon: api.Coupon{Title: "B", Discount: api.Discount{Type: "percent", Value: 1250}}},
	}
	var text string
	for _, row := range a.coupons().rows {
		if row.kind == "heading" {
			text += row.text + "\n"
		}
		if strings.HasPrefix(row.id, "applyCoupon:") || strings.HasPrefix(row.id, "use:") {
			t.Fatalf("invalid action %s", row.id)
		}
	}
	for _, part := range []string{"−¥1.20", "−12.5%", tr("已锁定"), tr("待生效")} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %q", part, text)
		}
	}
}

func TestPlanCardActions(t *testing.T) {
	for _, tc := range []struct {
		renew, advance bool
		want           string
	}{
		{true, true, "purchase:p,advance"},
		{true, false, "purchase:p"},
		{false, true, "advance"},
		{false, false, ""},
	} {
		a := &app{}
		a.overview.Account.Plan = "p"
		a.overview.Account.Expires = time.Now().Add(45 * 24 * time.Hour).Unix()
		a.overview.Summary.Active = true
		a.overview.Summary.Renew = tc.renew
		a.overview.CanAdvance = tc.advance
		var p page
		var home page
		a.planCard(&home, false)
		for _, row := range home.rows {
			if row.id != "" {
				t.Fatalf("unexpected home plan action %s", row.id)
			}
		}
		a.planCard(&p, true)
		var ids []string
		for _, row := range p.rows {
			if row.id != "" {
				ids = append(ids, row.id)
			} else if len(ids) > 0 {
				t.Fatal("plan information below actions")
			}
		}
		if got := strings.Join(ids, ","); got != tc.want {
			t.Errorf("plan actions = %q, want %q", got, tc.want)
		}
	}
}

func TestPowerCaption(t *testing.T) {
	start := time.Unix(1_000, 0)
	row := item{kind: "primary", id: "connect", text: tr("点击连接")}
	if !row.powerButton() || row.powerCaption(start) != row.text {
		t.Fatal("missing connection prompt")
	}
	row.id, row.text = "disconnect", tr("断开连接")
	if row.powerCaption(start) != "" {
		t.Fatal("timer shown while recovering")
	}
	row.started = start
	for seconds, want := range map[int]string{-1: "00:00:00", 0: "00:00:00", 67: "00:01:07", 3601: "01:00:01", 90062: "25:01:02"} {
		if got := row.powerCaption(start.Add(time.Duration(seconds) * time.Second)); got != want {
			t.Errorf("elapsed %d: got %s, want %s", seconds, got, want)
		}
	}
}

func TestTunnelPreference(t *testing.T) {
	a := &app{}
	for _, value := range []string{"tun", "system", "adapter", "proxy"} {
		a.restoreTransport(value)
		want := value
		if value == "system" {
			want = "proxy"
		}
		if a.transportMode() != want || a.system != (value == "system") {
			t.Fatal(value)
		}
	}
	a.restoreTransport("tun")
	a.lab = true
	if a.transportMode() != "proxy" {
		t.Fatal("lab changed routes")
	}
}
