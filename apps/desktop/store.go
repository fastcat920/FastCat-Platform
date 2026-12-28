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

type basket struct {
	Cart  api.Cart
	Quote api.Quote
	Key   string
}

func statusLabel(s string) string {
	m := map[string]string{"void": tr("已作废"), "paid": tr("已支付"), "pending": tr("待处理"), "canceled": tr("已取消"), "cancelled": tr("已取消"), "available": tr("可使用"), "expired": tr("已过期"), "future": tr("待生效"), "used": tr("已使用"), "held": tr("已锁定"), "reserved": tr("已锁定"), "requested": tr("待审核"), "declined": tr("已拒绝"), "approved": tr("已通过"), "rejected": tr("已拒绝")}
	if v := m[s]; v != "" {
		return v
	}
	return s
}
func (a *app) store() page {
	p := a.frame(tr(fcStore))
	a.announcementBanner(&p)
	p.shortcut = item{kind: "button", text: tr("优惠券"), id: "coupons"}
	p.button(tr(fcOrders), "orders")
	seen := false
	for _, v := range a.overview.Store {
		if !v.Visible {
			continue
		}
		seen = true
		p.heading(v.Name)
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
		p.label(fmt.Sprintf(tr("%s / 月    ·    %d 台设备"), size(v.Quota), v.Devices))
		if runs := a.overview.PlanText[v.Plan]; len(runs) != 0 {
			var text strings.Builder
			for _, r := range runs {
				text.WriteString(r.Text)
			}
			p.rows = append(p.rows, item{kind: "planText", text: text.String(), runs: runs})
		}
		if buy {
			p.primary(tr("立即购买"), "purchase:"+v.Plan)
		}
	}
	if !seen {
		p.note(tr("暂无可购套餐"))
	}
	return p
}
func (a *app) coupons() page {
	p := a.frame(tr("优惠券"))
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
					p.button(tr("去使用   ·   ")+v.Name, "use:"+c.ID+":"+v.Plan)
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
	var q api.Quote
	options := a.periods(cart.Plan)
	if cart.Action == "purchase" && cart.Months == 0 && len(options) > 0 {
		cart.Months = options[0]
	}
	if e := a.call("quote", cart, &q); e != nil {
		return page{}, e
	}
	a.checkout = &basket{cart, q, nonce()}
	a.page = "checkout"
	p := a.frame(tr("确认订单"))
	if cart.Action == "deposit" {
		p.heading(tr("钱包充值"))
	} else {
		p.heading(a.planName(cart.Plan))
	}
	if cart.Action == "purchase" {
		p.note(tr("选择周期"))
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
			price := cycle(n) + "     " + money(v.Final+v.Credit)
			if n > options[0] {
				price += tr("     折合 ") + money(v.Monthly) + tr("/月")
			}
			if v.DiscountBP > 0 {
				price += fmt.Sprintf("      −%.1f%%", float64(v.DiscountBP)/100)
			}
			if n == cart.Months {
				p.label("✓   " + price)
			} else {
				p.button(price, "period:"+strconv.Itoa(n))
			}
		}
		p.note(tr("优惠券"))
		p.button(tr("自动选择最优价格"), "coupon:")
		p.button(tr("不使用优惠券"), "coupon:-")
		for _, v := range a.overview.Coupons {
			if v.State == "available" && v.Blocked == "" && (len(v.Options) == 0 || slices.Contains(v.Options, api.CouponOption{Plan: cart.Plan, Months: cart.Months})) {
				p.button(yn(q.CouponID == v.ID, "✓   ", "")+v.Title, "coupon:"+v.ID)
			}
		}
	}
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
	if q.Change == nil || q.Change.Method != "unverified" {
		p.primary(tr("提交订单"), "checkout")
	}
	return p, nil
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
		return a.estimate(cart)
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
			p, err := a.estimate(cart)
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
	p.label(tr("原套餐") + "    " + d.Name + " · " + date(d.Expires))
	if state == "pending" {
		p.note(tr("完成后立即切换套餐，重新计算有效期和流量。"))
	}
	switch d.Method {
	case "none":
		p.note(tr("本次变更不参与折抵。"))
	case "unverified":
		p.note(tr("原套餐记录不完整，请先联系客服核对折抵。"))
	default:
		if d.Method == "combined" && d.PeriodEnd > 0 {
			p.note(tr("折抵可用流量") + "    " + size(d.Remaining) + " / " + size(d.Quota))
		}
		p.note(tr("本期剩余价值") + "    " + money(d.Current))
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
