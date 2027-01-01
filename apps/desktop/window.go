package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/sdk/terminal"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/design/brand"
	"fastcat.local/platform/sdk/client"
	"fastcat.local/platform/sdk/plantext"
	"fastcat.local/platform/sdk/remote"
	"github.com/skip2/go-qrcode"
)

type state struct {
	UnreadScope               string
	Transport                 string
	RouteMode                 string `json:"route_mode"`
	Recovering                bool
	PreferredName             string `json:"preferred_name"`
	PreferredLine             string `json:"preferred_line"`
	PreferredGroup            string `json:"preferred_group"`
	Logged, Connected, System bool
	Warning                   bool `json:"proxy_warning"`
	Name, Line, Proxy         string
	Remote                    public
}
type public struct {
	HideStore                                         bool  `json:"hide_store"`
	HideInvite                                        bool  `json:"hide_invite"`
	UpdateRevision                                    int64 `json:"update_revision"`
	Remind                                            bool
	LegacyLogin                                       bool `json:"legacy_login"`
	InviteRequired                                    bool `json:"invite_required"`
	VerifyEmail                                       bool `json:"verify_email"`
	Features                                          remote.Features
	Update                                            *remote.Update
	Sites                                             []string
	Privacy, Terms, Source, Digest, Version, Platform string
	Build, Revision, Expires                          int64
}
type overview struct {
	api.WebOverview
	PlanText   map[string][]plantext.Run `json:"planText"`
	PlanTextEN map[string][]plantext.Run `json:"planTextEN"`
	Network    api.Network
}
type event struct {
	chatPreview bool
	draft       *localDraft
	origin      string // displayed root at dispatch, independent of the last SDK request
	action      string
	fields      map[string]string
}
type item struct {
	record                 *recordPart
	cardPad, cardGap       int
	iconAction, disabled   bool
	serviceCard            int
	summary                *serviceSummary
	toggle                 *bool
	bubbleTail             bool
	planCard               int // 1-based visual group, zero for the toolbar and other pages
	period                 *periodChoice
	menuRow, homeCard      bool
	routeSelected          bool
	routeCount             string
	routeOpen              bool
	value                  string
	toolbar                bool
	runs                   []plantext.Run
	started                time.Time
	quoteUntil             int64
	kind, text, id, detail string
	image                  []byte
}
type page struct {
	check                     *checkPage
	records                   bool
	nextRecords               string
	chatContact, promptAction string
	promptSeq                 int64
	more                      []homeOption
	slide                     *homeSlide
	articleID                 string
	chatPreview               bool
	root                      bool
	preserveScroll            bool // native display hint, never in the account snapshot
	roots                     *rootPages
	loginEmail, loginPassword string
	badges                    badgeCounts
	theme                     string
	shortcut, support         item
	restoreAt                 time.Time
	installing                bool
	chat                      api.ChatRead
	chatRound, alertID        int64
	alert, sound              bool
	relabel                   bool
	tracking                  bool
	title, section, notice    string
	tabs, rows                []item
	err                       bool
	keep                      bool
	measuring                 bool
	delays                    map[string]string
	focus                     string
}

func (p *page) add(kind, text, id, detail string) {
	p.rows = append(p.rows, item{kind: kind, text: text, id: id, detail: detail})
}
func (p *page) heading(s string)     { p.add("heading", s, "", "") }
func (p *page) label(s string)       { p.add("label", s, "", "") }
func (p *page) note(s string)        { p.add("note", s, "", "") }
func (p *page) button(s, act string) { p.add("button", s, act, "") }

// Use the native detail header in both GTK and Win32. A back action is
// neither a sidebar item nor an unread shortcut, even for the same target.
func (p *page) backTo(parent string) {
	p.shortcut = item{kind: "button", text: tr("返回"), id: parent, toolbar: true, detail: "back"}
}

func (p *page) menu(label, value, action string) {
	p.rows = append(p.rows, item{kind: "button", text: label, value: value, id: action, menuRow: true})
}

func (p *page) preference(title string, enabled bool, action string) {
	p.menu(title, yn(enabled, tr("已开启"), tr("已关闭")), action)
	p.rows[len(p.rows)-1].toggle = &enabled
}
func (r item) menuIndicator() string {
	if r.toggle != nil {
		return ""
	}
	if strings.HasPrefix(r.id, "guide:") {
		return "↗"
	}
	return "›"
}

// Metrics share the three-column geometry of the inbox selector without
// creating buttons or adding any focus stops.
func (p *page) metrics(labels, values [3]string) {
	for i, pos := range []string{"tab-first", "tab-middle", "tab-last"} {
		p.rows = append(p.rows, item{kind: "metric", text: labels[i], value: values[i], detail: pos})
	}
}
func (p *page) primary(s, act string) { p.add("primary", s, act, "") }
func (p *page) field(name, id string) { p.add("entry", name, id, "") }
func (p *page) picture(b []byte)      { p.rows = append(p.rows, item{kind: "image", image: b}) }
func (p *page) qr(link string) {
	if img, e := qrcode.Encode(link, qrcode.Medium, 230); e == nil {
		p.picture(img)
	}
}

type ui interface {
	display(page)
	running(bool)
	activate(id string, fields map[string]string) bool
	quit()
}
type deviceLogin struct {
	core  *terminal.Engine
	scope string
}

type window struct {
	promptDue       time.Time
	promptAction    string
	lastPrompt      int64
	login           atomic.Pointer[deviceLogin]
	lastLogin       *deviceLogin
	lastActive      bool
	nextDevicePulse time.Time

	changeSlide                    time.Time
	feedback                       memberFeedback
	syncHint                       time.Time
	chatDirty                      atomic.Bool
	tool                           atomic.Pointer[terminal.Engine]
	checkingTool                   bool
	toolLabel                      string
	toolCheck                      checkPage
	toolProgress                   checkProgress
	toolStopped                    bool
	invalidateInstall              func()
	restoreAt                      time.Time
	ui                             ui
	current                        page
	pending                        bool
	passive                        bool
	tabCheck                       time.Time
	scrollUntil                    time.Time
	pendingRows                    []item
	queued                         *event
	closing                        bool
	out                            chan page
	in                             chan event
	ended                          chan struct{}
	next                           time.Time
	focused, resume, checkingLines bool
	away                           time.Time
	nextLines, nextLatency         time.Time
	viewing                        string
	alertID                        int64
	nextPresence                   time.Time
	failure                        error
	step                           int
	since                          time.Time
}

// A temporary failure to fetch the bootstrap does not make a runnable
// installation unhealthy. The user can retry setup when connectivity returns.
func (a *app) started(err error) bool {
	return a.core != nil || errors.Is(err, api.Error{Code: "config_unavailable"})
}

func newWindow(a *app, v ui) *window {
	w := &window{ui: v, out: make(chan page, 1), in: make(chan event, 2), ended: make(chan struct{}), since: time.Now()}
	w.invalidateInstall = func() { a.installEpoch.Add(1) }
	go func() {
		wake := func() {
			if n, ok := v.(interface{ wakeUI() }); ok {
				n.wakeUI()
			}
		}
		defer wake()
		defer close(w.ended)
		defer a.close()
		var stream *terminal.Engine
		var stop chan struct{}
		stopStream := func() {
			if stream != nil {
				close(stop)
				stream.Invoke("chatStop", "")
				stream = nil
			}
		}
		defer stopStream()
		for e := range w.in {
			a.saveDraft(e.draft)
			if e.action == "@quit" {
				if e.fields["thread"] != "" {
					_ = a.call("supportPresence", map[string]any{"thread": e.fields["thread"], "visible": false}, nil)
				}
				return
			}
			opening := e.action == "support" && a.page != "support" && a.status.Logged && a.status.Remote.Features.Support && a.core != nil
			if opening {
				w.out <- a.previewChat(a.localConversation(0))
				wake()
			}
			w.tool.Store(a.core)
			p, err := a.handle(e)
			if err != nil && a.page == "support" && (e.action == "support" || e.action == "@tick" || strings.HasPrefix(e.action, "earlier:")) &&
				(err.Error() == "forbidden" || err.Error() == "not_found" || err.Error() == "disabled") {
				a.chatSnapshot = api.Thread{}
				a.visibleSeq = 0
				p = a.frame(tr(fcSupport))
				p.backTo(yn(a.status.Logged, "home", "login"))
				p.button(tr("重试"), "support")
				p.err, p.notice = true, message(err)
				err = nil
			}
			w.tool.Store(nil)
			if a.core == nil || !a.status.Logged || a.status.UnreadScope == "" {
				w.login.Store(nil)
			} else if prev := w.login.Load(); prev == nil || prev.core != a.core || prev.scope != a.status.UnreadScope {
				w.login.Store(&deviceLogin{a.core, a.status.UnreadScope})
			}
			if e.action == "@start" && a.receipt != nil && a.started(err) {
				a.receipt.Healthy()
				if a.receipt.Rollback {
					p.notice = tr("新版本启动异常，已恢复旧版本。")
				} else {
					p.notice = tr("更新成功")
				}
			}
			if err != nil {
				p.err = true
				p.notice = message(err)
				if a.core == nil {
					p.title = tr("服务配置")
					p.label(p.notice)
					p.primary(tr("重试"), "@start")
				} else if a.page == "login" && a.saved.Session == "" {
					p = a.login(false)
					p.err = true
					p.notice = message(err)
				} else {
					p.keep = true
				}
			}
			if stream != nil && (stream != a.core || !a.status.Logged || !a.status.Remote.Features.Support) {
				stopStream()
			}
			if stream == nil && a.core != nil && a.status.Logged && a.status.Remote.Features.Support && !a.lab {
				stream = a.core
				stop = make(chan struct{})
				go func(core *terminal.Engine, done <-chan struct{}) {
					for {
						select {
						case <-done:
							return
						default:
						}
						ok := core.Invoke("chatWait", "") == "true"
						select {
						case <-done:
							return
						default:
						}
						w.chatDirty.Store(true)
						wake()
						if !ok {
							select {
							case <-done:
								return
							case <-time.After(3 * time.Second):
							}
						}
					}
				}(stream, stop)
			}
			a.cacheBadges()
			p.badges = a.badgeCounts()
			p.theme = a.theme
			p.restoreAt = a.restoreAt
			a.prepareRoots(&p)
			w.out <- p
			wake()
		}
	}()
	w.show(page{title: tr("快猫"), notice: tr("正在读取服务配置…")})
	w.send("@start", nil)
	return w
}

// Called only on the native message loop. Coalesce focus transitions
// while the worker is handling a user action. Never take its pending click.
func (w *window) focus(active bool) {
	if w.focused == active {
		return
	}
	w.focused = active
	if active && strings.HasPrefix(w.promptAction, "assist-view:") {
		w.promptDue = time.Now().Add(3 * time.Second)
	}
	w.syncDevicePresence(time.Now())
	if active && w.current.support.id == "support" {
		w.chatDirty.Store(true)
	}
	if w.invalidateInstall != nil {
		w.invalidateInstall()
	}
	if !active {
		w.away = time.Now()
	} else {
		w.away = time.Time{}
	}
	w.resume = active && !w.nextLines.IsZero()
	if active {
		w.nextLines = time.Now().Add(30 * time.Second)
	}
}

func (w *window) send(id string, fields map[string]string) {
	if w.closing {
		return
	}
	if id == "tool:stop" {
		if w.checkingTool {
			w.toolStopped = true
		}
		if core := w.tool.Load(); core != nil && w.checkingTool {
			core.Invoke("stopTool", "")
		}
		return
	}
	if id == "tool:reportChat" {
		fields = nil
		if row := w.current.support; row.id == "copy:report" && strings.HasPrefix(row.detail, "FastCat · ") {
			fields = map[string]string{"draft": row.detail}
		}
		if fields == nil {
			return
		}
	}
	if strings.HasPrefix(id, "copy:") {
		copied := false
		if clipboard, ok := w.ui.(interface{ copyText(string) bool }); ok {
			if r := w.current.support; r.id == id && r.detail != "" {
				copied = clipboard.copyText(r.detail)
			}
			if id == "copy:proxy" {
				for _, option := range w.current.more {
					if option.id == id && option.hint != "" {
						copied = clipboard.copyText(option.hint)
						break
					}
				}
			}
			for _, r := range w.current.rows {
				if r.id == id && r.detail != "" {
					copied = clipboard.copyText(r.detail)
					break
				}
			}
		}
		w.copyResult(id, copied, time.Now())
		return
	}
	switch id {
	case "cancel-file", "return", "update-later", "update-ignore", "check", "logout", "disconnect":
		if w.invalidateInstall != nil {
			w.invalidateInstall()
		}
	}
	if tab, ok := strings.CutPrefix(id, "@tab:"); ok {
		if w.chooseRoot(tab) {
			return
		}
		fields = nil
		w.tabCheck = time.Now().Add(250 * time.Millisecond)
	}
	ev := event{action: id, fields: fields, draft: w.chatDraft(), chatPreview: w.current.chatPreview}
	if w.pending {
		if id != "@tick" && w.queued == nil {
			w.queued = &ev
		}
		return
	}
	if w.current.roots != nil {
		ev.origin = w.current.section
	}
	w.pending = true
	w.passive = homeNewsAction(id) || strings.HasPrefix(id, "noticeOpened:") || id == "@tick" || id == "@presence" || id == "@networkSync" || id == "@tabRefresh" || strings.HasPrefix(id, "@tab:") ||
		(id == "home" && w.current.root && w.current.section == "home")
	w.checkingLines = id == "@presence" || id == "@networkSync" || id == "@latency" || id == "latency" || strings.HasPrefix(id, "latency:")
	w.checkingTool = id == "tool:runStatus" || id == "tool:probeSelected" || id == "tool:runNetwork" && validProbeName(strings.TrimSpace(fields["domain"]))
	if w.checkingTool {
		w.toolStopped = false
		w.toolLabel = ""
		w.toolProgress = checkProgress{}
		w.toolCheck = checkPage{op: map[string]string{"tool:runNetwork": "lineCheck", "tool:probeSelected": "mediaCheck", "tool:runStatus": "toolStatus"}[id]}
		if w.current.check != nil {
			w.toolCheck = *w.current.check
		}
		if id == "tool:runNetwork" {
			w.toolCheck.domain = strings.TrimSpace(fields["domain"])
		}
		w.showProgress()
	} else if !w.passive && !w.checkingLines {
		w.ui.running(true)
		if id == "connect" {
			if native, ok := w.ui.(interface{ startConnection() }); ok {
				native.startConnection()
			}
		}
		if id == "send" && w.current.section == "support" {
			w.ui.display(page{keep: true, badges: w.current.badges, notice: tr("发送中")})
		}
		if strings.HasPrefix(id, "choose:") || strings.HasPrefix(id, "group:") {
			w.ui.display(page{keep: true, badges: w.current.badges, notice: tr("正在切换线路…")})
		}
	}
	w.in <- ev
}

func (w *window) showProgress() {
	var v checkProgress
	if core := w.tool.Load(); core != nil {
		if w.toolStopped {
			core.Invoke("stopTool", "")
			return
		}
		_ = json.Unmarshal([]byte(core.Invoke("toolProgress", "")), &v)
	}
	if v.Stage == "" && w.toolLabel != "" {
		return
	}
	label := fmt.Sprintf("%s/%d/%d/%d", v.Stage, v.Done, v.Total, len(v.Items))
	if label == w.toolLabel {
		return
	}
	w.toolProgress = v
	p := page{title: w.toolCheck.title(), theme: w.current.theme, section: "profile", tabs: w.current.tabs, badges: w.current.badges, preserveScroll: w.toolLabel != ""}
	w.toolLabel = label
	w.toolCheck.render(&p, &v, false)
	w.ui.display(p)
}
func (w *window) chatDraft() *localDraft {
	p := w.current
	if p.section != "support" || p.chat.Thread == "" {
		return nil
	}
	if input, ok := w.ui.(interface{ chatText() string }); ok {
		return &localDraft{Thread: p.chat.Thread, Round: p.chatRound, Text: input.chatText()}
	}
	return nil
}

func (w *window) show(p page) {
	if w.current.section != p.section || len(p.tabs) == 0 {
		w.clearFeedback()
	}
	w.pendingRows, w.scrollUntil = nil, time.Time{}
	if w.current.chatPreview && p.section == "support" && p.chat.Thread != "" {
		p.relabel = w.current.chat.Thread == "" || (w.current.chat.Thread == p.chat.Thread && w.current.chatRound == p.chatRound)
		if !p.relabel && w.current.chat.Thread == p.chat.Thread {
			// Keep new typing, but do not carry the previous round's draft or image.
			if d := w.chatDraft(); d != nil {
				for _, old := range w.current.rows {
					if old.id == "text" && d.Text != old.detail {
						for i, row := range p.rows {
							if row.id == "text" {
								p.rows[i].detail = d.Text
							}
						}
					}
				}
			}
		}
	}
	if p.section == "support" && w.current.section != "support" {
		// Never copy inputs (e.g. a file path) from an unrelated page.
		p.relabel = false
	}
	if len(p.tabs) == 0 {
		w.alertID = 0
	}
	if strings.HasPrefix(w.promptAction, "assist-view:") && w.promptAction != p.promptAction {
		w.promptAction = ""
	}
	if p.section != "support" || p.chatPreview || p.chat.Thread != w.current.chat.Thread ||
		p.chatRound != w.current.chatRound || p.chatContact != w.current.chatContact {
		w.promptAction = ""
	}
	if !p.chatPreview && p.promptSeq > w.lastPrompt && p.promptAction != "" {
		w.lastPrompt, w.promptAction = p.promptSeq, p.promptAction
		w.promptDue = time.Now().Add(3 * time.Second)
	}
	w.current = p
	w.scheduleSlide()
	w.current.loginPassword = ""
	w.ui.display(p)
	if p.chat.Thread != "" {
		w.nextPresence = time.Time{}
	}
}

// Run only after the window actually rendered the latest page. A poll that
// learns of newer messages is never a read receipt for undisplayed messages.
func (w *window) readingHistory() bool {
	ui, ok := w.ui.(interface{ atChatEnd() bool })
	return ok && w.current.chat.Thread != "" && !ui.atChatEnd()
}
func (w *window) chatPresence(now time.Time) bool {
	want := w.current.chat
	if !w.focused || w.current.chatPreview || w.readingHistory() {
		want = api.ChatRead{}
	}
	if w.viewing == want.Thread && (w.viewing == "" || now.Before(w.nextPresence)) {
		return false
	}
	fields := map[string]string{"thread": w.viewing, "visible": "false"}
	if want.Thread != "" {
		fields = map[string]string{"thread": want.Thread, "visible": "true", "seq": strconv.FormatInt(want.Seq, 10)}
	}
	w.viewing, w.nextPresence = want.Thread, now.Add(15*time.Second)
	w.send("@presence", fields)
	return true
}

// Run on the UI thread independently of the chat and route refresh timers.
// Snapshot the login to avoid ever sending a queued transition for a new user.
func (w *window) syncDevicePresence(now time.Time) {
	login := w.login.Load()
	if login == nil || w.closing {
		w.lastLogin = nil
		return
	}
	if w.lastLogin == login && w.lastActive == w.focused && (!w.focused || now.Before(w.nextDevicePulse)) {
		return
	}
	w.lastLogin, w.lastActive, w.nextDevicePulse = login, w.focused, now.Add(time.Minute)
	data, _ := json.Marshal(map[string]any{"scope": login.scope, "foreground": w.focused, "at_ms": now.UnixMilli()})
	go login.core.Invoke("devicePresence", string(data))
}

func (w *window) finish() {
	if w.closing {
		return
	}
	if w.invalidateInstall != nil {
		w.invalidateInstall()
	}
	w.focus(false)
	w.closing = true
	w.in <- event{action: "@quit", draft: w.chatDraft(), fields: map[string]string{"thread": w.viewing}}
}
func (w *window) tick() bool {
	now := time.Now()
	w.syncDevicePresence(now)
	w.expireFeedback(now)
	if !w.pending && !w.closing && w.promptAction != "" && (w.focused || !strings.HasPrefix(w.promptAction, "assist-view:")) && !now.Before(w.promptDue) {
		action := w.promptAction
		w.promptAction = ""
		if w.focused && w.current.section == "support" && !w.current.chatPreview {
			w.send(action, nil)
			return true
		}
	}
	if !w.pending && !w.closing && w.focused && w.current.section == "noticeArticle" && w.current.articleID != "" {
		id := w.current.articleID
		w.current.articleID = ""
		w.send("noticeOpened:"+id, nil)
		return true
	}
	select {
	case <-w.ended:
		return false
	case p := <-w.out:
		if p.chatPreview {
			if !w.closing {
				w.ui.running(false)
				w.show(p)
				w.syncHint = time.Now().Add(time.Second)
			}
			return true
		}
		w.syncHint = time.Time{}
		if w.checkingTool {
			w.checkingTool = false
			if w.toolStopped && p.keep && w.current.check != nil && p.section != "login" {
				p = w.current
				p.rows = nil
				p.support = item{}
				c := w.toolCheck
				c.data = checkReport{Items: w.toolProgress.Items}
				p.check = &c
				c.render(&p, &w.toolProgress, true)
			}
			w.toolCheck = checkPage{}
			w.toolProgress = checkProgress{}
			w.toolStopped = false
			if p.keep {
				w.ui.display(w.current)
			}
		}
		w.restoreAt = p.restoreAt
		if p.installing {
			w.finish()
			return true
		}
		lineCheck := w.checkingLines
		w.checkingLines = false
		w.pending = false
		p = w.resolveRoot(p)
		background := w.passive
		w.passive = false
		if !w.closing {
			if p.alert && !w.focused {
				if n, ok := w.ui.(interface{ alertNotice(silent bool) }); ok {
					w.alertID = p.alertID
					n.alertNotice(!p.sound)
				}
			} else if p.sound && w.focused {
				if n, ok := w.ui.(interface{ playNotice() }); ok {
					n.playNotice()
				}
			}
		}
		// One-shot effects never travel with a cached page.
		p.alert, p.sound, p.alertID = false, false, 0
		if !lineCheck {
			w.ui.running(false)
		}
		q := w.queued
		w.queued = nil
		if p.keep {
			if p.slide != nil {
				w.updateSlide(p.slide)
			}
			// Update navigation in place, including during chat receipts. Do not
			// rebuild the document or replace a partially filled form.
			if len(w.current.tabs) > 0 && w.current.badges != p.badges {
				w.current.badges = p.badges
				w.ui.display(page{keep: true, badges: p.badges, notice: w.current.notice})
			}
			if p.delays != nil && w.current.section == "lines" {
				w.current.measuring = p.measuring
				for i, row := range w.current.rows {
					if label, ok := p.delays[row.id]; ok {
						w.current.rows[i].detail = label
					} else if row.id == "latency" {
						w.current.rows[i].text = retryText(p.measuring)
					}
				}
				w.ui.display(p)
			}
			if p.notice != "" {
				w.current.notice = p.notice
				w.current.err = p.err
				w.ui.display(p)
			}
			if q != nil {
				w.send(q.action, q.fields)
			}
		} else if !w.closing {
			// A background refresh can finish while a click is in flight.
			// Replay only a matching composer action on the same live round.
			sameChat := p.relabel && p.chat.Thread != "" && p.chat.Thread == w.current.chat.Thread && p.chatRound == w.current.chatRound
			previous := w.current
			if !background || !w.refreshList(p) {
				w.show(p)
			}
			// Keep a navigation click made during a refresh. Do not replay
			// order actions or fields against a newly rendered page.
			if q != nil {
				if tab, ok := strings.CutPrefix(q.action, "@tab:"); ok && p.hasTab(tab) {
					w.send(q.action, nil)
				}
				if sameChat && (q.action == "send" || q.action == "chat-human") {
					for _, row := range p.rows {
						if row.id == q.action {
							w.send(q.action, q.fields)
							break
						}
					}
				}
				if p.tracking && q.action == "cancel-file" {
					w.send(q.action, nil)
				}
				if lineCheck && p.section == "lines" {
					for _, row := range p.rows {
						if q.action == row.id && row.kind == "button" {
							w.send(q.action, nil)
							break
						}
					}
				}
				if !w.pending && previous.section == p.section && previous.hasToolbarEntry(q.action) && p.hasToolbarEntry(q.action) {
					w.send(q.action, nil)
				}
				for _, tab := range p.tabs {
					if !w.pending && q.action == tab.id && tab.id != p.section {
						w.send(tab.id, nil)
						break
					}
				}
			}
		}
		interval := 15 * time.Second
		if w.current.section == "qr" || w.current.section == "support" {
			interval = 3 * time.Second
		}
		if w.current.tracking {
			interval = time.Second
		}
		if !lineCheck && !(p.keep && p.slide != nil) {
			w.next = time.Now().Add(interval)
		}
	default:
	}
	if w.closing {
		return true
	}
	if w.pendingRows != nil && (!w.pending || w.passive) && !time.Now().Before(w.scrollUntil) {
		w.displayRows()
	}
	if !w.syncHint.IsZero() && w.current.chatPreview && time.Now().After(w.syncHint) {
		w.syncHint = time.Time{}
		w.ui.display(page{keep: true, badges: w.current.badges, notice: tr("正在同步消息…")})
	}
	if w.checkingTool {
		w.showProgress()
	}
	if !w.pending {
		if !w.restoreAt.IsZero() && time.Now().After(w.restoreAt) {
			w.restoreAt = time.Time{}
			w.send("@restore", nil)
			return true
		}
		if w.focused && !w.tabCheck.IsZero() && !time.Now().Before(w.tabCheck) {
			w.tabCheck = time.Time{}
			if w.current.roots != nil && !time.Now().Before(w.current.roots.refreshAt) {
				w.send("@tabRefresh", nil)
				return true
			}
		}
		if w.chatPresence(time.Now()) {
			return true
		}
		if e := labDrive(w); e != nil {
			w.failure = e
			w.finish()
			return true
		}
		if !w.pending && ((w.focused && w.chatDirty.Swap(false)) || (!w.next.IsZero() && time.Now().After(w.next))) {
			var visible map[string]string
			if w.focused && (w.current.section == "home" || w.current.section == "store") {
				if w.current.section == "home" {
					visible = map[string]string{"banner": "@home"}
				}
				for _, r := range w.current.rows {
					if id, ok := strings.CutPrefix(r.id, "noticeArticle:"); ok {
						visible = map[string]string{"banner": id}
						break
					}
				}
			}
			if !w.focused && !w.away.IsZero() && time.Since(w.away) > 5*time.Minute {
				visible = map[string]string{"idle": "true"}
			}
			if w.focused && w.current.section == "toolLog" {
				visible = map[string]string{"logMode": "toolLog"}
				for _, r := range w.current.rows {
					if r.id == "logSearch" {
						visible["logSearch"] = r.detail
					}
					if r.id == "tool:errors" && r.text == tr("刷新") {
						visible["logMode"] = "errors"
					}
					if r.id == "copy:report" {
						visible["logSnapshot"] = r.detail
					}
				}
			}
			if w.readingHistory() {
				if visible == nil {
					visible = map[string]string{}
				}
				visible["history"] = "true"
			}
			w.send("@tick", visible)
		} else if !w.pending && w.focused && (w.resume || time.Now().After(w.nextLines)) {
			w.send("@networkSync", map[string]string{"force": strconv.FormatBool(w.resume)})
			w.resume = false
			w.nextLines = time.Now().Add(30 * time.Second)
		} else if !w.pending && w.current.measuring && time.Now().After(w.nextLatency) {
			w.nextLatency = time.Now().Add(250 * time.Millisecond)
			w.send("@latency", nil)
		} else if !w.pending && w.focused && w.current.slide != nil {
			w.advanceSlide(time.Now())
		}
	}
	return true
}
func message(e error) string {
	labels := map[string]string{
		"invalid_promo_code": tr("优惠码无效"), "coupon_unavailable": tr("优惠券已领完、暂停或过期"), "coupon_limit": tr("已达到领取上限"),
		"gift_pending_order": tr("请先完成或取消待支付订单"), "gift_requires_plan": tr("需要有效套餐"), "gift_redeemed": tr("你已兑换过此卡"), "gift_already_scheduled": tr("已有预约套餐"),
		"withdrawal_minimum": tr("未达到最低提现金额"), "transfer_disabled": tr("当前不可划转佣金"), "withdrawal_disabled": tr("当前不可提现"),
		"no_authorized_line": tr("当前套餐尚未分配线路，请刷新或联系在线客服。"),
		"no_plan":            tr("尚未开通套餐"), "expired": tr("套餐已到期"), "quota_exhausted": tr("本周期流量已用完"),
		"temporarily_unavailable": tr("线路暂时不可用，请稍后刷新。"),
		"manual_only":             tr("当前节点仅支持手动选择，请指定一个节点。"),
		"group_empty":             tr("该分组暂无可用线路"), "group_unreachable": tr("组内线路连接失败，未切换到其他地区。"),
		"remove_devices_first": tr("请先移除超出名额的设备。"),
		"unavailable":          tr("暂时不可用"),
		"update_key":           tr("此版本需要更新的安装程序，请从官网下载。"), "update_updater": tr("此版本需要更新的安装程序，请从官网下载。"),
		"update_untrusted": tr("无法验证安装包签名，请联系管理员。"), "update_system": tr("当前系统版本过低"),
		"update_permission": tr("安装目录不可写，请确认权限或手动安装。"),
		"update_storage":    tr("无法保存安装包，请检查可用空间。"),
		"update_manual":     tr("此安装方式需要使用系统安装程序。"),
		"update_busy":       tr("更新程序正在运行。"),
		"update_launch":     tr("更新程序启动失败，原版本仍可使用。"),
		"update_changed":    tr("更新信息已变更，请重新检查。"),
		"configuration":     tr("暂时无法取得可信的配置，请检查网络或系统时间。"),
		"config_rollback":   tr("已拒绝较旧的配置。"), "config_invalid": tr("配置未通过验签。"), "config_conflict": tr("配置版本冲突，保留上次可信记录。"), "config_expired": tr("配置已过期，请联网刷新。"),
		"config_unavailable": tr("配置来源暂不可用，请稍后重试。"),
		"storage":            tr("无法访问系统凭据存储，请检查密钥环或系统权限。"), "unauthorized": tr("账号信息有误或会话已过期，请重新登录。"),
		"adapter_unavailable": tr("无法打开虚拟网卡。请检查安装与授权，或切回代理模式。"),
		"proxy_conflict":      tr("无法启用系统代理。请检查已有代理设置和系统权限后重试。"),
		"invalid_input":       tr("请检查输入内容。"), "pending": tr("请在手机上确认登录。"),
		"device_limit": tr("已达到设备上限，请先移除闲置设备。"), "no_line": tr("线路暂时不可用，请稍后刷新。"),
		"qr_expired": tr("二维码已过期，请重新生成。"), "reconfirm": tr("价格已变化，请重新选择购买周期。"),
		"credit_unverified": tr("原套餐记录不完整，请先联系客服核对折抵。"),
		"change_disabled":   tr("当前套餐不支持此变更。"), "downgrade_disabled": tr("当前套餐不支持降级，请在到期后购买。"),
		"coupon_ineligible": tr("优惠券不适用于当前订单。"), "update_required": tr("请更新应用后继续。"),
		"email_alias_blocked":     tr("请使用不含加号或英文句点的邮箱前缀"),
		"email_domain_blocked":    tr("该邮箱后缀暂不支持注册"),
		"payment_method_required": tr("选择支付方式"),
		"invalid_code":            tr("验证码无效或已过期"), "mail_disabled": tr("邮件验证暂未开放，请联系客服"),
		"wrong_password": tr("当前密码不正确"), "unsettled": tr("请先结清余额、佣金和待处理的订单或提现。"), "retry_later": tr("操作频繁，请稍后再试"),
		"timeout": tr("请求超时，请稍后重试。"), "image_size": tr("请选择不超过 512 KB 的 PNG 或 JPEG。"),
	}
	if v := labels[e.Error()]; v != "" {
		return v
	}
	return tr("暂时无法完成，请稍后重试。")
}
func money(n int64) string {
	if n < 0 {
		return "−" + money(-n)
	}
	return fmt.Sprintf("¥%d.%02d", n/100, n%100)
}
func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", max(0, n))
	}
}
func date(n int64) string {
	if n <= 0 {
		return tr("暂无")
	}
	return time.Unix(n, 0).Format("2006/01/02")
}
func cycle(n int) string {
	switch n {
	case 0:
		return tr("重置流量")
	case 1:
		return tr("月付")
	case 3:
		return tr("季付")
	case 6:
		return tr("半年付")
	case 12:
		return tr("年付")
	}
	return fmt.Sprintf(tr("%d 个月"), n)
}

var amount = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,2})?$`)

func cents(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if !amount.MatchString(raw) {
		return 0
	}
	a, b, _ := strings.Cut(raw, ".")
	n, _ := strconv.ParseInt(a+(b + "00")[:2], 10, 64)
	return n
}
func nonce() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func yn(condition bool, t, f string) string {
	if condition {
		return t
	}
	return f
}
func validHTTPSLink(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Scheme != "https" || u.Hostname() == "" || strings.ContainsAny(raw, "\r\n\t ") {
		return false
	}
	return true
}
func site(raw string) error {
	if !validHTTPSLink(raw) {
		return errors.New("invalid_input")
	}
	return openLink(raw)
}
func (p page) tab() string {
	switch p.section {
	case "noticeArticle":
		if p.shortcut.id == "store" {
			return "store"
		}
		return "home"
	case "support", "chat-image", "lines", "inbox", "notice", "noticeAnnouncements", "news":
		return "home"
	case "store", "home", "invite":
		return p.section
	case "recipients", "records", "withdraw", "transfer", "validity", "inviteQR", "rewards", "commission", "withdrawals":
		return "invite"
	case "checkout":
		switch p.shortcut.id {
		case "deposit", "wallet", "profile":
			return "profile"
		case "home":
			return "home"
		default:
			return "store"
		}
	case "coupons":
		return "store"
	default:
		return "profile"
	}
}

func (a *app) frame(title string) page {
	p := page{title: title, section: yn(a.page == "tools", "profile", a.page), badges: a.badgeCounts()}
	if a.status.Logged {
		for _, r := range [][2]string{{"home", tr(fcHome)}, {"store", tr(fcStore)}, {"invite", tr(fcInvite)}, {"profile", tr(fcAccount)}} {
			if r[0] == "store" && a.status.Remote.HideStore || r[0] == "invite" && a.status.Remote.HideInvite {
				continue
			}
			p.tabs = append(p.tabs, item{kind: "nav", text: r[1], id: r[0]})
		}

	}
	return p
}
func (a *app) config(p *page) {
	u := a.status.Remote
	if u.Version != "" {
		p.note(strings.ReplaceAll(tr("当前版本：V{0}"), "{0}", u.Version))
	}
	if u.Update != nil {
		p.button(tr("发现新版本  ")+u.Update.Version, "update")
	}
	p.menu(tr("检查更新"), "", "check")
	p.menu(tr("更新设置"), "", "update-settings")
	if a.status.Logged {
		p.menu(tr("隐私政策"), "", "privacy")
		p.menu(tr("服务条款"), "", "terms")
	}
}
func (a *app) login(register bool) page {
	if !a.status.Logged {
		a.clearChat()
	}
	a.page = yn(register, "register", "login")
	p := a.frame(yn(register, tr("创建账户"), tr("登录快猫")))
	if !register && a.status.Remote.Features.Support {
		p.support = item{kind: "button", text: tr(fcSupport), id: "support", toolbar: true}
	}
	if !register {
		if len(a.status.Remote.Sites) > 0 {
			p.add("button", tr("官网"), "site", "pair-left")
			p.add("button", tr("语言"), "language", "pair-right")
		} else {
			p.button(tr("语言"), "language")
		}
	}
	p.rows = append(p.rows, item{kind: "image", image: brand.Logo, detail: "brand"})
	if a.lab {
		p.note(tr("本地演练 · 仅使用隔离数据"))
	}
	if !register && !a.lab {
		p.loginEmail, p.loginPassword = a.saved.LoginEmail, a.saved.LoginPassword
	}
	fields := len(p.rows)
	p.field(tr("邮箱"), "email")
	p.add("password", yn(register, tr("密码，至少 10 个字符"), tr("密码")), "password", "")
	if !register && !a.lab {
		p.add("checkbox", tr("记住账号和密码"), "remember", yn(p.loginPassword != "", "on", ""))
	}
	if register {
		p.field(yn(a.status.Remote.InviteRequired, tr("邀请码"), tr("邀请码（选填）")), "invite")
		if a.status.Remote.VerifyEmail {
			p.field(tr("六位验证码"), "code")
			p.button(tr("发送验证码"), "signup-code")
		}
	}
	p.add("checkbox", tr("我已阅读并同意")+" "+tr("隐私政策")+" "+tr("和")+" "+tr("服务条款"), "agree", "")
	p.add("button", tr("隐私政策"), "privacy", "pair-left")
	p.add("button", tr("服务条款"), "terms", "pair-right")
	p.groupServiceRows(fields)
	if register {
		p.primary(tr("注册并登录"), "signup")
		p.button(tr("已有账号"), "login")
	} else {
		p.primary(tr("登录"), "signin")
		if a.legacyFile() != "" {
			p.button(tr("使用本机旧版账号登录"), "legacy-signin")
		}
		p.button(tr("扫码登录"), "qr")
		if a.status.Remote.Features.Registration {
			p.add("button", tr("注册账号"), "register", "pair-left")
			p.add("button", tr("忘记密码"), "recover", "pair-right")
		} else {
			p.button(tr("忘记密码"), "recover")
		}
		links := len(p.rows)
		a.config(&p)
		p.groupServiceRows(links)
	}
	return p
}
func (a *app) home() (page, error) {
	p := a.frame(tr("快猫"))
	p.root = true
	if !a.homeNews(&p) {
		a.planCard(&p, false)
	}
	// A short announcement and a short plan have the same minimum footprint.
	// Keep individual controls in the original tab order.
	for i := range p.rows {
		p.rows[i].homeCard = true
	}
	s := a.status
	if a.lab {
		p.note(tr("本地演练 · 不修改系统网络设置"))
	}
	if s.Warning {
		p.note(tr("系统代理设置已变化，请检查设置。"))
	}
	if !a.restoreAt.IsZero() {
		p.heading(tr("正在恢复连接"))
		p.button(tr("取消恢复"), "cancel-restore")
	} else if s.Connected {
		p.primary(tr("断开连接"), "disconnect")
		if a.connectedAt.IsZero() {
			a.connectedAt = time.Now()
		}
		if !s.Recovering {
			p.rows[len(p.rows)-1].started = a.connectedAt
			p.add("heading", tr(fcConnected), "", "connection-online")
		} else {
			p.add("heading", tr("正在恢复连接"), "", "connection-status")
		}

	} else {
		a.connectedAt = time.Time{}
		p.primary(tr("点击连接"), "connect")
		p.add("heading", tr(fcOffline), "", "connection-status")
	}
	global := s.RouteMode == "global"
	p.add(yn(global, "button", "primary"), tr("智能分流"), "routing-mode:rule", "pair-left")
	p.add(yn(global, "primary", "button"), tr("全局代理"), "routing-mode:global", "pair-right")
	route := a.choiceName()
	if s.Connected && !s.Recovering && s.Name != "" {
		route = s.Name
	}
	if !a.lab && !s.Connected && len(a.overview.Network.Lines) == 0 {
		route = tr("暂无可用节点")
	}
	p.menu(tr("节点选择"), route, "lines")
	p.rows[len(p.rows)-1].detail = a.homeDelay()
	p.more = a.homeOptions()
	if code := a.overview.Network.Unavailable; code != "" {
		p.note(message(errors.New(code)))
		if code == "no_authorized_line" && a.status.Remote.Features.Support {
			p.button(tr(fcSupport), "support")
		}
	} else if a.group != "" && client.SelectionError(a.overview.Network, "", a.group) != nil {
		p.note(a.groupProblem())
		if !s.Connected && !client.RouteDirectory(a.overview.Network).ManualOnly {
			p.button(tr(fcAuto), "global")
		}
	} else if a.group == "" && a.selected == "" && client.RouteDirectory(a.overview.Network).ManualOnly {
		p.note(tr("当前节点仅支持手动选择，请指定一个节点。"))
	}
	a.highlight(&p)
	a.noticesButton(&p)
	return p, nil
}

// Actions from a previous view can only carry over if the same destination
// is still exposed as a toolbar shortcut, never a form button or back action.
func (p *page) hasToolbarEntry(id string) bool {
	return id != "" && (p.shortcut.id == id && p.shortcut.toolbar && p.shortcut.detail != "back" ||
		p.support.id == id && p.support.toolbar && p.support.detail != "back")
}

func shortcut(id, label string) item {
	return item{kind: "button", id: id, text: label, toolbar: true}
}
func (r item) powerButton() bool {
	return r.kind == "primary" && (r.id == "connect" || r.id == "disconnect")
}

func homeConnectCaption() string {
	if useEnglish.Load() {
		return tr("连接")
	}
	return tr("点击连接")
}

// The native button keeps its action name for accessibility. Only the
// caption below the power symbol changes each second.
func (r item) powerCaption(now time.Time) string {
	if r.id == "connect" {
		return homeConnectCaption()
	}
	if r.started.IsZero() {
		return ""
	}
	n := max(0, int(now.Sub(r.started).Seconds()))
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}
