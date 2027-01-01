package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

type periodChoice struct {
	name, caption, total, discount string
	selected, original             bool
}

func periodRow(months, selected int, q api.Quote) item {
	v := &periodChoice{
		name: cycle(months), total: money(q.Final + q.Credit),
		caption:  strings.ReplaceAll(tr("{0} / 月"), "{0}", money(q.Monthly)),
		selected: months == selected, original: months == 1 && q.DiscountBP > 0,
	}
	if v.original {
		v.caption = money(q.Original)
	}
	if q.DiscountBP > 0 {
		v.discount = fmt.Sprintf("−%g%%", float64(q.DiscountBP)/100)
	}
	// Also keep a complete plain-text label for native controls and accessibility.
	caption := v.caption
	if v.original {
		caption = tr("原价    ") + caption
	}
	label := v.name + "    " + caption + "    " + v.total
	if v.discount != "" {
		label += "    " + v.discount
	}
	return item{kind: "button", text: label, id: "period:" + strconv.Itoa(months), period: v}
}

type basket struct {
	Cart   api.Cart
	Quote  api.Quote
	Key    string
	Parent string
}

// A pending coupon is handled separately as an upcoming benefit.
func statusLabel(s string) string {
	switch s {
	case "paid":
		return tr("已支付")
	case "pending":
		return tr("待支付")
	case "canceled", "cancelled":
		return tr("已取消")
	case "available":
		return tr("可使用")
	case "expired":
		return tr("已失效")
	case "future":
		return tr("待生效")
	case "used":
		return tr("已使用")
	case "held", "reserved":
		return tr("已锁定")
	case "void":
		return tr("已作废")
	case "requested":
		return tr("审核中")
	case "declined":
		return tr("已退回")
	case "rejected":
		return tr("已拒绝")
	case "approved":
		return tr("已通过")
	default:
		return s
	}
}

func (a *app) store() page {
	p := a.frame(tr(fcStore))
	p.root = true
	a.announcementBanner(&p)
	p.shortcut = shortcut("coupons", tr("优惠券"))
	cards := 0
	for _, v := range a.overview.Store {
		if !v.Visible {
			continue
		}
		cards++
		first := len(p.rows)
		p.heading(localized(v.Name, v.NameEN))
		if v.Offer != nil {
			for _, x := range v.Offer.Periods {
				if x.Campaign == "" || x.Until <= time.Now().Unix() {
					continue
				}
				p.note(cycle(x.Months) + " · " + x.Campaign + " · " + tr("至 ") + date(x.Until))
				if x.Bonus != nil {
					p.note(tr("加赠") + " " + bonusLabel(*x.Bonus))
				}
			}
		}
		buy := a.showEstimate(&p, v)
		quota := strings.ReplaceAll(strings.ReplaceAll(size(v.Quota), ".00 ", " "), ".0 ", " ")
		p.metrics([3]string{tr("套餐流量"), tr("单设备带宽"), tr("设备数量")},
			[3]string{quota, speedLabel(v.Bandwidth), strings.ReplaceAll(tr("{0} 台"), "{0}", strconv.Itoa(v.Devices))})
		runs := a.overview.PlanText[v.Plan]
		if translated := a.overview.PlanTextEN[v.Plan]; useEnglish.Load() && len(translated) > 0 {
			runs = translated
		}
		if len(runs) != 0 {
			var text strings.Builder
			for _, r := range runs {
				text.WriteString(r.Text)
			}
			p.rows = append(p.rows, item{kind: "planText", text: text.String(), runs: runs})
		}
		if buy {
			if v.Offer != nil && len(v.Offer.Periods) > 1 {
				for _, next := range v.Offer.Periods[1:] {
					if next.Campaign != "" && next.Campaign != v.Offer.Periods[0].Campaign && next.Months > 0 {
						p.menu(next.Campaign, cycle(next.Months)+" · "+money(next.Total), "offer:"+strconv.Itoa(next.Months)+":"+v.Plan)
						break
					}
				}
			}
			p.primary(tr("立即购买"), "purchase:"+v.Plan)
		} else if v.Offer == nil || v.Offer.Blocked == "" {
			p.note(tr("此套餐暂无可用周期"))
		}
		for i := first; i < len(p.rows); i++ {
			p.rows[i].planCard = cards
		}
	}
	if cards == 0 {
		p.note(tr("暂无可购买的套餐"))
	}
	return p
}
func (a *app) coupons() page {
	p := a.frame(tr("优惠券"))
	p.backTo("store")
	for _, c := range a.overview.Coupons {
		status := yn(c.State == "pending", tr("待生效"), statusLabel(c.State))
		value := "−" + money(c.Discount.Value)
		if c.Discount.Type == "percent" {
			value = "−" + strconv.FormatFloat(float64(c.Discount.Value)/100, 'f', -1, 64) + "%"
		}
		p.heading(c.Title + "   ·   " + value + "   ·   " + status)
		note := tr("至 ") + date(c.Until)
		if c.Minimum > 0 {
			note += tr("    最低消费 ") + money(c.Minimum)
		}
		p.note(note + yn(c.FirstOnly, tr("    仅限首单"), ""))
		if c.Blocked != "" {
			p.note(tr("当前没有适用套餐或周期"))
			continue
		}
		if c.State == "available" {
			if len(c.Options) > 0 {
				for _, option := range c.Options {
					if option.Months <= 0 {
						continue
					}
					p.button(tr("去使用   ·   ")+a.planName(option.Plan)+" · "+cycle(option.Months), "applyCoupon:"+c.ID+":"+strconv.Itoa(option.Months)+":"+option.Plan)
				}
				continue
			}
			for _, v := range a.overview.Store {
				if (v.Visible || v.Plan == a.overview.Account.Plan && a.overview.Summary.Renew) && (c.Plan == "" || c.Plan == v.Plan) {
					p.button(tr("去使用   ·   ")+localized(v.Name, v.NameEN), "use:"+c.ID+":"+v.Plan)
				}
			}
		}
	}
	if len(a.overview.Coupons) == 0 {
		p.note(tr("暂无优惠券"))
	}
	return p
}
func (a *app) periods(id string) []int {
	var months []int
	for _, v := range a.overview.Store {
		if v.Plan == id {
			if v.Offer != nil && len(v.Offer.Periods) > 0 {
				for _, price := range v.Offer.Periods {
					if price.Months > 0 {
						months = append(months, price.Months)
					}
				}
				break
			}
			for _, price := range v.Prices {
				if price.Months > 0 {
					months = append(months, price.Months)
				}
			}
		}
	}
	sort.Ints(months)
	return months
}
func (a *app) estimate(cart api.Cart) (page, error) {
	parent := a.page
	switch parent {
	case "home", "profile", "coupons", "deposit", "wallet":
	default:
		parent = "store"
	}
	return a.estimateFrom(cart, parent)
}

// A period/coupon change or server re-quote replaces the same order screen.
func (a *app) estimateFrom(cart api.Cart, parent string) (page, error) {
	var q api.Quote
	options := a.periods(cart.Plan)
	if cart.Action == "purchase" && cart.Months == 0 && len(options) > 0 {
		cart.Months = options[0]
	}
	if e := a.call("quote", cart, &q); e != nil {
		return page{}, e
	}
	a.checkout = &basket{Cart: cart, Quote: q, Key: nonce(), Parent: parent}
	a.page = "checkout"
	p := a.frame(tr("确认订单"))
	p.backTo(parent)
	if cart.Action == "deposit" {
		p.heading(tr("钱包充值"))
	} else {
		p.heading(a.planName(cart.Plan))
		for _, v := range a.overview.Store {
			if v.Plan == cart.Plan {
				p.note(planBandwidth(v.Bandwidth))
				break
			}
		}
	}
	p.groupServiceRows(0)
	if cart.Action == "purchase" {
		p.heading(tr("选择周期"))
		periods := len(p.rows)
		for _, n := range options {
			v := q
			if n != cart.Months {
				alt := cart
				alt.Months = n
				v = api.Quote{}
				if e := a.call("quote", alt, &v); e != nil {
					p.note(cycle(n) + tr("   暂无有效报价"))
					continue
				}
			}
			p.rows = append(p.rows, periodRow(n, cart.Months, v))
		}
		p.groupServiceRows(periods)
		p.heading(tr("优惠券"))
		coupons := len(p.rows)
		p.button(yn(cart.Coupon == "", "✓   ", "")+tr("自动选择最优价格"), "coupon:")
		p.button(yn(cart.Coupon == "-", "✓   ", "")+tr("不使用优惠券"), "coupon:-")
		for _, v := range a.overview.Coupons {
			if v.State == "available" && v.Blocked == "" && (len(v.Options) == 0 || slices.Contains(v.Options, api.CouponOption{Plan: cart.Plan, Months: cart.Months})) {
				p.button(yn(cart.Coupon == v.ID && q.CouponID == v.ID, "✓   ", "")+v.Title, "coupon:"+v.ID)
			}
		}
		p.groupServiceRows(coupons)
	}
	amounts := len(p.rows)
	p.label(tr("订单类型") + "    " + orderType(q))
	if q.PreviousUntil > 0 {
		p.note(tr("原到期时间") + "    " + date(q.PreviousUntil))
	}
	if q.EstimatedUntil > 0 {
		p.note(tr("预计到期时间") + "    " + date(q.EstimatedUntil))
	}
	p.showPlanChange(q, "pending")
	p.label(yn(cart.Action == "deposit", tr("充值金额    "), tr("原价    ")) + money(q.Original))
	for _, line := range []struct {
		title string
		value int64
	}{{tr("活动 ") + q.Campaign, q.Activity}, {tr("会员折扣"), q.Member}, {tr("优惠券"), q.Coupon}, {tr("旧套餐折抵"), q.Credit}, {tr("余额抵扣"), q.Balance}} {
		if line.value > 0 {
			p.label(line.title + "    −" + money(line.value))
		}
	}
	if q.Bonus != nil {
		p.note(q.Campaign + " · " + tr("加赠") + " " + bonusLabel(*q.Bonus))
	}
	p.heading(tr("还需支付   ") + money(q.Payable))
	p.groupServiceRows(amounts)
	if q.Change == nil || q.Change.Method != "unverified" {
		p.rows = append(p.rows, quoteAction(q, time.Now()))
	}
	return p, nil
}
func quoteAction(q api.Quote, now time.Time) item {
	due := strings.Replace(tr("还需支付 {0}"), "{0}", money(q.Payable), 1)
	row := item{kind: "primary", id: "checkout", text: tr("提交订单") + " · " + due, quoteUntil: q.ValidUntil}
	if row.quoteExpired(now) {
		row.text = tr("刷新报价")
	}
	return row
}

func (r item) quoteExpired(now time.Time) bool {
	return r.id == "checkout" && r.quoteUntil <= now.Unix()
}

func (a *app) checkoutAction(op, arg string) (page, error) {
	b := a.checkout
	if b == nil || a.page != "checkout" {
		return page{}, errors.New("invalid_input")
	}
	if op == "period" || op == "coupon" {
		cart := b.Cart
		if op == "period" {
			cart.Months, _ = strconv.Atoi(arg)
		} else {
			cart.Coupon = arg
		}
		return a.estimateFrom(cart, b.Parent)
	}
	if b.Quote.Change != nil && b.Quote.Change.Method == "unverified" {
		return page{}, errors.New("invalid_input")
	}
	if b.Quote.ValidUntil <= time.Now().Unix() {
		// Do not submit an unseen replacement quote. Preserve the checkout
		// key in case a previous response for this cart was lost in transit.
		p, err := a.estimateFrom(b.Cart, b.Parent)
		if err == nil {
			a.checkout.Key = b.Key
			p.notice = tr("价格或优惠已变化，请核对后重新提交。")
		}
		return p, err
	}
	var o api.Order
	e := a.call("checkout", api.Checkout{Cart: b.Cart, Expected: b.Quote.Version, Expires: b.Quote.ValidUntil, Key: b.Key}, &o)
	if e != nil {
		if e.Error() == "reconfirm" || e.Error() == "coupon_ineligible" {
			cart := b.Cart
			if e.Error() == "coupon_ineligible" {
				cart.Coupon = ""
			}
			a.checkout = nil
			if err := a.refresh(); err != nil {
				return page{}, err
			}
			p, err := a.estimateFrom(cart, b.Parent)
			p.notice = tr("价格或优惠已变化，请核对后重新提交。")
			return p, err
		}
		return page{}, e
	}
	a.checkout = nil
	return a.open("orders")
}

func orderType(q api.Quote) string {
	k := q.Kind
	if k == "" {
		k = q.Action
	}
	switch k {
	case "first":
		return tr("首购")
	case "new":
		return tr("新购")
	case "renew":
		return tr("续费")
	case "change":
		return tr("变更")
	case "free":
		return tr("免费开通")
	case "reset":
		return tr("流量重置")
	case "deposit":
		return tr("钱包充值")
	}
	return tr("历史购买")
}

func (p *page) showPlanChange(q api.Quote, state string) {
	if q.Kind == "renew" && state == "pending" {
		p.note(yn(q.ResetOnRenew, tr("续费后，有效期从原到期日顺延，本期流量立即恢复满额。之后每月仍按原重置日恢复满额。"), tr("续费后，有效期从原到期日顺延，每月仍享有全额套餐流量。本期剩余流量不变，到下个重置日自动恢复满额。")))
	}
	d := q.Change
	if d == nil {
		return
	}
	p.label(tr("原套餐") + "    " + localized(d.Name, d.NameEN) + " · " + date(d.Expires))
	if state == "pending" {
		p.note(tr("完成后立即切换套餐，重新计算有效期和流量。"))
	}
	switch d.Method {
	case "none":
		p.note(tr("本次变更不参与折抵。"))
	case "unverified":
		p.note(tr("原套餐记录不完整，请先联系客服核对折抵。"))
	default:
		if p.section != "checkout" && d.Method == "combined" && d.PeriodEnd > 0 {
			p.note(tr("折抵可用流量") + "    " + size(d.Remaining) + " / " + size(d.Quota))
		}
		if p.section != "checkout" {
			p.note(tr("本期剩余价值") + "    " + money(d.Current))
		}
		if d.FutureMonths > 0 {
			p.note(tr("后续周期价值") + "    " + money(d.Future))
		}
	}
	if q.Returned > 0 && (state == "pending" || state == "paid") {
		p.label(yn(state == "paid", tr("已退回钱包"), tr("完成后退回钱包")) + "    " + money(q.Returned))
	}
	if d.Forfeited > 0 {
		p.label(tr("超出部分不退还") + "    " + money(d.Forfeited))
	}
}

func speedLabel(speed int) string {
	if speed > 0 {
		return strconv.Itoa(speed) + " Mbps"
	}
	return tr("不限速")
}

func planBandwidth(speed int) string {
	return tr("单设备带宽") + "    " + speedLabel(speed)
}
