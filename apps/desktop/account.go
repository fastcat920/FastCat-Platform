package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

type confirmation struct {
	title, body, back, op string
	args                  any
}

func (a *app) confirmAction(title, body, back, op string, args any) page {
	a.page = "confirm"
	a.confirm = &confirmation{title, body, back, op, args}
	p := a.frame(title)
	p.label(body)
	p.primary(tr("确认"), "yes")
	switch op {
	case "logout", "closeAccount", "revoke", "cancel", "advance":
		p.rows[len(p.rows)-1].detail = "confirm-danger"
	}
	p.button(tr("取消"), back)
	return p
}
func (a *app) refresh() error {
	var fresh overview
	if e := a.call("overview", nil, &fresh); e != nil {
		return e
	}
	a.overview = fresh
	a.refreshAt = time.Now().Add(15 * time.Second)
	a.applyLines(fresh.Network)
	return nil
}

func (a *app) applyLines(n api.Network) {
	a.overview.Network = n
	for _, l := range n.Lines {
		if a.status.Connected && a.status.Line == l.ID {
			a.status.Name = l.Name
		}
		if a.selected == l.ID {
			a.status.PreferredName = l.Name
		}
	}
	if a.group == "" {
		return
	}
	for _, g := range n.Groups {
		if a.group == g.ID {
			a.status.PreferredName = groupName(g)
			return
		}
	}
	// Legacy synthetic group IDs also identify the original line.
	for _, l := range n.Lines {
		if l.ID == a.group {
			a.selected, a.group = l.ID, ""
			a.status.PreferredName = l.Name
			return
		}
	}
}

func groupName(g api.Group) string {
	if g.Name != "" {
		return g.Name
	}
	return tr("线路分组")
}

func (a *app) syncLines(force bool) (page, error) {
	keep := page{keep: true}
	if a.core == nil || !a.status.Logged {
		return keep, nil
	}
	var delta struct {
		Changed        bool
		ResetSelection bool `json:"reset_selection"`
		Network        api.Network
	}
	args := map[string]any{"version": a.overview.Network.Version, "force": force, "line": a.selected, "group": a.group}
	if err := a.call("networkSync", args, &delta); err != nil {
		if !a.status.Logged {
			return a.open("login")
		}
		if a.core == nil || errors.Is(err, errVault) {
			return keep, err
		}
		return keep, nil
	}
	if a.syncMarketing(force) {
		return a.open(a.page)
	}
	if !a.status.Logged {
		return a.open("login")
	}
	if !delta.Changed {
		return keep, nil
	}
	if delta.ResetSelection {
		a.selected, a.group = "", ""
		a.status.PreferredLine, a.status.PreferredGroup, a.status.PreferredName = "", "", ""
	}
	a.applyLines(delta.Network)
	// A line change must never discard unsaved text in a different form.
	switch a.page {
	case "home":
		return a.home()
	case "lines":
		return a.measureRoutes("lines")
	}
	a.patchRoots(&keep, "home")
	return keep, nil
}
func (a *app) planName(id string) string {
	if id == a.overview.Account.Plan && localized(a.overview.Account.PlanName, a.overview.Account.PlanNameEN) != "" && id != "未开通" {
		return localized(a.overview.Account.PlanName, a.overview.Account.PlanNameEN)
	}
	for _, v := range a.overview.Store {
		if v.Plan == id {
			return localized(v.Name, v.NameEN)
		}
	}
	return tr("尚未开通套餐")
}
func (a *app) profile() page {
	o := a.overview
	p := a.frame(tr(fcAccount))
	p.root = true
	if image := a.thumbnail(); len(image) > 0 {
		p.rows = append(p.rows, item{kind: "image", image: image, detail: "avatar"})
	}
	p.menu(tr("账号信息"), o.Account.Email, "identity")
	p.groupServiceRows(0)
	plan := len(p.rows)
	a.planCard(&p, true)
	p.groupServiceRows(plan)
	p.heading(tr("我的服务"))
	services := len(p.rows)
	active, _ := a.deviceLists()
	p.menu(tr("设备管理"), deviceCountText(len(active), o.Account.Devices), "devices")
	p.menu(tr("流量明细"), "", "traffic")
	p.menu(tr("钱包余额"), money(o.Wallet.Balance), "wallet")
	p.menu(tr(fcOrders), "", "orders")
	p.menu(tr("兑换礼品卡"), "", "redeem")
	p.menu(tr("使用文档"), "", "content")
	p.groupServiceRows(services)
	p.menu(tr("工具设置"), "", "tools")
	p.groupServiceRows(len(p.rows) - 1)
	if v := a.status.Remote.Version; v != "" {
		label := strings.ReplaceAll(tr("当前版本：V{0}"), "{0}", v)
		if a.status.Remote.Update != nil {
			label += "  •"
		}
		p.button(label, "version")
	}
	return p
}
func (a *app) identity() page {
	p := a.frame(tr("账号信息"))
	p.heading(a.overview.Account.Email)
	p.add("button", tr("复制邮箱"), "copy:email", a.overview.Account.Email)
	p.groupServiceRows(0)
	changes := len(p.rows)
	p.menu(tr("更换头像"), "", "avatar")
	p.menu(tr("修改邮箱"), "", "emailChange")
	p.menu(tr("修改密码"), "", "password")
	p.groupServiceRows(changes)
	p.button(tr("退出登录"), "logout")
	p.button(tr("注销账户"), "closeAccount")
	p.backTo("profile")
	return p
}
func (a *app) form(op string) page {
	title := map[string]string{"deposit": tr("钱包充值"), "withdraw": tr("申请提现"), "transfer": tr("划转到钱包"), "password": tr("修改密码"), "redeem": tr("兑换礼品卡")}[op]
	p := a.frame(title)
	switch op {
	case "password":
		p.add("password", tr("当前密码"), "old", "")
		p.add("password", tr("新密码，至少 10 个字符"), "new", "")
		p.add("password", tr("再次输入新密码"), "repeat", "")
	case "redeem":
		p.add("password", tr("礼品卡兑换码"), "code", "")
		p.button(tr("礼品卡记录"), "giftHistory")
	default:
		if op != "deposit" {
			p.label(tr("可用佣金    ") + money(a.overview.Wallet.Commission))
		}
		p.field(tr("金额（元）"), "amount")
		if op == "withdraw" {
			p.field(tr("收款方式与账号"), "destination")
		}
	}
	p.groupServiceRows(0)
	p.primary(yn(op == "redeem", tr("预览权益"), yn(op == "deposit", tr("下一步"), tr("确认 ")+title)), "submit:"+op)
	switch op {
	case "deposit":
		p.backTo("wallet")
	case "password":
		p.backTo("identity")
	case "redeem":
		p.backTo("profile")
	default:
		p.backTo("invite")
	}
	return p
}
func (a *app) submit(op string, fields map[string]string) (page, error) {
	n := cents(fields["amount"])
	bad := errors.New("invalid_input")
	switch op {
	case "password":
		if len(fields["new"]) < 10 || fields["new"] != fields["repeat"] || fields["new"] == fields["old"] {
			return page{}, bad
		}
		if e := a.call("password", api.PasswordChange{Old: fields["old"], New: fields["new"]}, nil); e != nil {
			return page{}, e
		}
		a.reset()
		p := a.login(false)
		p.notice = tr("密码已修改，请重新登录。")
		return p, nil
	case "redeem":
		return a.previewGift(strings.TrimSpace(fields["code"]))
	case "deposit":
		if n <= 0 {
			return page{}, bad
		}
		return a.estimate(api.Cart{Action: "deposit", Amount: n})
	case "transfer", "withdraw":
		if n <= 0 || n > a.overview.Wallet.Commission {
			return page{}, bad
		}
		args := api.Movement{Key: nonce(), Amount: n}
		if op == "withdraw" {
			if r := a.overview.Wallet.Policy; r != nil && n < r.MinWithdrawal {
				return page{}, errors.New("withdrawal_minimum")
			}
			args.Method = "manual"
			args.Destination = strings.TrimSpace(fields["destination"])
			if args.Destination == "" {
				return page{}, bad
			}
		}
		return a.confirmAction(yn(op == "transfer", tr("划转到钱包"), tr("申请提现")), money(n)+"   "+args.Destination, "invite", op, args), nil
	}
	return page{}, bad
}
func (a *app) invites() page {
	w := a.overview.Wallet
	p := a.frame(tr(fcInvite))
	p.root = true
	if w.Disabled || w.Code == "" {
		p.heading(tr("邀请已暂停"))
	} else {
		p.heading(tr("我的邀请码    ") + w.Code)
		p.add("button", tr("复制邀请码"), "copy:code", w.Code)
		if a.overview.InviteURL != "" {
			p.add("button", tr("复制邀请链接"), "copy:link", a.overview.InviteURL)
			p.button(tr("邀请二维码"), "inviteQR")
		}
	}
	p.groupServiceRows(0)
	stats := len(p.rows)
	p.metrics([3]string{tr("已邀请"), tr("有效邀请"), tr("返佣比例")}, [3]string{
		strings.ReplaceAll(tr("{0} 人"), "{0}", fmt.Sprint(w.Invited)),
		strings.ReplaceAll(tr("{0} 人"), "{0}", fmt.Sprint(w.Valid)),
		strconv.FormatFloat(float64(w.ReferralBP)/100, 'f', -1, 64) + "%",
	})
	p.button(tr("有效邀请 ？"), "validity")
	p.groupServiceRows(stats)
	commission := len(p.rows)
	p.heading(tr("可用佣金    ") + money(w.Commission))
	showTerms(&p, w)
	commissionStart := len(p.rows)
	for _, b := range [][2]string{{tr("划转到钱包"), "transfer"}, {tr("申请提现"), "withdraw"}} {
		if o := w.Policy; o != nil && (b[1] == "transfer" && o.NoTransfer || b[1] == "withdraw" && (o.NoWithdrawal || w.Commission < o.MinWithdrawal)) {
			continue
		}
		if w.Commission > 0 {
			if len(p.rows) == commissionStart {
				p.primary(b[0], b[1])
			} else {
				p.button(b[0], b[1])
			}
		} else {
			p.note(b[0] + tr(" · 暂无可用佣金"))
		}
	}
	if w.Commission > 0 && len(p.rows)-commissionStart == 2 {
		p.rows[commissionStart].detail = "pair-left"
		p.rows[commissionStart+1].detail = "pair-right"
	}
	p.groupServiceRows(commission)
	records := len(p.rows)
	p.menu(tr("邀请奖励"), "", "rewards")
	p.menu(tr("邀请记录"), "", "recipients:1")
	p.menu(tr("佣金明细"), "", "commission")
	p.menu(tr("提现记录"), "", "withdrawals")
	p.groupServiceRows(records)
	return p
}
func (a *app) recipients(index int) (page, error) {
	var v api.InvitePage
	if err := a.call("invites", api.InviteQuery{Page: index}, &v); err != nil {
		return page{}, err
	}
	p := a.frame(tr("邀请记录"))
	for _, r := range v.Items {
		when := ""
		if r.Registered > 0 {
			when = date(r.Registered)
		}
		p.add("referral", yn(r.Closed, tr("已注销用户"), r.Email), yn(r.Valid, "valid", "pending"), when)
	}
	if len(v.Items) == 0 {
		p.note(tr("暂无记录"))
	}
	if index > 1 {
		p.button(tr("上一页"), "recipients:"+strconv.Itoa(index-1))
	}
	if v.More {
		p.button(tr("下一页"), "recipients:"+strconv.Itoa(index+1))
	}
	p.backTo("invite")
	return p, nil
}

func (a *app) records(op string) (page, error) {
	p := a.frame(map[string]string{"commission": tr("佣金明细"), "history": tr("收支明细"), "withdrawals": tr("提现记录"), "orders": tr(fcOrders), "content": tr("使用文档")}[op])
	switch op {
	case "history", "commission":
		var list []api.Entry
		if e := a.call("history", nil, &list); e != nil {
			return p, e
		}
		for _, v := range list {
			if (op == "commission") != (v.Pocket == "commission") {
				continue
			}
			if v.Event == "referral_refund" {
				p.note(tr("退款扣减"))
			}
			if v.Event == "commission_offset" {
				p.note(tr("返佣抵扣"))
			}
			if v.Event == "change_return" {
				p.note(tr("套餐变更差额退回"))
			}
			p.label(date(v.Created) + "    " + money(v.Change) + tr("    变动后 ") + money(v.After))
		}
	case "withdrawals":
		var list []api.Withdrawal
		if e := a.call(op, nil, &list); e != nil {
			return p, e
		}
		for _, v := range list {
			p.label(date(v.Created) + "    " + money(v.Amount) + "    " + statusLabel(v.State))
		}
	case "content":
		return a.guideDirectory()
	case "orders":
		return a.moreOrders(false)
	}
	if len(p.rows) == 0 {
		p.note(tr("暂无记录"))
	}
	p.button(tr("刷新"), op)
	if op == "commission" || op == "withdrawals" {
		p.backTo("invite")
	} else {
		p.backTo(yn(op == "history", "wallet", "profile"))
	}
	return p, nil
}
