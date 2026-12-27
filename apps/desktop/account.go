package main

import (
	"errors"
	"fastcat.local/platform/api"
	"fmt"
	"strconv"
	"strings"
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
	p.button(tr("取消"), back)
	return p
}
func (a *app) refresh() error {
	var fresh overview
	if e := a.call("overview", nil, &fresh); e != nil {
		return e
	}
	a.overview = fresh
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
	return tr("分组优选")
}

func (a *app) syncLines(force bool) (page, error) {
	keep := page{keep: true}
	if a.core == nil || !a.status.Logged {
		return keep, nil
	}
	var delta struct {
		Changed bool
		Network api.Network
	}
	args := map[string]any{"version": a.overview.Network.Version, "force": force}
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
	a.applyLines(delta.Network)
	// A line change must never discard unsaved text in a different form.
	switch a.page {
	case "home":
		return a.home()
	case "lines":
		return a.measureRoutes("lines")
	}
	return keep, nil
}
func (a *app) planName(id string) string {
	if id == a.overview.Account.Plan && a.overview.Account.PlanName != "" && id != "未开通" {
		return a.overview.Account.PlanName
	}
	for _, v := range a.overview.Store {
		if v.Plan == id {
			return v.Name
		}
	}
	return tr("尚未开通套餐")
}
func (a *app) profile() page {
	o := a.overview
	p := a.frame(tr(fcAccount))
	if image := a.thumbnail(); len(image) > 0 {
		p.picture(image)
	}
	p.button(o.Account.Email+"  ›", "identity")
	a.planCard(&p, false)
	p.heading(tr("我的服务"))
	p.button(fmt.Sprintf(tr("设备管理     %d / %d"), len(o.Devices), o.Account.Devices), "devices")
	p.button(tr("钱包余额    ")+money(o.Wallet.Balance), "wallet")
	p.button(tr(fcOrders), "orders")

	p.button(tr("兑换礼品卡"), "redeem")
	p.button(tr("工具设置"), "tools")
	if a.status.Remote.Features.Support {
		p.shortcut = item{kind: "button", text: yn(a.unread > 0, fmt.Sprintf(tr("客服 · %d"), a.unread), tr(fcSupport)), id: "support"}
	}
	if a.toolsOpen {
		p.button(tr("公告与指南"), "content")
		a.config(&p)
	}
	return p
}
func (a *app) identity() page {
	p := a.frame(tr("账号信息"))
	p.heading(a.overview.Account.Email)
	p.button(tr("更换头像"), "avatar")
	p.button(tr("修改邮箱"), "emailChange")
	p.button(tr("修改密码"), "password")
	p.button(tr("退出登录"), "logout")
	p.button(tr("注销账户"), "closeAccount")
	p.button(tr("返回"), "profile")
	return p
}
func (a *app) form(op string) page {
	title := map[string]string{"deposit": tr("钱包充值"), "withdraw": tr("申请提现"), "transfer": tr("划转到钱包"), "password": tr("修改密码"), "redeem": tr("兑换礼品卡"), "claimCoupon": tr("领取优惠券")}[op]
	p := a.frame(title)
	switch op {
	case "password":
		p.add("password", tr("当前密码"), "old", "")
		p.add("password", tr("新密码，至少 10 个字符"), "new", "")
		p.add("password", tr("再次输入新密码"), "repeat", "")
	case "redeem":
		p.add("password", tr("礼品卡兑换码"), "code", "")
	case "claimCoupon":
		p.field(tr("优惠码"), "code")
	default:
		if op != "deposit" {
			p.label(tr("可用佣金    ") + money(a.overview.Wallet.Commission))
		}
		p.field(tr("金额（元）"), "amount")
		if op == "withdraw" {
			p.field(tr("收款方式与账号"), "destination")
		}
	}
	p.primary(yn(op == "redeem", tr("预览权益"), yn(op == "deposit", tr("下一步"), tr("确认 ")+title)), "submit:"+op)
	if op == "claimCoupon" {
		p.button(tr("返回"), "coupons")
		return p
	}
	p.button(tr("返回"), yn(op == "withdraw" || op == "transfer", "invite", "profile"))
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
	case "claimCoupon":
		code := strings.ToUpper(strings.TrimSpace(fields["code"]))
		if code == "" || a.page != "claimCoupon" {
			return page{}, bad
		}
		// A timeout can happen after the server has recorded the claim.
		// Reuse its key until the code changes or this form closes.
		if a.couponClaim.Code != code {
			a.couponClaim = api.CouponClaim{Code: code, Key: nonce()}
		}
		if e := a.call("claimCoupon", a.couponClaim, nil); e != nil {
			return page{}, e
		}
		p, e := a.open("coupons")
		p.notice = tr("已领取优惠券")
		return p, e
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
	if w.Disabled || w.Code == "" {
		p.heading(tr("邀请已暂停"))
	} else {
		p.heading(tr("我的邀请码    ") + w.Code)
		p.add("button", tr("复制邀请码"), "copy:code", w.Code)
		if a.overview.InviteURL != "" {
			p.add("button", tr("复制邀请链接"), "copy:link", a.overview.InviteURL)
		}
		if a.overview.InviteURL != "" {
			p.button(tr("邀请二维码"), "inviteQR")
		}
	}
	p.note(fmt.Sprintf(tr("已邀请 %d 人     有效邀请 %d 人     返佣 %.2f%%"), w.Invited, w.Valid, float64(w.ReferralBP)/100))
	p.button(tr("有效邀请 ？"), "validity")
	p.heading(tr("可用佣金    ") + money(w.Commission))
	showTerms(&p, w)
	p.button(tr("邀请奖励"), "rewards")
	for _, b := range [][2]string{{tr("划转到钱包"), "transfer"}, {tr("申请提现"), "withdraw"}} {
		if o := w.Policy; o != nil && (b[1] == "transfer" && o.NoTransfer || b[1] == "withdraw" && (o.NoWithdrawal || w.Commission < o.MinWithdrawal)) {
			continue
		}
		if w.Commission > 0 {
			p.button(b[0], b[1])
		} else {
			p.note(b[0] + tr(" · 暂无可用佣金"))
		}
	}
	p.button(tr("邀请记录"), "recipients:1")
	p.button(tr("佣金明细"), "commission")
	p.button(tr("提现记录"), "withdrawals")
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
	p.button(tr("返回"), "invite")
	return p, nil
}

func (a *app) devices() page {
	p := a.frame(tr(fcDevices))
	for _, d := range a.overview.Devices {
		p.heading(d.Name + yn(d.Current, tr(" · 本机"), ""))
		p.button(tr("移除设备"), "remove:"+d.ID)
	}
	p.button(tr("返回"), "profile")
	return p
}
func (a *app) records(op string) (page, error) {
	p := a.frame(map[string]string{"commission": tr("佣金明细"), "history": tr("收支明细"), "withdrawals": tr("提现记录"), "orders": tr(fcOrders), "content": tr("公告与指南")}[op])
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
		var docs []api.Article
		if e := a.call(op, nil, &docs); e != nil {
			return p, e
		}
		p.button(tr("全部公告"), "noticeAnnouncements")
		var previous string
		for _, v := range docs {
			if v.Kind == "notice" {
				continue
			}
			category := v.Category
			if category == "" {
				category = tr("指南")
			}
			if previous != category {
				p.heading(category)
				previous = category
			}
			p.label(v.Title)
			p.label(v.Body)
			p.note(date(v.Updated))
		}
	case "orders":
		var list []api.Order
		if e := a.call(op, nil, &list); e != nil {
			return p, e
		}
		for _, v := range list {
			name := orderType(v.Quote)
			if v.Quote.Action != "deposit" {
				plan := v.Quote.PlanName
				if plan == "" {
					plan = a.planName(v.Quote.Plan)
				}
				name += " · " + plan
				if v.Quote.Months > 0 {
					name += " · " + cycle(v.Quote.Months)
				}
			}
			p.heading(name + "   " + money(v.Quote.Final))
			p.label(date(v.Created) + "    " + statusLabel(v.State))
			number := v.Number
			if number == "" {
				number = v.ID
			}
			p.add("receipt", tr("订单号    ")+number, "", "")
			if v.ServiceUntil > 0 {
				p.note(tr("完成后到期时间") + "    " + date(v.ServiceUntil))
			}
			if v.Quote.Change != nil {
				p.showPlanChange(v.Quote, v.State)
				p.note(tr("旧套餐折抵") + "    " + money(v.Quote.Credit))
			}
			if v.Quote.Balance > 0 {
				p.note(tr("余额抵扣") + "    " + money(v.Quote.Balance))
			}
			if v.State == "paid" {
				p.note(tr("在线支付") + "    " + money(v.Quote.Payable))
			}
			if v.Refunded > 0 {
				p.note(tr("已退款") + " · " + money(v.Refunded))
			}
			if v.State == "pending" {
				p.primary(yn(a.lab, tr("模拟支付"), tr("继续支付"))+"    "+money(v.Quote.Payable), "pay:"+v.ID)
				p.button(tr("取消订单"), "cancel:"+v.ID)
			}
		}
	}
	if len(p.rows) == 0 {
		p.note(tr("暂无记录"))
	}
	p.button(tr("刷新"), op)
	p.button(tr("返回"), yn(op == "commission" || op == "withdrawals", "invite", yn(op == "history", "wallet", "profile")))
	return p, nil
}
