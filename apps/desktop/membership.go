package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/client"
)

func (a *app) choiceName() string {
	if a.group != "" {
		for _, g := range a.overview.Network.Groups {
			if g.ID == a.group {
				return tr(fcGroup) + " · " + groupName(g)
			}
		}
		if a.status.PreferredName != "" && a.status.PreferredName != a.group {
			return tr(fcGroup) + " · " + a.status.PreferredName
		}
		return tr(fcGroup)
	}
	if a.selected != "" {
		for _, l := range a.overview.Network.Lines {
			if a.selected == l.ID {
				return tr(fcFixed) + " · " + l.Name
			}
		}
		if name := a.status.PreferredName; name != "" && name != a.selected && a.selected == a.status.PreferredLine {
			return tr(fcFixed) + " · " + name
		}
		return tr(fcFixed)
	}
	return tr(fcAuto)
}

// Both home and account meters fill as data is used. Never round the
// remaining percentage and subtract it from 100 (1 byte would show as 1%).
func usageMeter(quota, used int64) (int64, int) {
	if quota <= 0 {
		return 0, 0
	}
	billed := min(quota, max(int64(0), used))
	return quota - billed, int(100 * float64(billed) / float64(quota))
}

func resetCaption(now time.Time, reset, expiry int64) string {
	if reset <= now.Unix() || reset >= expiry {
		return ""
	}
	// Count local calendar dates, including the day after a clock change.
	day := func(t time.Time) time.Time {
		y, m, d := t.In(now.Location()).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	days := int(day(time.Unix(reset, 0)).Sub(day(now)) / (24 * time.Hour))
	if days == 0 {
		return tr("今天重置流量")
	}
	return strings.ReplaceAll(tr("{0} 天后重置流量"), "{0}", strconv.Itoa(days))
}

func (a *app) planCard(p *page, showActions bool) {
	o := a.overview
	x, s := o.Account, o.Summary
	if x.Expires <= 0 || x.Plan == "未开通" {
		p.heading(tr("尚未开通套餐"))
		if !a.status.Remote.HideStore {
			p.primary(tr(fcPlans), "store")
		}
		return
	}
	p.heading(a.planName(x.Plan))
	if x.Expires > time.Now().Unix() && !s.Active {
		// Older servers provided the product but no summary.
		s.Days = max(0, (x.Expires-time.Now().Unix()+86399)/86400)
		for _, v := range o.Store {
			if v.Plan == x.Plan {
				s.Renew = v.Renewable
			}
		}
		s.Active = true
	}
	left, percent := usageMeter(x.Quota, x.Used)
	expiry := time.Unix(x.Expires, 0).Format("2006/01/02 15:04")
	if x.Expires == 253402271999 {
		p.label(tr("长期有效"))
	} else if s.Active {
		p.label(strings.ReplaceAll(tr("{0} 到期"), "{0}", expiry) + " · " + fmt.Sprintf(tr("剩余 %d 天"), s.Days))
		if caption := resetCaption(time.Now(), x.ResetAt, x.Expires); caption != "" {
			p.note(caption)
		}
	} else {
		p.label(tr("套餐已到期") + " · " + expiry)
	}
	if x.Quota > 0 {
		p.add("progress", tr("已用流量"), "", strconv.Itoa(percent))
		volume := strings.NewReplacer("{0}", size(max(0, x.Used)), "{1}", size(x.Quota)).Replace(tr("已用流量 {0} / 总流量 {1}"))
		p.label(volume + "    " + strconv.Itoa(percent) + "%")
	}
	if showActions {
		detail := planBandwidth(x.Bandwidth)
		if x.Quota > 0 {
			detail = tr("剩余流量") + " " + size(left) + " · " + detail
		}
		p.note(detail)
	}
	if !showActions && (s.Renew || o.CanAdvance) {
		return
	}
	switch {
	case s.Renew && o.CanAdvance:
		p.add("primary", tr("续费套餐"), "purchase:"+x.Plan, "pair-left")
		p.add("button", tr("开启新周期"), "advance", "pair-right")
	case s.Renew:
		p.primary(tr("续费套餐"), "purchase:"+x.Plan)
	case o.CanAdvance:
		p.primary(tr("开启新周期"), "advance")
	case !s.Active && !a.status.Remote.HideStore:
		p.primary(tr(fcPlans), "store")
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
	return a.connectionHelp(err)
}

// Only route and entitlement issues belong here. Keep session, update and
// platform errors in their existing handlers.
func (a *app) connectionHelp(err error) (page, error) {
	p := a.frame(a.choiceName() + " · " + tr("连接失败"))
	p.err = true
	if err.Error() == "group_empty" && a.group != "" {
		p.label(a.groupProblem())
	} else {
		p.label(message(err))
	}
	switch err.Error() {
	case "device_limit", "remove_devices_first":
		p.primary(tr(fcDevices), "devices")
	case "no_plan", "expired", "quota_exhausted":
		if !a.status.Remote.HideStore {
			p.primary(tr(fcPlans), "store")
		}
	case "no_authorized_line", "no_access", "no_line", "temporarily_unavailable":
		if a.status.Remote.Features.Support {
			p.button(tr(fcSupport), "support")
		}
	case "manual_only", "group_empty":
		p.primary(tr(fcRoutes), "lines")
	case "group_unreachable", "unavailable", "network_unavailable", "timeout":
		p.primary(yn(a.group == "", tr("重试"), tr("重试当前分组")), "connect")
		p.button(tr(fcRoutes), "lines")
	default:
		return page{}, err
	}
	if a.group != "" && !client.RouteDirectory(a.overview.Network).ManualOnly &&
		(err.Error() == "group_empty" || err.Error() == "group_unreachable") {
		p.button(tr(fcAuto), "global")
	}
	p.button(tr("刷新账户"), "home")
	for _, row := range p.rows {
		if row.id != "" {
			p.focus = row.id
			break
		}
	}
	a.page, p.section = "home", "home"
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
	if v.Offer != nil && v.Offer.Blocked == "" && len(v.Offer.Periods) > 0 {
		lead := v.Offer.Periods[0]
		p.add("label", money(lead.Total)+" / "+cycle(lead.Months), "", "plan-cost")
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
				p.add("label", tr("标价")+" "+money(r.Amount)+" / "+cycle(r.Months), "", "plan-cost")
			}
		}
	}
	if v.Offer != nil && v.Offer.Blocked != "" {
		p.note(message(errors.New(v.Offer.Blocked)))
		return false
	}
	return len(terms) > 0
}
