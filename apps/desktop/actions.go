package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/staging"
	"path/filepath"
)

func (a *app) statusOnly() error { return a.call("status", nil, &a.status) }
func (a *app) open(name string) (page, error) {
	if name == "recover" && !a.status.Logged {
		return a.identityForm(name), nil
	}
	if name == "login" || name == "register" {
		return a.login(name == "register"), nil
	}
	if !a.status.Logged {
		return a.login(false), nil
	}
	switch name {
	case "lines":
		// Use the signed-in display list immediately. Measurement will fetch
		// the current device network without blocking row selection.
		if len(a.overview.Network.Lines) > 0 {
			break
		}
		fallthrough
	case "home", "store", "invite", "profile", "news", "coupons", "devices", "identity", "wallet":
		if e := a.refresh(); e != nil {
			if a.saved.Session == "" {
				return page{}, e
			}
			p := a.frame(tr("暂时无法读取账户"))
			p.err = true
			p.notice = message(e)
			p.button(tr("重试"), "home")
			p.button(tr("退出登录"), "logout")
			return p, nil
		}
	}
	if name == "store" && a.status.Remote.HideStore || name == "invite" && a.status.Remote.HideInvite {
		name = "home"
	}
	a.page = name
	switch name {
	case "home":
		return a.home()
	case "store":
		return a.store(), nil
	case "identity":
		return a.identity(), nil
	case "wallet":
		p := a.frame(tr("钱包余额"))
		p.heading(money(a.overview.Wallet.Balance))
		p.button(tr("充值"), "deposit")
		p.button(tr("兑换礼品卡"), "redeem")
		p.button(tr("礼品卡记录"), "giftHistory")
		p.button(tr("收支明细"), "history")
		p.button(tr("返回"), "profile")
		return p, nil
	case "validity":
		p := a.frame(tr("有效邀请"))
		p.label(tr("受邀人首次完成金额大于零的套餐订单后计为有效，每人只计一次。实际返佣请查看佣金明细。"))
		p.button(tr("返回"), "invite")
		return p, nil
	case "invite":
		return a.invites(), nil
	case "profile":
		return a.profile(), nil
	case "lines":
		a.expanded = nil
		return a.measureRoutes("lines")
	case "devices":
		return a.devices(), nil
	case "coupons":
		return a.coupons(), nil
	case "emailChange", "avatar", "closeAccount":
		return a.identityForm(name), nil
	case "news":
		return a.memberNews(), nil
	case "inviteQR":
		p := a.frame(tr("邀请二维码"))
		if url := a.overview.InviteURL; url != "" && a.overview.Wallet.Code != "" && !a.overview.Wallet.Disabled {
			p.qr(url)
		}
		p.button(tr("返回"), "invite")
		return p, nil
	case "giftHistory":
		return a.giftHistory()
	case "rewards":
		return a.rewardList()
	case "password", "deposit", "withdraw", "transfer", "redeem":
		return a.form(name), nil
	case "support":
		return a.chat(0)
	case "withdrawals", "orders", "history", "commission", "content":
		return a.records(name)
	}
	return page{}, errors.New("invalid_input")
}
func (a *app) updatePage() page {
	u := a.status.Remote.Update
	if u == nil {
		a.accepted = nil
		a.tracking = false
		p := page{title: tr("更新信息已变更，请重新检查。")}
		p.primary(tr("重新检查"), "check")
		p.button(tr("返回"), "return")
		return p
	}
	a.warned = u.Build
	a.warnedAt = time.Now()
	a.page = "update"
	p := page{title: tr("发现新版本 ") + u.Version, section: "update"}
	if u.Desktop != nil && u.Desktop.Title != "" {
		p.heading(u.Desktop.Title)
	}
	if u.Required {
		p.note(tr("需要更新才能继续"))
	} else if u.Desktop != nil && u.Desktop.Mode == "recommended" {
		p.note(tr("推荐更新"))
	}
	p.label(u.Notes)
	p.note(fmt.Sprintf("%s    %.1f MB", tr("更新包大小"), float64(u.Artifact.Size)/(1<<20)))
	p.note(fmt.Sprintf(tr("构建 %d    ·    %s"), u.Build, u.Artifact.Format))
	var transfer staging.Progress
	if u.Installation != "" && u.Installation != "verified" {
		p.note(message(errors.New("update_" + u.Installation)))
		if u.Installation == "system" && u.Proof != nil {
			p.note(u.Proof.MinimumOS)
		}
		p.button(tr("官网"), "site")
	} else {
		if a.core != nil {
			if e := a.transferAction("updateState", &transfer); e != nil {
				p.note(tr("更新信息已变更，请重新检查。"))
			}
		}
		a.drawProgress(&p, transfer)
	}
	p.button(tr("重新检查"), "check")
	if !u.Required {
		if a.tracking {
			p.button(tr("在后台继续"), "return")
		}
		p.button(tr("稍后更新"), "update-later")
		if u.Desktop == nil || u.Desktop.Ignore {
			p.button(tr("忽略此版本"), "update-ignore")
		}
	} else {
		if a.status.Connected {
			p.button(tr("断开连接"), "disconnect")
		}
		if a.status.Logged {
			p.button(tr("退出登录"), "logout")
		}
	}
	return p
}
func (a *app) start() (page, error) {
	if e := a.setup(); e != nil {
		return page{}, e
	}
	if e := a.beginResume(); e != nil {
		return page{}, e
	}
	if a.promptUpdate(time.Now()) {
		return a.updatePage(), nil
	}
	if a.status.Logged && a.status.Remote.Source == "cache" {
		var next public
		if e := a.call("foreground", nil, &next); e != nil {
			return page{}, e
		}
		a.status.Remote = next
		if a.promptUpdate(time.Now()) {
			return a.updatePage(), nil
		}
	}
	if a.status.Logged && !a.lab && a.restoreAt.IsZero() && !a.status.Connected && a.receipt == nil {
		if e := a.call("tools", nil, &a.tools); e == nil && a.tools.Auto {
			return a.handle(event{action: "connect"})
		}
	}
	return a.open(a.page)
}
func (a *app) tick() (page, error) {
	unchanged := page{keep: true}
	if a.core == nil {
		return unchanged, nil
	}
	now := time.Now()
	// Only the shared loader schedules network requests. A heartbeat can also
	// observe a revision just fetched during an ordinary business request.
	{
		var next public
		if e := a.call("updatePulse", nil, &next); e == nil {
			changed := next.Features != a.status.Remote.Features || next.HideStore != a.status.Remote.HideStore || next.HideInvite != a.status.Remote.HideInvite || next.Revision != a.status.Remote.Revision || next.UpdateRevision != a.status.Remote.UpdateRevision
			a.status.Remote = next
			if a.page != "update" && a.promptUpdate(now) {
				return a.updatePage(), nil
			}
			if changed {
				switch a.page {
				case "lines":
					return a.measureRoutes("lines")
				case "profile", "home", "store", "invite":
					return a.open(a.page)
				case "update":
					if next.Update != nil {
						return a.updatePage(), nil
					}
					return a.open(yn(a.status.Logged, "home", "login"))
				case "login":
					return a.open(yn(a.status.Logged, "home", "login"))
				case "support":
					if !next.Features.Support {
						return a.open("home")
					}
				}
			}
		} else if now.Unix() >= a.status.Remote.Expires {
			return page{}, e
		}
	}
	if a.page == "update" && a.status.Remote.Update != nil && (a.tracking || a.acceptsInstall()) {
		if a.status.Connected && !now.Before(a.nextUpdateHealth) {
			a.nextUpdateHealth = now.Add(15 * time.Second)
			var fresh state
			if e := a.call("health", nil, &fresh); e != nil {
				_ = a.statusOnly()
				return page{}, e
			}
			a.status = fresh
			if fresh.Remote.Update == nil {
				a.accepted, a.tracking = nil, false
				return a.open(yn(a.status.Logged, "home", "login"))
			}
		}
		return a.refreshTransfer()
	}
	if !a.status.Logged && a.page == "qr" && a.challenge != "" {
		return a.claim()
	}
	if !a.status.Logged {
		return unchanged, nil
	}
	previous := a.status
	if a.status.Connected {
		var state state
		if e := a.call("health", nil, &state); e != nil {
			return a.connectionFailure(e)
		}
		a.status = state
	}
	if a.status.Remote.Features.Support {
		var thread api.Thread
		if e := a.call("supportStatus", nil, &thread); e != nil {
			if a.saved.Session == "" {
				return a.open("login")
			}
		} else {
			a.unread = thread.Unread
			if a.page == "support" && chatChanged(a.chatSnapshot, thread) {
				if a.before == 0 && !a.viewingHistory {
					return a.chat(0)
				}
				if thread.Unread > 0 {
					unchanged.notice = strings.Replace(tr("{0} 条新消息"), "{0}", strconv.FormatInt(thread.Unread, 10), 1) + " · " + tr("刷新消息")
				}
			}
			if a.page != "support" && a.unread > 0 {
				unchanged.notice = fmt.Sprintf(tr("有 %d 条未读客服消息。"), a.unread)
			}
		}
	}
	// A recovered group can switch lines without changing the network version.
	routeChanged := previous.RouteMode != a.status.RouteMode || previous.Line != a.status.Line || previous.Name != a.status.Name || previous.Connected != a.status.Connected || previous.Recovering != a.status.Recovering
	if a.page == "lines" && routeChanged {
		return a.lines(), nil
	}
	if a.page == "home" && routeChanged {
		fresh, err := a.home()
		fresh.notice = unchanged.notice
		return fresh, err
	}
	return unchanged, nil
}
func (a *app) claim() (page, error) {
	if time.Now().Unix() >= a.qrExpiry {
		a.challenge = ""
		return page{}, errors.New("qr_expired")
	}
	if e := a.call("claim", map[string]string{"id": a.challenge}, &a.status); e != nil {
		if e.Error() == "pending" {
			return page{keep: true, notice: tr("请在手机上确认。")}, nil
		}
		return page{}, e
	}
	a.challenge = ""
	return a.open("home")
}
func (a *app) handle(ev event) (page, error) {
	op, arg, _ := strings.Cut(ev.action, ":")
	if !a.restoreAt.IsZero() {
		switch op {
		case "cancel-restore", "connect", "disconnect", "routing-mode", "full-tunnel", "adapter", "system", "choose", "group", "global", "logout", "install-file":
			a.restoreAt = time.Time{}
			if e := a.call("updateDiscard", nil, nil); e != nil {
				return page{}, e
			}
			if op == "cancel-restore" {
				return a.home()
			}
		}
	}
	if op == "@presence" {
		thread, visible := ev.fields["thread"], ev.fields["visible"] == "true"
		if thread != "" && a.status.Logged && a.chatSnapshot.ID == thread && (!visible || (a.page == "support" && a.before == 0)) {
			if seq, _ := strconv.ParseInt(ev.fields["seq"], 10, 64); visible && seq > a.chatSnapshot.Seen && seq == a.visibleSeq {
				if err := a.call("supportRead", api.ChatRead{Thread: thread, Seq: seq}, nil); err == nil {
					a.chatSnapshot.Seen = seq
					a.chatSnapshot.Unread = 0
					a.unread = 0
				}
			}
			_ = a.call("supportPresence", map[string]any{"thread": thread, "visible": visible}, nil)
		}
		return page{keep: true}, nil
	}
	if a.page == "lines" {
		defer func() {
			if a.page != "lines" {
				a.cancelLatency()
			}
		}()
	}
	if a.confirm != nil && (a.confirm.op == "closeAccount" || a.confirm.op == "redeem") && op != "yes" && op != "@networkSync" && op != "@tick" {
		// Do not keep sensitive input alive after abandoning the confirmation.
		a.confirm = nil
	}
	f := ev.fields
	bad := errors.New("invalid_input")
	hold := page{keep: true}
	if op == "inbox" || strings.HasPrefix(op, "notice") {
		return a.noticeAction(op, arg, f)
	}
	switch op {
	case "tool":
		return a.toolAction(arg, f)
	case "tools":
		if !a.status.Logged {
			return hold, bad
		}
		if e := a.call("tools", nil, &a.tools); e != nil {
			return hold, e
		}
		a.page = "tools"
		return a.toolMenu(), nil
	case "language":
		if a.page != "login" && a.page != "profile" && a.page != "tools" {
			return hold, bad
		}
		p := a.frame(tr("语言"))
		for _, opt := range [][2]string{{"system", tr("跟随系统")}, {"zh", "简体中文"}, {"en", "English"}} {
			p.button(yn(a.locale == opt[0], "✓  ", "")+opt[1], "set-language:"+opt[0])
		}
		p.button(tr("返回"), a.page)
		return p, nil
	case "set-language":
		if a.page != "login" && a.page != "profile" && a.page != "tools" {
			return hold, bad
		}
		if err := a.language(arg); err != nil {
			return hold, err
		}
		if a.page == "login" {
			p := a.login(false)
			p.relabel = true
			return p, nil
		}
		if a.page == "tools" {
			return a.toolMenu(), nil
		}
		return a.profile(), nil
	case "@restore":
		return a.resumeConnection()
	case "@start":
		return a.start()
	case "@tick":
		a.viewingHistory = f["history"] == "true"
		a.idle = f["idle"] == "true"
		p, err := a.tick()
		a.viewingHistory = false
		a.idle = false
		if p.installing {
			return p, err
		}
		if err == nil && a.canInstallSilently() && f["idle"] == "true" {
			a.idleTried = a.status.Remote.Update.Build
			return a.installUpdate(true)
		}
		if err != nil {
			return p, err
		}
		p, err = a.noticeTick(p)
		if err == nil {
			p = a.showAnnouncement(p, f["banner"])
			if p.keep && p.notice == "" && a.page == "tools" && (f["logMode"] == "toolLog" || f["logMode"] == "errors") {
				refreshed, e := a.toolAction(f["logMode"], f)
				if e == nil {
					for _, row := range refreshed.rows {
						if row.id == "copy:report" && row.detail != f["logSnapshot"] {
							refreshed.relabel = true
							return refreshed, nil
						}
					}
				}
			}
		}
		return p, err
	case "@latency", "latency":
		if a.page != "lines" || !a.status.Logged || (op == "@latency") != a.latency.Running {
			return hold, nil
		}
		return a.measureRoutes(op)
	case "@networkSync":
		if f["force"] == "true" && a.core != nil {
			var next public
			if a.call("foreground", nil, &next) == nil {
				a.status.Remote = next
				if a.page == "update" {
					if next.Update != nil {
						return a.updatePage(), nil
					}
					return a.open(yn(a.status.Logged, "home", "login"))
				}
				if a.promptUpdate(time.Now()) {
					return a.updatePage(), nil
				}
			}
		}
		p, err := a.syncLines(f["force"] == "true")
		if err != nil {
			return p, err
		}
		return a.noticeTick(p)
	case "update-settings", "update-pref":
		return a.updateSettings(arg)
	case "check":
		var v public
		if e := a.call("remote", nil, &v); e != nil {
			return page{}, e
		}
		a.status.Remote = v
		if v.Update != nil {
			return a.updatePage(), nil
		}
		p, e := a.open(yn(a.status.Logged, "profile", "login"))
		p.notice = tr("已是最新版本")
		return p, e
	case "update":
		if a.status.Remote.Update != nil {
			return a.updatePage(), nil
		}
		return hold, nil
	case "install-file":
		if a.page != "update" || a.status.Remote.Update == nil {
			return hold, bad
		}
		return a.installUpdate(false)
	case "download", "download-install", "cancel-file", "show-file":
		if a.page != "update" || a.status.Remote.Update == nil {
			return hold, bad
		}
		a.accepted = nil
		if op == "download-install" {
			a.acceptInstall()
			if a.accepted == nil {
				return hold, bad
			}
			op = "download"
		}
		a.backgroundBuild = a.status.Remote.Update.Build
		intent := map[string]string{"download": "updateStart", "cancel-file": "updateCancel", "show-file": "updateReady"}[op]
		var p staging.Progress
		if err := a.transferAction(intent, &p); err != nil {
			a.tracking = false
			a.accepted = nil
			return a.updatePage(), err
		}
		if a.acceptsInstall() && p.State == "ready" {
			return a.installUpdate(false)
		}
		if op == "show-file" {
			name, e := staging.Name(*a.status.Remote.Update)
			dir := filepath.Join(a.dir, "updates")
			if e != nil || p.Path != filepath.Join(dir, name) {
				return hold, bad
			}
			// Hand off to the file manager. Never execute or elevate a downloaded file.
			return hold, openLink(dir)
		}
		return a.updatePage(), nil
	case "update-later", "update-ignore":
		a.accepted = nil
		u := a.status.Remote.Update
		if u == nil || u.Required {
			return hold, bad
		}
		if op == "update-ignore" && a.tracking {
			_ = a.transferAction("updateCancel", nil)
			a.tracking = false
		}
		var next public
		if err := a.call(yn(op == "update-later", "updateLater", "updateIgnore"), map[string]int64{"build": u.Build}, &next); err != nil {
			return hold, err
		}
		a.status.Remote = next
		return a.open(yn(a.status.Logged, "home", "login"))
	case "return":
		a.accepted = nil
		return a.open(yn(a.status.Logged, "home", "login"))
	case "site":
		if len(a.status.Remote.Sites) > 0 {
			return hold, site(a.status.Remote.Sites[0])
		}
		return hold, bad
	case "privacy":
		return hold, site(a.status.Remote.Privacy)
	case "terms":
		return hold, site(a.status.Remote.Terms)
	case "logout":
		return a.confirmAction(tr("退出登录？"), tr("本机连接将断开，设备名额会保留。"), yn(a.page == "update", "update", "profile"), "logout", nil), nil
	case "yes":
		v := a.confirm
		if a.page != "confirm" || v == nil {
			return hold, bad
		}
		if e := a.call(v.op, v.args, nil); e != nil {
			if v.op == "redeem" && e.Error() == "reconfirm" {
				a.confirm = nil
				p, _ := a.open("redeem")
				p.notice = tr("权益已变化，请重新预览。")
				return p, nil
			}
			return hold, e
		}
		a.confirm = nil
		if a.saved.Session == "" {
			a.reset()
			return a.login(false), nil
		}
		if v.op == "redeem" {
			p, e := a.open("wallet")
			p.notice = tr("礼品卡已兑换")
			return p, e
		}
		return a.open(v.back)
	case "disconnect":
		if e := a.call(op, nil, &a.status); e != nil {
			return hold, e
		}
		if u := a.status.Remote.Update; u != nil && u.Required {
			return a.updatePage(), nil
		}
		return a.open("home")
	}
	if u := a.status.Remote.Update; u != nil && u.Required {
		return a.updatePage(), nil
	}
	switch op {
	case "verify", "send-code", "save-avatar", "remove-avatar", "close-account":
		return a.identityAction(op, f)
	case "signup-code":
		if e := a.call("registerCode", map[string]string{"email": strings.TrimSpace(f["email"])}, nil); e != nil {
			return hold, e
		}
		hold.notice = tr("验证码已发送")
		return hold, nil
	case "signin", "signup":
		args := api.Signup{Email: strings.TrimSpace(f["email"]), Password: f["password"], Invite: strings.TrimSpace(f["invite"])}
		if !strings.Contains(args.Email, "@") || len(args.Password) < 10 {
			return page{}, bad
		}
		if op == "signup" {
			args.Code = strings.TrimSpace(f["code"])
			if e := a.call("register", args, nil); e != nil {
				return page{}, e
			}
		}
		if e := a.call("login", args, &a.status); e != nil {
			return page{}, e
		}
		return a.open("home")
	case "qr":
		var q api.QR
		if e := a.call("qr", nil, &q); e != nil {
			return page{}, e
		}
		a.page = "qr"
		a.challenge = q.ID
		a.qrExpiry = q.Expires
		p := a.frame(tr("扫码登录"))
		p.qr("fastcat://login/" + q.ID)
		p.heading(tr("核对码   ") + q.Check)
		p.label(tr("在已登录的手机上打开「我的」→「设备管理」→「扫码登录」，核对码一致后确认。"))
		p.button(tr("重新生成"), "qr")
		p.button(tr("密码登录"), "login")
		return p, nil
	case "connect":
		e := a.call("connect", map[string]any{"line": a.selected, "group": a.group, "mode": a.transportMode(), "system": a.system && !a.lab && !a.adapter}, &a.status)
		if e != nil {
			return a.connectionFailure(e)
		}
		a.page = "home"
		return a.home()
	case "routing-mode":
		mode := arg
		if mode != "rule" && mode != "global" {
			return page{}, errors.New("invalid_mode")
		}
		if mode == a.status.RouteMode {
			return a.home()
		}
		if e := a.call("toolChange", map[string]string{"action": "mode", "mode": mode}, nil); e != nil {
			return page{}, e
		}
		a.status.RouteMode = mode
		return a.home()
	case "full-tunnel":
		if !a.lab && !a.status.Connected {
			return a.saveTransport(yn(a.fullTunnel, "proxy", "tun"))
		}
		return a.home()
	case "adapter":
		if !a.lab && !a.status.Connected && !a.fullTunnel {
			return a.saveTransport(yn(a.adapter, "proxy", "adapter"))
		}
		return a.home()
	case "system":
		if !a.lab && !a.adapter && !a.status.Connected {
			return a.saveTransport(yn(a.system, "proxy", "system"))
		}
		return a.home()
	case "fold":
		return a.directoryAction(op, arg)
	case "choose", "group":
		return a.choose(yn(op == "choose", arg, ""), yn(op == "group", arg, ""), false)
	case "global":
		return a.choose("", "", true)
	case "recipients":
		n, e := strconv.Atoi(arg)
		if e != nil || n < 1 {
			return hold, bad
		}
		a.page = "recipients"
		return a.recipients(n)
	case "advance":
		return a.confirmAction(tr("提前开启新周期？"), tr("本周期会立即结束，剩余流量不结转。"), "home", "advance", api.PeriodChange{Period: a.overview.Account.Period, Key: nonce()}), nil
	case "remove":
		for _, d := range a.overview.Devices {
			if d.ID != arg || arg == "" {
				continue
			}
			title := tr("移除设备？")
			body := fmt.Sprintf(tr("移除 %s 后，该设备将退出登录并失去连接权限。"), deviceName(d)+" · "+deviceRef(d.ID))
			if d.Current {
				title, body = tr("移除本机？"), tr("移除本机后，将退出登录并断开连接。")
			}
			return a.confirmAction(title, body, "devices", "revoke", map[string]string{"id": arg}), nil
		}
		return hold, bad
	case "cancel":
		return a.confirmAction(tr("取消订单？"), tr("此订单将无法继续支付。"), "orders", "cancel", map[string]string{"id": arg}), nil
	case "submit":
		return a.submit(arg, f)
	case "markNews":
		return a.readNews("")
	case "readNews":
		return a.readNews(arg)
	case "offer":
		term, plan, _ := strings.Cut(arg, ":")
		months, e := strconv.Atoi(term)
		if e != nil || months < 1 {
			return hold, bad
		}
		return a.estimate(api.Cart{Action: "purchase", Plan: plan, Months: months})
	case "applyCoupon":
		coupon, rest, _ := strings.Cut(arg, ":")
		term, plan, _ := strings.Cut(rest, ":")
		months, e := strconv.Atoi(term)
		if e != nil || months < 1 {
			return hold, bad
		}
		return a.estimate(api.Cart{Action: "purchase", Months: months, Coupon: coupon, Plan: plan})
	case "purchase":
		return a.estimate(api.Cart{Action: op, Plan: arg})
	case "use":
		coupon, plan, _ := strings.Cut(arg, ":")
		cart := api.Cart{Action: "purchase", Plan: plan, Coupon: coupon}
		for _, c := range a.overview.Coupons {
			if c.ID == coupon && len(c.Periods) > 0 {
				cart.Months = c.Periods[0]
			}
		}
		return a.estimate(cart)
	case "period", "coupon", "checkout":
		return a.checkoutAction(op, arg)
	case "pay":
		var order api.Order
		if e := a.call("pay", map[string]string{"id": arg}, &order); e != nil {
			return page{}, e
		}
		if order.State != "paid" && order.CheckoutURL != "" {
			a.code = order.CheckoutURL
			a.page = "pay"
			p := a.frame(tr("继续支付"))
			p.qr(a.code)
			p.primary(tr("打开收银台"), "payment")
			p.button(tr("刷新订单"), "orders")
			return p, nil
		}
		return a.open("orders")
	case "payment":
		return hold, site(a.code)
	case "rate-chat":
		return a.rateChat(arg, f["score-"+arg])
	case "chat-human":
		return a.requestHuman()
	case "send":
		return a.send(f)
	case "earlier":
		before, _ := strconv.ParseInt(arg, 10, 64)
		return a.chat(before)
	case "image":
		var photo api.ChatPhoto
		if e := a.call("supportImage", map[string]string{"id": arg}, &photo); e != nil {
			return page{}, e
		}
		a.page = "chat-image"
		p := a.frame(tr("会话图片"))
		p.picture(photo.Image)
		p.button(tr("返回会话"), "support")
		return p, nil
	case "consent":
		parts := strings.Split(arg, ":")
		if len(parts) != 3 {
			return hold, bad
		}
		n, _ := strconv.ParseInt(parts[2], 10, 64)
		text := yn(n == 0, tr("撤销当前客服权限。"), tr("仅授权当前客服 5 分钟，允许")+yn(parts[0] == "refresh", tr("刷新一次线路，不更换线路。"), tr("查看诊断摘要。")))
		return a.confirmAction(tr("客服授权"), text, "support", "supportConsent", api.Consent{Thread: a.chatSnapshot.ID, Scope: parts[0], Owner: parts[1], Seconds: n}), nil
	}
	return a.open(op)
}
