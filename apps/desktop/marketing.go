package main

import (
	"errors"
	"fastcat.local/platform/api"
	"strconv"
	"strings"
	"time"
)

func bonusLabel(b api.Bonus) string {
	var parts []string
	if b.Months > 0 {
		parts = append(parts, strconv.Itoa(b.Months)+tr(" 个月"))
	}
	if b.Days > 0 {
		parts = append(parts, strconv.Itoa(b.Days)+tr(" 天"))
	}
	if b.Bytes > 0 {
		parts = append(parts, size(b.Bytes))
	}
	return strings.Join(parts, " · ")
}
func giftValue(g api.GiftOffer) string {
	if g.Kind == "legacy_reset" {
		return tr("历史流量重置")
	}
	if g.Kind == "balance" {
		return money(g.Amount)
	}
	return bonusLabel(g.Benefit)
}

func (a *app) previewGift(code string) (page, error) {
	var v api.GiftPreview
	if e := a.call("giftPreview", api.Code{Code: code}, &v); e != nil {
		return page{}, e
	}
	label := map[string]string{"activate": tr("开通套餐"), "renew": tr("续期当前套餐"), "duration": tr("延长有效期"), "traffic": tr("增加流量"), "balance": tr("转入余额"), "defer": tr("预约切换套餐")}[v.Mode]
	if label == "" || v.Version == "" || v.Expires <= time.Now().Unix() {
		return page{}, errors.New("reconfirm")
	}
	body := v.Name + " · ••••" + v.Suffix + "\n" + label + " " + localized(v.PlanName, v.PlanNameEN) + " · " + giftValue(v.Offer)
	if v.Mode == "defer" {
		body += "\n" + tr("原套餐到期后切换，续费将顺延。当前到期日 ") + date(v.Previous)
	}
	if v.Until > 0 {
		body += "\n" + tr("预计到期时间") + " " + date(v.Until)
	}
	args := api.GiftRedeem{Code: code, Expected: v.Version, Expires: v.Expires, Defer: v.Mode == "defer"}
	return a.confirmAction(tr("确认兑换"), body, "redeem", "redeem", args), nil
}
func (a *app) giftHistory() (page, error) {
	var list []api.GiftCardRecord
	if e := a.call("giftHistory", nil, &list); e != nil {
		return page{}, e
	}
	p := a.frame(tr("礼品卡记录"))
	p.button(tr("兑换礼品卡"), "redeem")
	if len(list) == 0 {
		p.note(tr("暂无记录"))
	}
	for _, v := range list {
		p.heading(v.Name + " · ••••" + v.Suffix)
		p.label(giftValue(v.Offer) + " · " + date(v.Redeemed))
		if v.State == "waiting" {
			p.note(tr("待生效") + " · " + date(v.Scheduled) + " · " + tr("续费将顺延"))
		} else {
			p.note(tr("已生效"))
		}
	}
	p.backTo("redeem")
	return p, nil
}
func (a *app) rewardList() (page, error) {
	var list []api.RewardRecord
	if e := a.call("rewards", nil, &list); e != nil {
		return page{}, e
	}
	p := a.frame(tr("邀请奖励"))
	if len(list) == 0 {
		p.note(tr("暂无记录"))
	}
	for _, v := range list {
		status := map[string]string{"pending": tr("待结算"), "settled": tr("已结算"), "adjusted": tr("已调整"), "cancelled": tr("已撤销")}[v.State]
		p.heading(v.Invited + " · " + date(v.Created))
		p.label(money(v.Net) + " · " + status)
		if v.State == "pending" {
			p.note(tr("预计结算") + " " + date(v.Due))
		}
		if v.State != "cancelled" && !v.Bonus.Empty() {
			p.note(tr("加赠") + " " + bonusLabel(v.Bonus))
		}
		if v.Net < v.Original {
			p.note(tr("退款扣减") + " " + money(v.Original-v.Net))
		}
	}
	p.button(tr("返回"), "invite")
	return p, nil
}
func (a *app) memberNews() page {
	v := a.overview.Marketing
	p := a.frame(tr("权益消息"))
	if v.Unread > 0 {
		p.primary(tr("本页标为已读"), "markNews")
	}
	if len(v.Items) == 0 {
		p.note(tr("暂无记录"))
	}
	for _, x := range v.Items {
		p.noticeButton(!x.Read, tr(x.Title)+" · "+date(x.Time), "readNews:"+strconv.FormatInt(x.ID, 10))
		if x.Body != "" {
			p.note(tr(x.Body))
		}
	}
	p.backTo("inbox")
	return p
}
func (a *app) readNews(selected string) (page, error) {
	back := "news"
	var req api.MarketingRead
	for _, x := range a.overview.Marketing.Items {
		if selected != "" {
			if selected != strconv.FormatInt(x.ID, 10) {
				continue
			}
			back = map[string]string{"store": "store", "invite": "invite", "coupons": "coupons", "gifts": "giftHistory", "home": "home"}[x.Target]
			if back == "" {
				back = "news"
			}
		}
		if !x.Read {
			req.IDs = append(req.IDs, x.ID)
		}
	}
	if len(req.IDs) > 0 {
		if e := a.call("marketingRead", req, nil); e != nil {
			return page{}, e
		}
	}
	return a.open(back)
}
func (a *app) highlight(p *page) {
	for _, product := range a.overview.Store {
		if product.Offer == nil {
			continue
		}
		for _, x := range product.Offer.Periods {
			if x.ShowHome && x.Campaign != "" && x.Until > time.Now().Unix() {
				p.heading(x.Campaign + " · " + tr("至 ") + date(x.Until))
				if x.Banner != "" {
					p.note(x.Banner)
				}
				if x.Bonus != nil {
					p.note(tr("加赠") + " " + bonusLabel(*x.Bonus))
				}
				p.button(localized(product.Name, product.NameEN)+" · "+cycle(x.Months)+" · "+money(x.Total), "offer:"+strconv.Itoa(x.Months)+":"+product.Plan)
				return
			}
		}
	}
}
func showTerms(p *page, w api.Wallet) {
	if w.Pending > 0 {
		p.label(tr("待结算") + " " + money(w.Pending))
	}
	if w.Debt > 0 {
		p.label(tr("退款待抵扣") + " " + money(w.Debt))
	}
	o := w.Policy
	if o == nil {
		return
	}
	if !o.NoWithdrawal && o.MinWithdrawal > 0 {
		p.note(tr("最低提现") + " " + money(o.MinWithdrawal))
	}
	if w.Disabled {
		return
	}
	kinds := yn(w.All, tr("每次付费购买"), tr("首次付费"))
	if len(o.Kinds) > 0 {
		var names []string
		for _, k := range o.Kinds {
			names = append(names, orderType(api.Quote{Kind: k}))
		}
		kinds = strings.Join(names, " / ")
	}
	p.note(kinds + " · " + yn(o.DelayDays > 0, strconv.Itoa(o.DelayDays)+tr(" 天后结算"), tr("即时结算")))
	if !o.Inviter.Empty() {
		p.note(tr("好友首次付费，你获得") + " " + bonusLabel(o.Inviter))
	}
	if !o.Invitee.Empty() {
		p.note(tr("好友首次付费，好友获得") + " " + bonusLabel(o.Invitee))
	}
	if o.Minimum > 0 {
		p.note(tr("最低计佣金额") + " " + money(o.Minimum))
	}
	if o.MonthlyCap > 0 {
		p.note(tr("月度返佣上限") + " " + money(o.MonthlyCap))
	}
	if o.Months > 0 {
		p.note(tr("计佣期限") + " " + strconv.Itoa(o.Months) + tr(" 个月"))
	}
	if o.MaxOrders > 0 {
		p.note(tr("每位好友计佣上限") + " " + strconv.Itoa(o.MaxOrders))
	}
}
func (a *app) syncMarketing(force bool) bool {
	switch a.page {
	case "home", "store", "profile", "coupons", "news", "invite":
	default:
		return false
	}
	if a.overview.Marketing.Version == "" {
		return false
	}
	var result struct{ Changed bool }
	return a.call("marketingSync", map[string]any{"version": a.overview.Marketing.Version, "force": force}, &result) == nil && result.Changed
}
