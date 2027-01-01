package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.content.Intent
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Typeface
import android.text.Layout
import android.text.SpannableStringBuilder
import android.text.style.AlignmentSpan
import android.view.Gravity
import android.view.ViewGroup
import android.text.Spanned
import android.text.method.LinkMovementMethod
import android.text.style.ForegroundColorSpan
import android.text.style.RelativeSizeSpan
import android.text.style.StyleSpan
import android.text.style.URLSpan
import android.widget.Button
import android.widget.ImageView
import android.widget.Space
import android.widget.LinearLayout
import org.json.JSONObject

internal fun LinearLayout.formattedText(runs: List<JSONObject>, article: Boolean = false) {
    val content = SpannableStringBuilder()
    val sizes = floatArrayOf(1f, 2f, 1.7f, 1.45f, 1.23f, 1.07f, 0.92f)
    var hasLinks = false
    for (run in runs) {
        val start = content.length
        content.append(run.optString("text"))
        if (start == content.length) continue
        fun span(style: Any) = content.setSpan(style, start, content.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        when (run.optString("align")) {
            "center" -> span(AlignmentSpan.Standard(Layout.Alignment.ALIGN_CENTER))
            "right" -> span(AlignmentSpan.Standard(Layout.Alignment.ALIGN_OPPOSITE))
        }
        val heading = run.optInt("heading")
        if (heading in 1..6) span(RelativeSizeSpan(sizes[heading]))
        if (run.optBoolean("bold")) span(StyleSpan(Typeface.BOLD))
        if (run.optBoolean("italic")) span(StyleSpan(Typeface.ITALIC))
        val color = run.optString(if (context.dark) "dark" else "light")
        if (color.isNotEmpty()) span(ForegroundColorSpan(Color.parseColor(color)))
        val url = run.optString("link")
        if (url.startsWith("https://") || url.startsWith("http://")) {
            span(URLSpan(url))
            hasLinks = true
        }
    }
    if (content.isNotEmpty()) {
        val description = context.label("").apply {
            gravity = Gravity.CENTER_VERTICAL or Gravity.START
            if (article) {
                textSize = 16f
                setLineSpacing(context.dp(4).toFloat(), 1f)
                setTextIsSelectable(true)
            } else minHeight = context.dp(FCLayout.description)
            setPadding(0, context.dp(8), 0, context.dp(8))
            text = content
            if (hasLinks) {
                setLinkTextColor(context.accent)
                movementMethod = LinkMovementMethod.getInstance()
            }
        }
        addView(description, LinearLayout.LayoutParams(if (article) FILL else AUTO, AUTO).apply {
            gravity = Gravity.CENTER_HORIZONTAL
        })
    }
}

private fun LinearLayout.planFeatures(plan: JSONObject) {
    val speed = plan.optInt("bandwidth_mbps")
    val metrics = listOf(
        Triple(R.drawable.ic_cloud, tr("套餐流量"), plan.planQuota()),
        Triple(R.drawable.ic_gauge, tr("单设备带宽"), if (speed > 0) "$speed Mbps" else tr("不限速")),
        Triple(R.drawable.device_monitor, tr("设备数量"), tr("{0} 台", plan.optInt("devices"))),
    )
    // Use the narrowest column, not the full tablet window, to size the metrics.
    val width = context.dp(minOf(resources.configuration.screenWidthDp - 32, FCLayout.planMin)) - paddingLeft - paddingRight
    val gap = context.dp(8)
    val available = (width - 2 * gap) / 3 - context.dp(8)
    val paint = context.label("", 13, bold = true).paint
    if (metrics.any { paint.measureText(it.third) > available }) {
        metrics.forEach { (_, title, value) -> pair(title, value) }
        return
    }
    row(14) {
        metrics.forEachIndexed { i, (icon, title, value) ->
            if (i > 0) slot(Space(context), gap, 1)
            val tile = context.stack().apply {
                minimumHeight = context.dp(FCLayout.feature)
                background = context.box(context.surface, 12)
                gravity = Gravity.CENTER
                pad(4, 10)
                contentDescription = "$title, $value"
                slot(ImageView(context).apply {
                    setImageResource(icon)
                    setColorFilter(context.accent)
                }, context.dp(22), context.dp(22))
                txt(value, 13, top = 5, bold = true, center = true)
            }
            slot(tile, 0, AUTO, 1f)
        }
    }
}

// The available width is the measured content area after window insets.
// A row shares its tallest natural height. The last row keeps the same columns.
private class PlanGrid(context: android.content.Context) : ViewGroup(context) {
    private val gap = context.dp(FCLayout.gap)
    private var spec = CardGrid(1, 0, 0)

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val width = MeasureSpec.getSize(widthMeasureSpec)
        spec = planGrid(width, childCount, context.dp(FCLayout.planMin), context.dp(FCLayout.planMax), gap)
        val cardWidth = MeasureSpec.makeMeasureSpec(spec.width, MeasureSpec.EXACTLY)
        var total = 0
        for (start in 0 until childCount step spec.columns) {
            val end = minOf(start + spec.columns, childCount)
            var tallest = 0
            for (i in start until end) {
                val card = getChildAt(i)
                card.measure(cardWidth, MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED))
                tallest = maxOf(tallest, card.measuredHeight)
            }
            for (i in start until end) {
                val card = getChildAt(i)
                if (card.measuredHeight < tallest)
                    card.measure(cardWidth, MeasureSpec.makeMeasureSpec(tallest, MeasureSpec.EXACTLY))
            }
            total += tallest + if (start == 0) 0 else gap
        }
        setMeasuredDimension(width, resolveSize(total, heightMeasureSpec))
    }

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        var y = 0
        for (i in 0 until childCount) {
            val card = getChildAt(i)
            val column = i % spec.columns
            val offset = spec.inset + column * (spec.width + gap)
            val x = if (layoutDirection == LAYOUT_DIRECTION_RTL) width - spec.width - offset else offset
            card.layout(x, y, x + spec.width, y + card.measuredHeight)
            if (column == spec.columns - 1) y += card.measuredHeight + gap
        }
    }
}

fun MainActivity.store(body: LinearLayout) {
    val plans = snapshot.list("store").filter { it.optBoolean("visible") }
    if (plans.isEmpty()) body.txt(tr("暂无可购买的套餐"), 16, hint, 30, center = true)
    if (plans.isEmpty()) return
    val grid = body.slot(PlanGrid(this), top = FCLayout.gap)
    plans.forEach { p ->
        val card = stack().apply {
            gravity = Gravity.TOP
            background = context.panelBackground()
            pad(16)
            txt(p.localized("name"), 19, bold = true)
            val offer = p.part("offer")
            val lead = offer.list("periods").firstOrNull()
            val price = p.list("prices").filter { it.optInt("months") > 0 }
                .minByOrNull { it.optInt("months") }
            if (lead != null) {
                val primary = lead.optInt("months")
                showCampaign(lead)
                txt(money(lead.optLong("total")) + " / " + cycle(primary), 22, accent, 8, true)
                if (lead.optLong("original") > lead.optLong("total")) {
                    row(4) {
                        slot(context.label(money(lead.optLong("original")), 14, hint).apply {
                            paintFlags = paintFlags or Paint.STRIKE_THRU_TEXT_FLAG
                        }, AUTO)
                        val labels = listOfNotNull(
                            tr("会员折扣").takeIf { lead.optLong("member") > 0 },
                            tr("已含券优惠").takeIf { lead.optLong("coupon") > 0 },
                        )
                        if (labels.isNotEmpty()) txt("    " + labels.joinToString(" · "), 14, good)
                    }
                }
                offer.optJSONObject("lowest")?.let {
                    val term = it.optInt("months")
                    val caption = if (term == primary) "" else
                        cycle(term) + " " + money(it.optLong("total")) + " · "
                    txt(caption + tr("折合月价") + " " + money(it.optLong("monthly")), 14, hint, 6)
                }
            } else if (price != null) {
                txt(tr("标价") + " " + money(price.optLong("amount")) + " / " +
                    cycle(price.optInt("months")), 20, ink, 8, true)
            }
            planFeatures(p)
            val plan = p.optString("plan")
            val english = if (InterfaceLanguage.usesEnglish()) snapshot.part("planTextEN").list(plan) else emptyList()
            formattedText(english.ifEmpty { snapshot.part("planText").list(plan) })
            slot(Space(context), FILL, 0, 1f)
            if (lead != null) {
                offer.list("periods").drop(1).firstOrNull {
                    it.optString("campaign").isNotBlank() && it.optString("campaign") != lead.optString("campaign")
                }?.let { v ->
                    menu(v.optString("campaign"), cycle(v.optInt("months")) + " · " + money(v.optLong("total"))) {
                        purchase(p, v.optInt("months"))
                    }
                }
            }
            when {
                offer.optString("blocked").isNotBlank() -> txt(failText(offer.optString("blocked")), 14, hint, 12)
                price == null -> txt(tr("此套餐暂无可用周期"), 14, hint, 12)
                else -> requestButton(tr("立即购买")) { purchase(p, lead?.optInt("months") ?: -1, progress = it) }
            }
        }
        grid.addView(card)
    }
}

fun MainActivity.purchase(
    product: JSONObject,
    months: Int = -1,
    coupon: String = "",
    deposit: Long = 0,
    progress: Button? = null,
    parentPage: (() -> Unit)? = null,
) {
    val periods = product.part("offer").list("periods").ifEmpty { product.list("prices") }
    val available = periods.map { it.optInt("months") }.filter { it > 0 }.distinct().sorted()
    val active =
        if (deposit > 0) 0
        else if (months in available) months else available.firstOrNull()
    if (active == null) {
        notice(tr("此套餐暂无可用周期"))
        return
    }
    val action = if (deposit > 0) "deposit" else "purchase"
    val cart =
        obj(
            "action" to action,
            "months" to active,
            "plan" to product.optString("plan"),
            "amount" to deposit,
        )
    if (coupon.isNotEmpty()) cart.put("coupon", coupon)
    val orderKey = key()
    // Repricing is asynchronous. Once the initiating screen has been left,
    // a late quote must not reopen it or replace a different detail page.
    val origin = modal?.takeIf { it.isShowing }
    val originTab = tab
    val session = alertSession
    fun stillHere() = logged && !mandatory && session == alertSession && tab == originTab &&
        modal?.takeIf { it.isShowing } === origin
    work({
        val quote = Core.call("quote", cart)
        if (action == "purchase") {
            val other = obj()
            available.forEach { n ->
                val x = JSONObject(cart.toString()).put("months", n)
                if (n == active) other.put(n.toString(), JSONObject(quote.toString()))
                else
                    runCatching { Core.call("quote", x) }
                        .getOrNull()
                        ?.let { other.put(n.toString(), it) }
            }
            quote.put("periods", other)
        }
        quote
    }, progress = progress, error = { code ->
        if (code == "unauthorized" || stillHere()) fail(code)
    }) { q ->
        if (!stillHere()) return@work
        memberForm(tr("确认订单"), parentPage, footer = footer@{
            if (q.part("change").optString("method") == "unverified") return@footer
            requestButton(tr("提交订单")) { submit ->
                val args =
                    obj(
                        "cart" to cart,
                        "expected" to q.optString("version"),
                        "expires" to q.optLong("valid_until"),
                        "key" to orderKey,
                    )
                val orderPage = modal
                fun onOrderPage() = orderPage != null && orderPage === modal && orderPage.isShowing &&
                    logged && !mandatory && session == alertSession
                work({ Core.call("checkout", args) }, progress = submit, error = rejected@{ code ->
                    if (!onOrderPage()) {
                        if (code == "unauthorized") fail(code)
                        return@rejected
                    }
                    if (code in setOf("reconfirm", "coupon_ineligible", "quote_expired")) {
                        notice(tr("价格或优惠已变化，请核对后重新提交。"))
                        refresh {
                            if (!onOrderPage()) return@refresh
                            val fresh = snapshot.list("store")
                                .firstOrNull { it.optString("plan") == product.optString("plan") }
                            if (fresh != null || deposit > 0)
                                purchase(fresh ?: product, active, if (coupon == "-") "-" else "", deposit, parentPage = parentPage)
                            else orderPage?.dismiss()
                        }
                    } else fail(code)
                }) submitted@{ order ->
                    if (!onOrderPage()) {
                        if (logged && session == alertSession) refresh()
                        return@submitted
                    }
                    modal?.dismiss()
                    if (order.optString("state") == "paid") {
                        success(tr("订单已完成"))
                        refresh()
                    } else records("orders")
                }
            }
        }) {
            if (deposit > 0) txt(tr("钱包充值"), 18, ink, 15, true)
            else checkoutOptions(product, available, active, q.part("periods")) { n, quoted ->
                purchase(product, n, if (quoted) coupon else "", parentPage = parentPage)
            }
            panel {
                showCampaign(q)
                if (action != "deposit") {
                    val items = snapshot.list("coupons").filter { it.fits(product.optString("plan"), active) }
                    val used = items.firstOrNull { it.optString("id") == q.optString("coupon_id") }
                    menu(tr("优惠券"), used?.optString("title") ?: if (coupon == "-") tr("不使用") else tr("自动选择")) {
                        val names =
                            listOf(tr("自动选择最优价格"), tr("不使用优惠券")) + items.map { it.optString("title") }
                        AlertDialog.Builder(this@purchase)
                            .setTitle(tr("选择优惠券"))
                            .setItems(names.toTypedArray()) { _, i ->
                                purchase(
                                    product,
                                    active,
                                    when (i) {
                                        0 -> ""
                                        1 -> "-"
                                        else -> items[i - 2].optString("id")
                                    },
                                    parentPage = parentPage,
                                )
                            }
                            .show()
                    }
                }
                pair(tr("订单类型"), q.orderType())
                if (q.optLong("previous_until") > 0) pair(tr("原到期时间"), day(q.optLong("previous_until")))
                if (q.optLong("estimated_until") > 0) pair(tr("预计到期时间"), day(q.optLong("estimated_until")))
                changeSummary(q, showDetails = false)
                pair(
                    if (action == "deposit") tr("充值金额") else tr("套餐原价"),
                    money(q.optLong("original")),
                    top = 5,
                )
                listOf(
                        "activity" to tr("活动优惠"),
                        "member" to tr("会员折扣"),
                        "coupon" to tr("优惠券"),
                        "credit" to tr("旧套餐折抵"),
                        "balance" to tr("余额抵扣"),
                    )
                    .forEach { (id, name) ->
                        if (q.optLong(id) > 0) pair(name, "−" + money(q.optLong(id)), good)
                    }
                pair(tr("还需支付"), money(q.optLong("payable")), accent)
            }

        }
    }
}

fun MainActivity.walletView() {
    memberForm(tr("钱包余额")) {
        txt(money(wallet.optLong("balance")), 26, accent, 18, true)
        btn(tr("充值"), true) { form("deposit") }
        btn(tr("收支明细")) { records("history") }
    }
}

internal fun MainActivity.invites(page: RootList) {
    val code = wallet.optString("invite_code")
    val link = snapshot.optString("invite_url")
    page.section(code, link, wallet.optBoolean("invite_disabled"), wallet.optInt("invited"),
        wallet.optInt("valid"), wallet.optInt("referral_bp")) {
        panel {
            if (wallet.optBoolean("invite_disabled") || code.isBlank()) {
                txt(tr("邀请已暂停"), 16, hint)
            } else {
                txt(tr("我的邀请码"), 14, hint)
                txt(code, 24, ink, 6, true)
                val share = if (link.isBlank()) null else action(tr("分享邀请链接")) {
                    val intent = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, link)
                    startActivity(Intent.createChooser(intent, tr("分享邀请链接")))
                }
                actionPair(action(tr("复制邀请码")) { copy(tr("邀请码"), code, FCInteraction.code) }, share)
            }
            pair(tr("已邀请"), tr("{0} 人", wallet.optInt("invited")))
            menu(tr("有效邀请"), tr("{0} 人", wallet.optInt("valid"))) {
                sheet(tr("有效邀请")) {
                    txt(tr("受邀人首次完成金额大于零的套餐订单后计为有效，每人只计一次。实际返佣请查看佣金明细。"), 15, hint, 12)
                }
            }
            pair(tr("返佣比例"), "${wallet.optInt("referral_bp") / 100.0}%")
        }
    }
    val amount = wallet.optLong("commission")
    page.section(amount, wallet.optLong("pending_commission"), wallet.optLong("commission_debt"),
        wallet.optBoolean("invite_disabled"), wallet.optBoolean("all_orders"), wallet.optJSONObject("invitation")) {
        panel {
            txt(tr("可用佣金"), 14, hint)
            txt(money(amount), 26, accent, 8, true)
            referralTerms(this)
            val policy = wallet.part("invitation")
            val transfer = if (policy.optBoolean("no_transfer")) null
                else action(tr("划转到钱包"), true) { form("transfer") }.apply { isEnabled = amount > 0 }
            val withdraw = if (policy.optBoolean("no_withdrawal")) null
                else action(tr("申请提现"), primary = transfer == null, size = ActionSize.Regular) { form("withdraw") }.apply {
                    isEnabled = amount > 0 && amount >= policy.optLong("min_withdrawal")
                }
            if (transfer != null) actionPair(transfer, withdraw)
            else if (withdraw != null) slot(withdraw, top = 12)
        }
    }
    page.section {
        menuCard {
            menu(tr("邀请奖励"), icon = R.drawable.ic_gift) { rewards() }
            menu(tr("邀请记录"), icon = R.drawable.nav_invite) { inviteHistory(1) }
            menu(tr("佣金明细"), icon = R.drawable.ic_article) { records("commission") }
            menu(tr("提现记录"), icon = R.drawable.ic_wallet) { records("withdrawals") }
        }
    }
}

private fun MainActivity.inviteHistory(page: Int) {
    sheet(tr("邀请记录")) {
        menuContent(this, "invites", obj("page" to page)) { result ->
            val items = result.list()
            if (items.isEmpty()) txt(tr("暂无记录"), 15, hint, 16)
            menuRows(items) { item ->
                val valid = item.optBoolean("valid")
                row(18) {
                    slot(context.stack().apply {
                        txt(if (item.optBoolean("closed")) tr("已注销用户") else item.optString("email"), 16)
                        val time = item.optLong("registered")
                        if (time > 0) txt(day(time), 13, hint, 4)
                    }, 0, AUTO, 1f)
                    slot(context.label(if (valid) tr("有效邀请") else tr("待首购"), 14,
                        if (valid) good else tone("#AF5907", "#FFB76D")), AUTO)
                }
            }
            if (page > 1) btn(tr("上一页")) { inviteHistory(page - 1) }
            if (result.optBoolean("more")) btn(tr("下一页")) { inviteHistory(page + 1) }
        }
    }
}

fun MainActivity.form(kind: String, amountDraft: String = "") {
    val title =
        mapOf(
                "redeem" to tr("兑换礼品卡"),
                "password" to tr("修改密码"),
                "transfer" to tr("划转到钱包"),
                "withdraw" to tr("申请提现"),
                "deposit" to tr("余额充值"),
            )
            .getValue(kind)
    val serial = key()
    val parent: (() -> Unit)? = when (kind) {
        "password" -> ::accountDetails
        "deposit" -> ::walletView
        else -> null
    }
    memberForm(title, parent) {
        if (kind == "password") {
            val old = field(tr("当前密码"), PASS)
            val new = field(tr("新密码，至少 10 个字符"), PASS)
            val again = field(tr("再次输入新密码"), PASS)
            btn(tr("确认修改"), true) {
                if (
                    new.length() < 10 ||
                        new.text.toString() != again.text.toString() ||
                        old.text.toString() == new.text.toString()
                )
                    notice(tr("请核对新密码"))
                else
                    call(kind, obj("old" to old.text.toString(), "new" to new.text.toString())) {
                        forgetLogin()
                        closeAccount()
                        notice(tr("请使用新密码登录"))
                    }
            }
        } else if (kind == "redeem") {
            val code = field(tr("礼品卡兑换码"))
            btn(tr("预览权益"), true) { previewGift(code.value) }
            btn(tr("礼品卡记录")) { giftHistory() }
        } else {
            if (kind != "deposit") txt(tr("可用佣金  {0}", money(wallet.optLong("commission"))), 16, ink, 14)
            val amount = field(tr("金额 ¥"), MONEY, amountDraft)
            val to = if (kind == "withdraw") field(tr("收款方式与账号")) else null
            btn(if (kind == "deposit") tr("下一步") else tr("确认{0}", title), true) {
                val raw = amount.value.replace(',', '.')
                val n =
                    if (raw.matches(Regex("[0-9]{1,8}([.][0-9]{1,2})?")))
                        raw.toBigDecimal().movePointRight(2).longValueExact()
                    else 0
                if (n <= 0 || to?.value?.isEmpty() == true) fail("invalid_input")
                else if (kind == "deposit") purchase(obj(), deposit = n) { form("deposit", raw) }
                else {
                    val args = obj("amount" to n, "key" to serial)
                    if (to != null) args.put("method", "manual").put("destination", to.value)
                    val destination = to?.value ?: tr("钱包余额")
                    confirm(title, tr("确认{0}  {1}？", title, money(n)) + "\n" + destination) {
                        call(kind, args) {
                            modal?.dismiss()
                            success(tr("已提交"))
                            refresh()
                        }
                    }
                }
            }
        }
    }
}

fun stateLabel(state: String) =
    mapOf(
        "paid" to tr("已支付"),
        "pending" to tr("待处理"),
        "cancelled" to tr("已取消"),
        "canceled" to tr("已取消"),
        "expired" to tr("已过期"),
        "void" to tr("已作废"),
        "available" to tr("可使用"),
        "future" to tr("待生效"),
        "used" to tr("已使用"),
        "rejected" to tr("已拒绝"),
        "approved" to tr("已通过"),
        "held" to tr("已锁定"),
        "reserved" to tr("已锁定"),
    )[state] ?: state

fun MainActivity.records(kind: String) {
    if(kind=="orders")return serviceOrders()
    val title =
        mapOf(
                "history" to tr("收支明细"),
                "commission" to tr("佣金明细"),
                "withdrawals" to tr("提现记录"),
            )
            .getValue(kind)
    memberForm(title, if (kind == "history") ::walletView else null) {
        menuContent(this, if (kind == "commission") "history" else kind) { r ->
            val items = when (kind) {
                "commission" -> r.list().filter { it.optString("pocket") == "commission" }
                "history" -> r.list().filter { it.optString("pocket") == "balance" }
                else -> r.list()
            }
            if (items.isEmpty()) txt(tr("暂无记录"), 15, hint, 16)
            menuRows(items) { v ->
                panel {
                    when (kind) {
                        "history", "commission" -> {
                            if (v.optString("event") == "change_return") txt(tr("套餐变更差额退回"), 14, hint, 6)
                            txt(money(v.optLong("change")), 18, bold = true)
                            pair(tr("变动后"), money(v.optLong("after")))
                            txt(day(v.optLong("created")), 14, hint, 8)
                        }
                        "withdrawals" -> {
                            txt(money(v.optLong("amount")), 18, bold = true)
                            pair(stateLabel(v.optString("state")), day(v.optLong("created")))
                        }
                    }
                }
            }
            btn(tr("重新获取")) { records(kind) }
        }
    }
}

fun JSONObject.orderType(): String =
    when (optString("kind").ifBlank { optString("action") }) {
        "first" -> tr("首购")
        "new" -> tr("新购")
        "renew" -> tr("续费")
        "change" -> tr("变更")
        "reset" -> tr("流量重置")
        "deposit" -> tr("钱包充值")
        "free" -> tr("免费开通")
        else -> tr("历史购买")
    }

private fun LinearLayout.changeSummary(q: JSONObject, state: String = "pending", showDetails: Boolean = true) {
    if (q.optString("kind") == "renew" && state == "pending") {
        txt(
            if (q.optBoolean("reset_on_renew")) tr("续费后，有效期从原到期日顺延，本期流量立即恢复满额。之后每月仍按原重置日恢复满额。") else tr("续费后，有效期从原到期日顺延，每月仍享有全额套餐流量。本期剩余流量不变，到下个重置日自动恢复满额。"),
            14, context.hint, 6,
        )
    }
    val d = q.optJSONObject("change") ?: return
    pair(tr("原套餐"), d.localized("name") + " · " + day(d.optLong("expires")))
    if (state == "pending") txt(tr("完成后立即切换套餐，重新计算有效期和流量。"), 14, context.hint, 6)
    when (d.optString("method")) {
        "none" -> txt(tr("本次变更不参与折抵。"), 14, context.hint, 6)
        "unverified" -> txt(tr("原套餐记录不完整，请先联系客服核对折抵。"), 14, context.hint, 6)
        else -> {
            if (showDetails && d.optString("method") == "combined" && d.optLong("period_end") > 0) {
                pair(tr("折抵可用流量"), traffic(d.optLong("remaining")) + " / " + traffic(d.optLong("quota")))
            }
            if (showDetails) pair(tr("本期剩余价值"), money(d.optLong("current")))
            if (d.optInt("future_months") > 0) pair(tr("后续周期价值"), money(d.optLong("future")))
        }
    }
    if (q.optLong("returned") > 0 && state in listOf("pending","paid")) {
        pair(if (state == "paid") tr("已退回钱包") else tr("完成后退回钱包"), money(q.optLong("returned")),context.good)
    }
    if (d.optLong("forfeited") > 0) pair(tr("超出部分不退还"), money(d.optLong("forfeited")))
}

internal fun JSONObject.planBandwidth(): String {
    val speed = optInt("bandwidth_mbps")
    return tr("单设备带宽") + "  " + if (speed > 0) "$speed Mbps" else tr("不限速")
}
