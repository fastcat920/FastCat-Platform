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
	PlanText map[string][]plantext.Run `json:"planText"`
	Network  api.Network
}
type event struct {
	action string
	fields map[string]string
}
type item struct {
	runs                   []plantext.Run
	started                time.Time
	kind, text, id, detail string
	image                  []byte
}
type page struct {
	badges                 badgeCounts
	theme                  string
	shortcut               item
	restoreAt              time.Time
	installing             bool
	chat                   api.ChatRead
	chatRound, alertID     int64
	alert                  bool
	relabel                bool
	tracking               bool
	title, section, notice string
	tabs, rows             []item
	err                    bool
	keep                   bool
	measuring              bool
	delays                 map[string]string
	focus                  string
}

func (p *page) add(kind, text, id, detail string) {
	p.rows = append(p.rows, item{kind: kind, text: text, id: id, detail: detail})
}
func (p *page) heading(s string)      { p.add("heading", s, "", "") }
func (p *page) label(s string)        { p.add("label", s, "", "") }
func (p *page) note(s string)         { p.add("note", s, "", "") }
func (p *page) button(s, act string)  { p.add("button", s, act, "") }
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
type window struct {
	tool                           atomic.Pointer[terminal.Engine]
	checkingTool                   bool
	toolLabel                      string
	invalidateInstall              func()
	restoreAt                      time.Time
	ui                             ui
	current                        page
	pending                        bool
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
		for e := range w.in {
			if e.action == "@quit" {
				if e.fields["thread"] != "" {
					_ = a.call("supportPresence", map[string]any{"thread": e.fields["thread"], "visible": false}, nil)
				}
				return
			}
			w.tool.Store(a.core)
			p, err := a.handle(e)
			w.tool.Store(nil)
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
			p.badges = a.badgeCounts()
			p.theme = a.theme
			p.restoreAt = a.restoreAt
			w.out <- p
			wake()
		}
	}()
	w.show(page{title: "FastCat", notice: tr("正在读取服务配置…")})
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
		if core := w.tool.Load(); core != nil && w.checkingTool {
			core.Invoke("stopTool", "")
		}
		return
	}
	if id == "tool:reportChat" {
		fields = nil
		for _, row := range w.current.rows {
			if row.id == "copy:report" && strings.HasPrefix(row.detail, "FastCat · ") {
				fields = map[string]string{"draft": row.detail}
				break
			}
		}
		if fields == nil {
			return
		}
	}
	if strings.HasPrefix(id, "copy:") {
		copied := false
		if clipboard, ok := w.ui.(interface{ copyText(string) bool }); ok {
			for _, r := range w.current.rows {
				if r.id == id && r.detail != "" {
					copied = clipboard.copyText(r.detail)
					break
				}
			}
		}
		w.ui.display(page{keep: true, badges: w.current.badges, notice: yn(copied, tr("已复制"), tr("复制失败"))})
		return
	}
	switch id {
	case "cancel-file", "return", "update-later", "update-ignore", "check", "logout", "disconnect":
		if w.invalidateInstall != nil {
			w.invalidateInstall()
		}
	}
	ev := event{id, fields}
	if w.pending {
		if id != "@tick" && w.queued == nil {
			w.queued = &ev
		}
		return
	}
	w.pending = true
	w.checkingLines = id == "@presence" || id == "@networkSync" || id == "@latency" || id == "latency"
	w.checkingTool = id == "tool:network" || id == "tool:runNetwork" || id == "tool:speed" || strings.HasPrefix(id, "tool:probe")
	if w.checkingTool {
		w.toolLabel = ""
		w.showProgress()
	} else if id != "@tick" && !w.checkingLines {
		w.ui.running(true)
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
	label := tr("检测中")
	var v struct {
		Stage       string
		Done, Total int
		Items       []client.Result
	}
	if core := w.tool.Load(); core != nil {
		if json.Unmarshal([]byte(core.Invoke("toolProgress", "")), &v) == nil && v.Total > 0 {
			if v.Stage == "download" {
				label = "KiB"
			}
			label += fmt.Sprintf(" %d/%d", v.Done, v.Total)
		}
	}
	if label == w.toolLabel {
		return
	}
	w.toolLabel = label
	p := page{title: label, theme: w.current.theme}
	p.button(tr("停止"), "tool:stop")
	for _, r := range v.Items {
		diagnosticRow(&p, r, strings.HasPrefix(r.Stage, "media-") || r.Stage == "destination")
	}
	w.ui.display(p)
}
func (w *window) show(p page) {
	if p.section == "support" && w.current.section != "support" {
		// Never copy inputs (e.g. a file path) from an unrelated page.
		p.relabel = false
	}
	if len(p.tabs) == 0 {
		w.alertID = 0
	}
	w.current = p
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
	if !w.focused || w.readingHistory() {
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
func (w *window) finish() {
	if w.closing {
		return
	}
	if w.invalidateInstall != nil {
		w.invalidateInstall()
	}
	w.closing = true
	w.in <- event{action: "@quit", fields: map[string]string{"thread": w.viewing}}
}
func (w *window) tick() bool {
	select {
	case <-w.ended:
		return false
	case p := <-w.out:
		if w.checkingTool {
			w.checkingTool = false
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
		if p.alert && !w.focused && !w.closing {
			if n, ok := w.ui.(interface{ alertNotice() }); ok {
				w.alertID = p.alertID
				n.alertNotice()
			}
		}
		if !lineCheck {
			w.ui.running(false)
		}
		q := w.queued
		w.queued = nil
		if p.keep {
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
			w.show(p)
			// Keep a navigation click made during a refresh. Do not replay
			// order actions or fields against a newly rendered page.
			if q != nil {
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
		if !lineCheck {
			w.next = time.Now().Add(interval)
		}
	default:
	}
	if w.closing {
		return true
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
		if w.chatPresence(time.Now()) {
			return true
		}
		if e := labDrive(w); e != nil {
			w.failure = e
			w.finish()
			return true
		}
		if !w.next.IsZero() && time.Now().After(w.next) && !w.pending {
			var visible map[string]string
			if w.focused && (w.current.section == "home" || w.current.section == "store") {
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
		"proxy_conflict":      tr("保留了已有系统代理设置。可切换到手动模式。"),
		"invalid_input":       tr("请检查输入内容。"), "pending": tr("请在手机上确认登录。"),
		"device_limit": tr("已达到设备上限，请先移除闲置设备。"), "no_line": tr("线路暂时不可用，请稍后刷新。"),
		"qr_expired": tr("二维码已过期，请重新生成。"), "reconfirm": tr("价格已变化，请重新选择购买周期。"),
		"credit_unverified": tr("原套餐记录不完整，请先联系客服核对折抵。"),
		"change_disabled":   tr("当前套餐不支持此变更。"), "downgrade_disabled": tr("当前套餐不支持降级，请在到期后购买。"),
		"coupon_ineligible": tr("优惠券不适用于当前订单。"), "update_required": tr("请更新应用后继续。"),
		"invalid_code": tr("验证码无效或已过期"), "mail_disabled": tr("邮件验证暂未开放，请联系客服"),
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
func size(n int64) string { return fmt.Sprintf("%.2f GB", float64(n)/(1<<30)) }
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
func site(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Scheme != "https" || u.Hostname() == "" || strings.ContainsAny(raw, "\r\n\t ") {
		return errors.New("invalid_input")
	}
	return openLink(raw)
}
func (p page) tab() string {
	switch p.section {
	case "lines", "inbox", "notice", "noticeAnnouncements", "noticeArticle", "news":
		return "home"
	case "store", "home", "invite":
		return p.section
	case "recipients", "records", "withdraw", "transfer":
		return "invite"
	case "checkout", "coupons":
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
	if !a.status.Logged {
		p.button(yn(useEnglish.Load(), "简体中文", "English"), yn(useEnglish.Load(), "set-language:zh", "set-language:en"))
		if a.locale != "system" && a.locale != "" {
			p.button(tr("跟随系统"), "set-language:system")
		}
	} else {
		if a.page != "tools" {
			p.button(tr("语言")+" · "+map[string]string{"zh": "简体中文", "en": "English", "system": tr("跟随系统"), "": tr("跟随系统")}[a.locale], "language")
		}
	}
	p.note(fmt.Sprintf(tr("FastCat %s (%d)    ·    配置 %d"), u.Version, u.Build, u.Revision))
	if u.Update != nil {
		p.button(tr("发现新版本  ")+u.Update.Version, "update")
	}
	p.button(tr("检查更新"), "check")
	p.button(tr("更新设置"), "update-settings")
	p.button(tr("官网"), "site")
	p.button(tr("隐私政策"), "privacy")
	p.button(tr("服务条款"), "terms")
}
func (a *app) login(register bool) page {
	a.page = yn(register, "register", "login")
	p := a.frame(yn(register, tr("创建账户"), tr("登录 FastCat")))
	p.rows = append(p.rows, item{kind: "image", image: brand.Logo, detail: "brand"})
	if a.lab {
		p.note(tr("本地演练 · 仅使用隔离数据"))
	}
	p.field(tr("邮箱"), "email")
	p.add("password", tr("密码，至少 10 个字符"), "password", "")
	if register {
		p.field(yn(a.status.Remote.InviteRequired, tr("邀请码"), tr("邀请码（选填）")), "invite")
		if a.status.Remote.VerifyEmail {
			p.field(tr("六位验证码"), "code")
			p.button(tr("发送验证码"), "signup-code")
		}
		p.primary(tr("注册并登录"), "signup")
		p.button(tr("已有账号"), "login")
	} else {
		p.primary(tr("登录"), "signin")
		p.button(tr("扫码登录"), "qr")
		if a.status.Remote.Features.Registration {
			p.button(tr("注册账号"), "register")
		}
		p.button(tr("忘记密码"), "recover")
		p.heading(tr("帮助与设置"))
		a.config(&p)
	}
	return p
}
func (a *app) home() (page, error) {
	p := a.frame(tr(fcHome))
	a.announcementBanner(&p)
	a.planCard(&p, false)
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
		p.heading(yn(s.Recovering, tr("正在恢复连接"), tr(fcConnected)))
		if a.adapter {
			p.note(yn(a.fullTunnel, tr("系统隧道 (TUN)"), tr("虚拟网卡 · 指定网段")))
		} else {
			p.note(tr("本地 HTTP 代理    ") + s.Proxy)
		}
		p.primary(tr("断开连接"), "disconnect")
		if a.connectedAt.IsZero() {
			a.connectedAt = time.Now()
		}
		if !s.Recovering {
			p.rows[len(p.rows)-1].started = a.connectedAt
		}
	} else {
		a.connectedAt = time.Time{}
		p.heading(tr(fcOffline))
		p.primary(tr("点击连接"), "connect")
	}
	global := s.RouteMode == "global"
	p.add(yn(global, "button", "primary"), tr("规则模式"), "routing-mode:rule", "pair-left")
	p.add(yn(global, "primary", "button"), tr("全局模式"), "routing-mode:global", "pair-right")
	route := a.choiceName()
	if s.Connected && s.Name != "" {
		route = s.Name
	}
	p.button(tr(fcRoutes)+"    "+route, "lines")
	if !s.Connected && !a.lab {
		p.button(tr("系统隧道 (TUN)")+"    "+yn(a.fullTunnel, tr("已开启"), tr("已关闭")), "full-tunnel")
		if !a.fullTunnel {
			p.button(tr("虚拟网卡 · 指定网段")+"    "+yn(a.adapter, tr("已开启"), tr("已关闭")), "adapter")
		}
		if a.fullTunnel {
			p.note(tr("接管系统流量，连接失败时不切换到代理。"))
		} else if a.adapter {
			p.note(tr("仅处理已配置的网段。系统默认路由不变。"))
		} else {
			p.button(tr("自动设置系统代理    ")+yn(a.system, tr("已开启"), tr("已关闭")), "system")
		}
	}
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
	p.button(tr("刷新账户"), "home")
	return p, nil
}

func (r item) topAction() bool { return r.id == "support" || r.id == "coupons" || r.id == "inbox" }
func (r item) powerButton() bool {
	return r.kind == "primary" && (r.id == "connect" || r.id == "disconnect")
}

// The native button keeps its action name for accessibility. Only the
// caption below the power symbol changes each second.
func (r item) powerCaption(now time.Time) string {
	if r.id == "connect" {
		return r.text
	}
	if r.started.IsZero() {
		return ""
	}
	n := max(0, int(now.Sub(r.started).Seconds()))
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}
