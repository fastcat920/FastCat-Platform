package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"fastcat.local/platform/api"
)

type orderFeed struct {
	rows     []api.Order
	limit    int
	more     bool
	current  api.Order
	methods  []receiptMethod
	choice   int
	checkout string
}
type receiptMethod struct {
	Channel, Name string
	Revision      int64
}
type receiptLabels struct{ plan, period, number, status, tone, description string }

func receiptSummary(order api.Order) receiptLabels {
	q := order.Quote
	info := receiptLabels{number: order.Number, plan: localized(q.PlanName, q.PlanNameEN), period: cycle(q.Months)}
	if info.number == "" {
		info.number = order.ID
	}
	if info.plan == "" {
		info.plan = tr("未知套餐")
	}
	switch q.Months {
	case 6:
		info.period = serviceText("半年付")
	case 24:
		info.period = tr("两年付")
	case 36:
		info.period = tr("三年付")
	}
	if q.Action == "deposit" {
		info.plan = serviceText("余额充值")
		info.period = serviceText("充值")
	}
	switch order.State {
	case "pending":
		info.status, info.tone, info.description = serviceText("待支付"), "warning", serviceText("选择支付方式")
	case "paid":
		info.status, info.tone, info.description = tr("已完成"), "success", tr("支付完成！")
	case "expired":
		info.status, info.tone, info.description = tr("已过期"), "failure", tr("订单已过期")
	case "cancelled":
		info.status, info.tone, info.description = tr("已取消"), "failure", tr("支付已取消")
	default:
		info.status, info.tone = statusLabel(order.State), "muted"
	}
	return info
}

func (a *app) moreOrders(appendPage bool) (page, error) {
	feed := &a.orderList
	if !appendPage {
		var first []api.Order
		if err := a.call("orders", nil, &first); err != nil {
			return page{}, err
		}
		*feed = orderFeed{rows: first, more: len(first) == 100}
	} else if feed.limit == len(feed.rows) && feed.more && feed.limit != 0 {
		var older []api.Order
		if err := a.call("olderOrders", map[string]string{"id": feed.rows[feed.limit-1].ID}, &older); err != nil {
			return page{keep: true}, err
		}
		known := make(map[string]bool, len(feed.rows))
		for _, row := range feed.rows {
			known[row.ID] = true
		}
		for _, row := range older {
			if row.ID != "" && !known[row.ID] {
				feed.rows = append(feed.rows, row)
				known[row.ID] = true
			}
		}
		feed.more = len(older) == 100 && len(feed.rows) > feed.limit
	}
	feed.limit = min(feed.limit+10, len(feed.rows))
	p := a.orderCards()
	p.preserveScroll = appendPage
	return p, nil
}

func (a *app) orderCards() page {
	p := a.servicePage(tr(fcOrders), "profile")
	p.recordRefresh("orders")
	data := &a.orderList
	if len(data.rows) == 0 {
		p.emptyRecords("receipt_long_outlined", tr("暂无订单记录"))
	}
	for _, v := range data.rows[:data.limit] {
		info := receiptSummary(v)
		text := recordColumn(6, recordText(info.plan, 14, 500, ""),
			recordRow(4, recordIcon("access_time_outlined", 14, "muted"), recordText(info.period, 12, 400, "muted")),
			recordText(serviceTime(v.Created), 12, 400, "muted"),
			recordText(serviceText("订单号")+": "+info.number, 12, 400, "muted")).flex()
		status := recordColumn(5, recordPill(info.status, info.tone, 3).aligned("end"), recordText(money(v.Quote.Payable), 14, 500, "accent").noWrap().aligned("end"))
		row := recordRow(12, text, status, recordIcon("chevron_right", 24, "muted"))
		row.top = true
		row.kind = "order"
		start := len(p.rows)
		p.record("receipt:"+v.ID, row)
		p.recordGroup(start, 14, 0)
	}
	if data.more || data.limit < len(data.rows) {
		p.nextRecords = "moreOrders"
	}
	return p
}
func (a *app) loadReceipt(id string) (page, error) {
	var order api.Order
	args := map[string]string{"id": id}
	if err := a.call("order", args, &order); err != nil {
		return page{keep: true}, err
	}
	if order.ID != id || id == "" {
		return page{keep: true}, errors.New("not_found")
	}
	var options []receiptMethod
	if order.State == "pending" && order.Quote.Payable > 0 && !a.lab {
		if err := a.call("paymentMethods", args, &options); err != nil {
			return page{keep: true}, err
		}
	}
	return a.showReceipt(order, options), nil
}

// Keep the detail and its parent in sync even if the next GET is offline.
func (a *app) showReceipt(order api.Order, options []receiptMethod) page {
	id := order.ID
	d := &a.orderList
	choice := 0
	if d.current.ID == id && d.choice >= 0 && d.choice < len(d.methods) {
		choice = max(slices.Index(options, d.methods[d.choice]), 0)
	}
	d.current, d.methods, d.choice, d.checkout = order, options, choice, ""
	for i, row := range d.rows {
		if row.ID == id {
			d.rows[i] = order
			break
		}
	}
	a.page = "receipt"
	return a.orderReceipt()
}
func (a *app) receiptAction(op, arg string) (page, error) {
	bad := errors.New("invalid_input")
	hold := page{keep: true}
	if !a.status.Logged {
		return hold, bad
	}
	d := &a.orderList
	if op == "receipt" && a.page == "orders" {
		if !slices.ContainsFunc(d.rows[:d.limit], func(v api.Order) bool { return v.ID == arg }) {
			return hold, bad
		}
		return a.loadReceipt(arg)
	}
	if op == "receiptBack" && a.page == "confirm" && a.confirm != nil && a.confirm.op == "cancel" {
		a.confirm = nil
		a.page = "receipt"
	}
	if a.page != "receipt" || d.current.ID == "" {
		return hold, bad
	}
	id := d.current.ID
	switch op {
	case "receiptBack":
		return a.orderReceipt(), nil
	case "orderList":
		a.page = "orders"
		return a.orderCards(), nil
	case "receiptRefresh":
		return a.loadReceipt(id)
	}
	if d.current.State != "pending" {
		return hold, bad
	}
	switch op {
	case "receiptCancel":
		p := a.confirmAction(tr("要取消订单吗？"), "", "receiptBack", "cancel", map[string]string{"id": id})
		p.rows[1].text = tr("取消订单")
		p.rows[2].text = tr("保留订单")
		return p, nil
	case "receiptMethod":
		index, err := strconv.Atoi(arg)
		if d.checkout != "" || err != nil || index < 0 || index >= len(d.methods) {
			return hold, bad
		}
		d.choice = index
		p := a.orderReceipt()
		p.preserveScroll = true
		return p, nil
	case "receiptOpen":
		return hold, site(d.checkout)
	case "receiptPay":
		if d.checkout != "" {
			return hold, bad
		}
		request := map[string]any{"id": id}
		if !a.lab && d.current.Quote.Payable > 0 {
			if d.choice < 0 || d.choice >= len(d.methods) {
				return hold, bad
			}
			m := d.methods[d.choice]
			request["channel"] = m.Channel
			request["revision"] = m.Revision
		}
		var result api.Order
		if err := a.call("pay", request, &result); err != nil {
			return hold, err
		}
		if result.ID == id && result.State == "paid" {
			return a.showReceipt(result, nil), nil
		}
		if result.ID == id && result.State == "pending" && validHTTPSLink(result.CheckoutURL) {
			d.checkout = result.CheckoutURL
			p := a.orderReceipt()
			p.preserveScroll = true
			return p, nil
		}
		return a.loadReceipt(id)
	}
	return hold, bad
}
func quotaText(b int64) string {
	if b <= 0 {
		return "—"
	}
	if b%(1<<30) == 0 {
		return fmt.Sprintf("%d GB", b>>30)
	}
	return serviceBytes(b)
}
func (a *app) orderReceipt() page {
	d := &a.orderList
	order := d.current
	info := receiptSummary(order)
	q := order.Quote
	pending := order.State == "pending"
	deposit := q.Action == "deposit"
	p := a.servicePage(tr("订单详情"), "orderList")
	p.recordRefresh("receiptRefresh")
	line := func(name, value, tone string, strong, total bool) recordPart {
		return recordRow(12, recordText(name, ynWeight(total, 14, 12), 500, "").flex(),
			recordText(value, ynWeight(total, 18, ynWeight(strong, 14, 12)), ynWeight(strong, 700, 600), tone).aligned("end").flex())
	}
	p.recordSection(tr("商品信息"))
	start := len(p.rows)
	p.record("", line(tr("套餐名称"), info.plan, "value", false, false))
	p.record("", line(tr("周期"), info.period, "value", false, false))
	if !deposit {
		p.record("", line(tr("流量"), quotaText(q.PlanQuota), "value", false, false))
	}
	p.recordGroup(start, 16, 12)
	p.recordSection(tr("订单信息"))
	start = len(p.rows)
	act := p.recordWithAction(line(serviceText("订单号"), info.number, "value", false, false), tr("复制订单号"), "copy", "accent", "copy:order")
	act.detail = info.number
	p.record("", line(tr("创建时间"), serviceTime(order.Created), "value", false, false))
	original := money(q.Original)
	if q.Original == 0 && (q.Payable > 0 || q.Balance > 0 || q.Final > 0) {
		original = tr("原价未记录")
	}
	p.record("", line(yn(deposit, serviceText("充值金额"), serviceText("套餐原价")), original, "amount", true, false))
	if deposit {
		p.record("", line(tr("到账金额"), money(q.Final), "success", true, false))
	}
	for _, v := range []struct {
		name  string
		value int64
	}{{tr("限时优惠"), q.Activity}, {tr("旧套餐抵扣"), q.Credit}, {tr("优惠券优惠"), q.Coupon}, {tr("会员等级优惠"), q.Member}} {
		if v.value > 0 {
			p.record("", line(v.name, "−"+money(v.value), "success", false, false))
		}
	}
	if order.Refunded > 0 {
		p.record("", line(tr("退款金额"), "+"+money(order.Refunded), "refund", false, false))
	}
	if q.Returned > 0 {
		p.record("", line(tr("退回余额"), "+"+money(q.Returned), "refund", false, false))
	}
	if q.Balance > 0 {
		p.record("", line(serviceText("余额抵扣"), "−"+money(q.Balance), "amount", true, false))
	}
	p.record("", recordPart{kind: "divider", minH: 1})
	p.record("", line(yn(pending, tr("还需支付"), yn(order.State == "paid", tr("实际支付"), tr("应付金额"))), money(q.Payable), "amount", true, true))
	p.recordGroup(start, 16, 12)
	p.recordSection(tr("订单状态"))
	start = len(p.rows)
	statusIcon := yn(order.State == "paid", "complete", yn(pending, "clock", "rejected"))
	p.record("", recordRow(18, recordIcon(statusIcon, 34, info.tone), recordColumn(6,
		recordText(info.status, 16, 700, info.tone), recordText(info.description, 14, 400, "muted")).flex()))
	p.recordGroup(start, 16, 0)
	if !pending {
		return p
	}
	needsMethod := q.Payable > 0 && !a.lab
	if needsMethod {
		p.recordSection(tr("支付方式"))
		start = len(p.rows)
		if len(d.methods) == 0 {
			p.record("", recordText(tr("暂无可用支付方式"), 14, 400, "muted"))
		}
		for i, method := range d.methods {
			selected := i == d.choice
			choice := recordRow(12, recordIcon(yn(selected, "complete", "circle"), 20, yn(selected, "accent", "muted")), recordText(method.Name, 16, 400, "").flex()).padded(12, 4).atLeast(0, 52)
			choice.outline = yn(selected, "accent", "border")
			choice.radius = 12
			if selected {
				choice.fill = "selection"
			}
			row := p.record("receiptMethod:"+strconv.Itoa(i), choice)
			row.disabled = d.checkout != ""
			if selected {
				row.text = tr("已选择") + " · " + row.text
			}
		}
		p.recordGroup(start, 16, 12)
	}
	if d.checkout != "" {
		p.qr(d.checkout)
		p.button(tr("打开收银台"), "receiptOpen")
	} else {
		p.primary(yn(a.lab, tr("模拟支付"), yn(needsMethod, tr("立即支付"), tr("余额支付"))), "receiptPay")
		p.rows[len(p.rows)-1].disabled = needsMethod && len(d.methods) == 0
	}
	p.button(tr("我已支付，检查结果"), "receiptRefresh")
	p.button(tr("取消订单"), "receiptCancel")
	return p
}
