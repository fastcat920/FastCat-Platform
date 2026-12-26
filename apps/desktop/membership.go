package main

import (
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
	"fmt"
	"strconv"
	"time"
)

func (a *app) choiceName() string {
	if a.group != "" {
		for _, g := range a.overview.Network.Groups {
			if g.ID == a.group {
				return groupName(g) + " · " + tr(fcGroup)
			}
		}
		if a.status.PreferredName != "" && a.status.PreferredName != a.group {
			return a.status.PreferredName + " · " + tr(fcGroup)
		}
		return tr("分组优选")
	}
	if a.selected != "" {
		for _, l := range a.overview.Network.Lines {
			if a.selected == l.ID {
				return tr(fcFixed) + " · " + l.Name
			}
		}
		return tr(fcFixed)
	}
	return tr(fcAuto)
}

func remainingTraffic(quota, used int64) (int64, int) {
	if quota <= 0 {
		return 0, 0
	}
	left := max(0, quota-max(0, used))
	return left, int(float64(left) * 100 / float64(quota))
}

func (a *app) planCard(p *page, compact bool) {
	o := a.overview
	x, s := o.Account, o.Summary
	if x.Expires <= 0 || x.Plan == "未开通" {
		p.heading(tr("尚未开通套餐"))
		p.button(tr(fcPlans), "store")
		return
	}
	p.heading(a.planName(x.Plan))
	if x.Expires > time.Now().Unix() && !s.Active {
		// Older servers provided the product but no summary.
		s.Days = max(0, (x.Expires-time.Now().Unix()+86399)/86400)
		for _, v := range o.Store {
			if v.Plan == x.Plan {
				s.Renew = v.Renewable
				for _, r := range v.Prices {
					if r.Months == 0 {
						s.Reset = true
					}
				}
			}
		}
		s.Active = true
		s.Soon = s.Renew && s.Days <= 7
	}
	left, percent := remainingTraffic(x.Quota, x.Used)
	if x.Quota > 0 {
		p.add("progress", tr("剩余流量"), "", strconv.Itoa(percent))
	}
	remaining := fmt.Sprintf(tr("剩余 %d 天"), s.Days)
	if !s.Active {
		remaining = tr("套餐已到期")
	}
	if x.Quota > 0 {
		remaining = fmt.Sprintf(tr("剩余 %s / %s"), size(left), size(x.Quota)) + "    ·    " + remaining
	}
	p.label(remaining)
	p.note(tr("到期时间") + "    " + date(x.Expires))
	if compact {
		if s.Soon {
			p.button(tr("立即续费"), "purchase:"+x.Plan)
		} else if s.Active {
			p.button(tr("套餐详情"), "profile")
		} else {
			p.button(tr(fcPlans), "store")
		}
		return
	}
	if x.ResetAt > 0 && s.Active {
		p.note(tr("流量重置    ") + date(x.ResetAt))
	}
	if s.Renew {
		p.button(tr("续费套餐"), "purchase:"+x.Plan)
	}
	if s.Reset {
		p.button(tr("重置流量"), "reset:"+x.Plan)
	}
	if o.CanAdvance {
		p.button(tr("提前开启新周期"), "advance")
	}
}

func (a *app) connectionFailure(err error) (page, error) {
	if a.core == nil || !a.status.Logged {
		return page{}, err
	}
	if e := a.statusOnly(); e != nil {
		return page{}, err
	}
	a.selected, a.group = a.status.PreferredLine, a.status.PreferredGroup
	if a.status.Connected {
		a.page = "lines"
		p, e := a.measureRoutes("lines")
		if e != nil {
			return page{}, e
		}
		p.err = true
		p.notice = tr("切换未完成，仍连接至") + a.status.Name
		return p, nil
	}
	if a.group == "" {
		return page{}, err
	}
	a.page = "home"
	p := a.frame(a.choiceName() + tr("连接失败"))
	p.err = true
	if err.Error() == "group_empty" {
		p.label(a.groupProblem())
	} else {
		p.label(message(err))
	}
	switch err.Error() {
	case "no_plan", "expired", "quota_exhausted", "no_authorized_line", "no_access":
		p.button(tr("刷新账户"), "home")
		if a.status.Remote.Features.Support {
			p.button(tr(fcSupport), "support")
		}
	default:
		p.note(tr("未切换到其他地区。"))
		p.primary(tr("重试当前分组"), "connect")
		if client.RouteDirectory(a.overview.Network).ManualOnly {
			p.button(tr("选择线路"), "lines")
		} else {
			p.button(tr(fcAuto), "global")
		}
	}
	p.button(tr("关闭"), "home")
	return p, nil
}

func (a *app) choose(line, group string, connect bool) (page, error) {
	if a.selected == line && a.group == group && !connect {
		a.page = "home"
		return a.home()
	}
	if e := a.call("select", map[string]string{"line": line, "group": group}, &a.status); e != nil {
		if a.status.Connected || connect {
			return a.connectionFailure(e)
		}
		return page{}, e
	}
	a.selected, a.group = a.status.PreferredLine, a.status.PreferredGroup
	a.page = "home"
	if connect && !a.status.Connected {
		return a.handle(event{action: "connect"})
	}
	return a.home()
}

func (a *app) showEstimate(p *page, v api.CatalogItem) bool {
	if v.Offer != nil && len(v.Offer.Periods) > 0 {
		lead := v.Offer.Periods[0]
		p.label(money(lead.Total) + " / " + cycle(lead.Months))
		if lead.Original > lead.Total {
			parts := tr("原价    ") + money(lead.Original)
			if lead.Activity > 0 {
				parts += " · " + lead.Campaign
			}
			if lead.Member > 0 {
				parts += " · " + tr("会员折扣")
			}
			if lead.Coupon > 0 {
				parts += " · " + tr("已含券优惠")
			}
			p.note(parts)
		}
		if best := v.Offer.Lowest; best != nil {
			text := tr("折合月价") + " " + money(best.Monthly)
			if best.Months != lead.Months {
				text = cycle(best.Months) + " " + money(best.Total) + " · " + text
			}
			p.note(text)
		}
		return true
	}
	terms := a.periods(v.Plan)
	if len(terms) > 0 {
		for _, r := range v.Prices {
			if r.Months == terms[0] {
				p.label(tr("标价") + " " + money(r.Amount) + " / " + cycle(r.Months))
			}
		}
	}
	if v.Offer != nil && v.Offer.Blocked != "" {
		p.note(message(errors.New(v.Offer.Blocked)))
		return false
	}
	return len(terms) > 0
}
