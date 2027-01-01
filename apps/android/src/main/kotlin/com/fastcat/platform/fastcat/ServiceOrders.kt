package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.graphics.Canvas
import android.graphics.Paint
import android.net.Uri
import android.view.Gravity
import android.view.View
import android.widget.*
import org.json.JSONObject

internal class OrderSummary(val row: JSONObject) {
    val id = row.optString("id")
    val number = row.optString("order_no").ifBlank { id }
    val quote = row.part("quote")
    val deposit = quote.optString("action") == "deposit"
    val plan =
        if (deposit) serviceText("余额充值") else quote.localized("plan_name").ifBlank { tr("未知套餐") }
    val period =
        if (deposit) serviceText("充值")
        else
            when (val months = quote.optInt("months")) {
                6 -> serviceText("半年付")
                24 -> tr("两年付")
                36 -> tr("三年付")
                else -> cycle(months)
            }
    val state = row.optString("state")
    val pending = state == "pending"
    val paid = state == "paid"
    val status =
        when (state) {
            "paid" -> tr("已完成")
            "expired" -> tr("已过期")
            "pending" -> serviceText("待支付")
            else -> stateLabel(state)
        }
    val message =
        when (state) {
            "paid" -> tr("支付完成！")
            "pending" -> serviceText("选择支付方式")
            "expired" -> tr("订单已过期")
            "cancelled" -> tr("支付已取消")
            else -> ""
        }
    val created = serviceDate(row.optLong("created"))
    val payable = money(quote.optLong("payable"))
    val original =
        if (
            !quote.has("original") ||
                quote.optLong("original") == 0L &&
                    listOf("payable", "balance", "final").any { quote.optLong(it) > 0 }
        )
            tr("原价未记录")
        else money(quote.optLong("original"))
}

private fun MainActivity.orderTint(info: OrderSummary) =
    if (info.paid) serviceSuccess else if (info.pending) serviceWarning else serviceError

private fun View.scrollParent(): ScrollView? {
    var host = parent
    while (host != null) {
        if (host is ScrollView) return host
        host = host.parent
    }
    return null
}

internal fun MainActivity.serviceOrders() = OrderFeed(this).open()

// Keep only a read snapshot and the scroll position while viewing a receipt.
// Re-query a pending item when returning, without replaying a purchase.
private class OrderFeed(private val owner: MainActivity) {
    private val orders = mutableListOf<JSONObject>()
    private var more = false
    private var visible = 0
    private var offset = 0

    fun open(returning: OrderSummary? = null) {
        owner.serviceForm(tr("订单记录"), refresh = { owner.serviceOrders() }) {
            val content = this
            fun render(page: LinearLayout, start: Int, amount: Int) {
                visible = minOf(orders.size, start + amount)
                val tail = page.slot(context.stack())
                // The first page stays small. Subsequent pages are appended only
                // at the bottom so the user can leave during a network read.
                for (index in start until visible) {
                    val row = tail.slot(context.stack())
                    fun show(data: JSONObject) {
                        val info = OrderSummary(data)
                        row.removeAllViews()
                        owner.orderRow(row, info, index == 0) {
                            offset = content.scrollParent()?.scrollY ?: 0
                            owner.receipt(info.id, this@OrderFeed, info)
                        }
                    }
                    val entry = orders[index]
                    show(entry)
                    if (returning?.pending == true && entry.optString("id") == returning.id) {
                        val anchor = tail.slot(context.stack())
                        owner.menuContent(anchor, "order", obj("id" to returning.id)) { updated ->
                            if (updated.optString("id") == returning.id) {
                                orders[index] = updated
                                show(updated)
                                if (updated.optString("state") == "paid") owner.refresh()
                            }
                        }
                    }
                }
                if (start == 0 && offset > 0)
                    tail.post {
                        if (tail.isAttachedToWindow) tail.scrollParent()?.scrollTo(0, offset)
                    }
                if (visible < orders.size || more)
                    content.onServiceEnd {
                        val next = visible
                        if (next < orders.size) render(content, next, 10)
                        else {
                            val args = obj("id" to orders.last().getString("id"))
                            owner.menuContent(content, "olderOrders", args) { result ->
                                val batch = result.list()
                                more = batch.size == 100
                                orders.addAll(batch)
                                if (batch.isNotEmpty()) render(this, next, 10)
                            }
                        }
                    }
            }
            if (orders.isNotEmpty()) render(this, 0, maxOf(visible, 10))
            else
                owner.menuContent(this, "orders") { result ->
                    orders.addAll(result.list())
                    more = orders.size == 100
                    if (orders.isEmpty()) serviceEmpty("receipt_long_outlined", tr("暂无订单记录"))
                    else render(this, 0, 10)
                }
        }
    }
}

private fun MainActivity.orderRow(
    parent: LinearLayout,
    info: OrderSummary,
    first: Boolean,
    open: () -> Unit,
) {
    parent.serviceCard(if (first) 0 else 12, 14) {
        row {
            gravity = Gravity.TOP
            val infoColumn = stack()
            infoColumn.txt(info.plan, 14, bold = true)
            infoColumn.row(6) {
                glyph("access_time_outlined", 14, hint)
                gap(4)
                slot(label(info.period, 12, hint), AUTO)
            }
            val date = infoColumn.txt(info.created, 12, hint, 6)
            infoColumn.txt(serviceText("订单号") + ": " + info.number, 12, hint, 6)
            val minWidth = kotlin.math.ceil(date.paint.measureText(info.created)).toInt()
            val group = slot(ServiceColumns(context, minWidth), 0, AUTO, 1f)
            group.slot(infoColumn)
            group.slot(
                stack().apply {
                    gravity = Gravity.END
                    val pill = servicePill(info.status, orderTint(info))
                    // Reserve room for a pending order even on completed rows.
                    // Switching the state must not move the amount to a new line.
                    minimumWidth =
                        pill.paddingLeft +
                            pill.paddingRight +
                            kotlin.math.ceil(pill.paint.measureText(serviceText("待支付"))).toInt()
                    slot(label(info.payable, 14, serviceInk, true), AUTO, top = 5)
                },
                AUTO,
            )
            gap(12)
            glyph("chevron_right", 24, hint)
        }
        serviceTap(24, open)
    }
}

internal fun orderQuota(bytes: Long): String {
    val gb = 1L shl 30
    return when {
        bytes <= 0 -> "—"
        bytes % gb == 0L -> (bytes / gb).toString() + " GB"
        else -> serviceTraffic(bytes)
    }
}

private class ReceiptState(
    context: android.content.Context,
    private val info: OrderSummary,
    color: Int,
) : View(context) {
    private val mark =
        Paint(Paint.ANTI_ALIAS_FLAG).apply {
            this.color = color
            strokeWidth = 2.4f
            strokeCap = Paint.Cap.ROUND
        }

    init {
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        canvas.save()
        canvas.scale(width / 34f, height / 34f)
        mark.style = if (info.paid) Paint.Style.FILL else Paint.Style.STROKE
        canvas.drawCircle(17f, 17f, if (info.paid) 16.5f else 15.5f, mark)
        if (info.paid) {
            val fill = mark.color
            mark.color = context.serviceSurface
            canvas.drawLine(10f, 17f, 15f, 22f, mark)
            canvas.drawLine(15f, 22f, 24f, 12f, mark)
            mark.color = fill
        } else if (info.pending) {
            canvas.drawLine(17f, 7f, 17f, 17f, mark)
            canvas.drawLine(17f, 17f, 24f, 17f, mark)
        } else {
            canvas.drawLine(11f, 11f, 23f, 23f, mark)
            canvas.drawLine(11f, 23f, 23f, 11f, mark)
        }
        canvas.restore()
    }
}

private fun LinearLayout.receiptLine(
    title: String,
    value: String,
    color: Int? = null,
    total: Boolean = false,
    prominent: Boolean = false,
    copy: (() -> Unit)? = null,
) {
    row(if (childCount == 0) 0 else 12) {
        slot(context.label(title, if (total) 14 else 12, bold = true), 0, AUTO, .39f)
        gap(10)
        slot(
            context
                .label(
                    value,
                    if (total) 18 else if (prominent) 14 else 12,
                    color ?: context.tone("#7A000000", "#7AFFFFFF"),
                    true,
                )
                .apply { gravity = Gravity.END },
            0,
            AUTO,
            .61f,
        )
        if (copy != null) {
            gap(6)
            slot(
                context.serviceIcon("copy", 15, context.serviceInk, 44).apply {
                    contentDescription = tr("复制订单号")
                    importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
                    serviceTap(22, copy)
                },
                context.dp(44),
                context.dp(44),
            )
        }
    }
}

private fun MainActivity.receipt(id: String, feed: OrderFeed, previous: OrderSummary) {
    val args = obj("id" to id)
    val session = alertSession
    fun reload() = receipt(id, feed, previous)
    serviceForm(tr("订单详情"), parentPage = { feed.open(previous) }, refresh = { reload() }) {
        menuContent(this, "order", args) { data ->
            if (data.optString("id") != id) return@menuContent
            val info = OrderSummary(data)
            val quote = info.quote
            val color = orderTint(info)
            val amountInk = if (dark) android.graphics.Color.WHITE else serviceInk
            val refundInk = tone("#2196F3", "#42A5F5")
            serviceSection(tr("商品信息"), 0)
            serviceCard(10) {
                receiptLine(tr("套餐名称"), info.plan)
                receiptLine(tr("周期"), info.period)
                if (!info.deposit) receiptLine(tr("流量"), orderQuota(quote.optLong("plan_quota")))
            }
            serviceSection(tr("订单信息"))
            serviceCard(10) {
                receiptLine(
                    serviceText("订单号"),
                    info.number,
                    copy = { copy(serviceText("订单号"), info.number, FCInteraction.order) },
                )
                receiptLine(tr("创建时间"), info.created)
                receiptLine(
                    if (info.deposit) serviceText("充值金额") else serviceText("套餐原价"),
                    info.original,
                    amountInk,
                    prominent = true,
                )
                if (info.deposit)
                    receiptLine(
                        tr("到账金额"),
                        money(quote.optLong("final")),
                        serviceSuccess,
                        prominent = true,
                    )
                fun adjustment(key: String, title: String) {
                    if (quote.optLong(key) > 0)
                        receiptLine(title, "−" + money(quote.optLong(key)), serviceSuccess)
                }
                adjustment("activity", tr("限时优惠"))
                adjustment("credit", tr("旧套餐抵扣"))
                adjustment("coupon", tr("优惠券优惠"))
                adjustment("member", tr("会员等级优惠"))
                if (data.optLong("refunded") > 0)
                    receiptLine(tr("退款金额"), "+" + money(data.optLong("refunded")), refundInk)
                if (quote.optLong("returned") > 0)
                    receiptLine(tr("退回余额"), "+" + money(quote.optLong("returned")), refundInk)
                if (quote.optLong("balance") > 0)
                    receiptLine(
                        serviceText("余额抵扣"),
                        "−" + money(quote.optLong("balance")),
                        amountInk,
                        prominent = true,
                    )
                slot(View(context).apply { setBackgroundColor(line) }, FILL, 1, top = 12)
                receiptLine(
                    if (info.pending) tr("还需支付") else if (info.paid) tr("实际支付") else tr("应付金额"),
                    info.payable,
                    amountInk,
                    total = true,
                )
            }
            serviceSection(tr("订单状态"))
            serviceCard(10) {
                row {
                    slot(ReceiptState(context, info, color), dp(34), dp(34))
                    gap(18)
                    slot(
                        stack().apply {
                            txt(info.status, 16, color, bold = true)
                            if (info.message.isNotEmpty()) txt(info.message, 14, hint, 6)
                        },
                        0,
                        AUTO,
                        1f,
                    )
                }
            }
            if (!info.pending) return@menuContent
            val body = this
            val page = modal
            fun current() =
                page === modal &&
                    body.isAttachedToWindow &&
                    session == alertSession &&
                    logged &&
                    !mandatory
            val choices = slot(stack())
            val action = slot(stack())
            fun showPay(methods: List<JSONObject>) {
                var selected = methods.firstOrNull()
                if (!Core.lab && quote.optLong("payable") > 0) {
                    choices.serviceSection(tr("支付方式"))
                    choices.serviceCard(10) {
                        val rows = this
                        fun update() {
                            rows.removeAllViews()
                            if (methods.isEmpty()) txt(tr("暂无可用支付方式"), 14, hint)
                            methods.forEach { method ->
                                rows.row(if (rows.childCount == 0) 0 else 12) {
                                    minimumHeight = dp(52)
                                    pad(12, 4)
                                    background =
                                        if (selected == method)
                                            box(
                                                serviceInk and 0xFFFFFF or 0x14000000,
                                                12,
                                                serviceInk,
                                            )
                                        else box(0, 12, serviceBorder)
                                    choiceIndicator(method == selected)
                                    slot(label(method.optString("name"), 16), 0, AUTO, 1f)
                                    serviceTap(12) {
                                        selected = method
                                        update()
                                    }
                                }
                            }
                        }
                        update()
                    }
                }
                val payText =
                    when {
                        Core.lab -> tr("模拟支付")
                        quote.optLong("payable") == 0L -> tr("余额支付")
                        else -> tr("立即支付")
                    }
                val pay =
                    action.btn(payText, true) {
                        if (!current()) return@btn
                        val request = obj("id" to id)
                        selected?.let {
                            request
                                .put("channel", it.getString("channel"))
                                .put("revision", it.getLong("revision"))
                        }
                        call("pay", request) { result ->
                            if (!current()) return@call
                            val url = result.optString("checkout_url")
                            val target = Uri.parse(url)
                            if (
                                result.optString("state") == "pending" &&
                                    target.scheme == "https" &&
                                    !target.host.isNullOrBlank() &&
                                    target.userInfo == null
                            ) {
                                choices.removeAllViews()
                                action.removeAllViews()
                                val image =
                                    action.slot(
                                        ImageView(context).apply {
                                            setBackgroundColor(android.graphics.Color.WHITE)
                                            adjustViewBounds = true
                                            importantForAccessibility =
                                                View.IMPORTANT_FOR_ACCESSIBILITY_NO
                                        },
                                        dp(180),
                                        dp(180),
                                        top = 16,
                                    )
                                (image.layoutParams as LinearLayout.LayoutParams).gravity =
                                    Gravity.CENTER_HORIZONTAL
                                Core.worker.execute {
                                    val qr = runCatching { qrBitmap(url) }.getOrNull()
                                    image.post {
                                        if (current() && qr != null) image.setImageBitmap(qr)
                                        else image.visibility = View.GONE
                                    }
                                }
                                action.btn(tr("打开收银台")) { open(url) }
                            } else {
                                reload()
                                refresh()
                            }
                        }
                    }
                pay.isEnabled = Core.lab || quote.optLong("payable") == 0L || selected != null
            }
            if (Core.lab || quote.optLong("payable") == 0L) showPay(emptyList())
            else menuContent(choices, "paymentMethods", args) { methods -> showPay(methods.list()) }
            btn(tr("我已支付，检查结果")) { reload() }
            btn(tr("取消订单"), danger = true) {
                AlertDialog.Builder(this@receipt)
                    .setTitle(tr("要取消订单吗？"))
                    .setNegativeButton(tr("保留订单"), null)
                    .setPositiveButton(tr("取消订单")) { _, _ ->
                        if (current()) call("cancel", args) { if (current()) reload() }
                    }
                    .show()
            }
        }
    }
}
