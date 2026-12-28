package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.content.Intent
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Typeface
import android.text.SpannableStringBuilder
import android.view.Gravity
import android.text.Spanned
import android.text.method.LinkMovementMethod
import android.text.style.ForegroundColorSpan
import android.text.style.RelativeSizeSpan
import android.text.style.StyleSpan
import android.text.style.URLSpan
import android.widget.Space
import android.widget.LinearLayout
import org.json.JSONObject

private fun LinearLayout.planDescription(runs: List<JSONObject>) {
    val content = SpannableStringBuilder()
    val sizes = floatArrayOf(1f, 2f, 1.7f, 1.45f, 1.23f, 1.07f, 0.92f)
    var hasLinks = false
    for (run in runs) {
        val start = content.length
        content.append(run.optString("text"))
        if (start == content.length) continue
        fun span(style: Any) = content.setSpan(style, start, content.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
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
        slot(context.label("").apply {
            gravity = Gravity.CENTER
            minHeight = context.dp(72)
            setPadding(0, context.dp(8), 0, context.dp(8))
            text = content
            if (hasLinks) {
                setLinkTextColor(context.accent)
                movementMethod = LinkMovementMethod.getInstance()
            }
        })
    }
}

fun MainActivity.store(body: LinearLayout) {
    val plans = snapshot.list("store").filter { it.optBoolean("visible") }
    if (plans.isEmpty()) body.txt(tr("暂无可购买的套餐"), 16, hint, 30, center = true)
    plans.forEach { p ->
        body.panel {
            txt(p.optString("name"), 19, bold = true)
            val offer = p.part("offer")
            val lead = offer.list("periods").firstOrNull()
            val price = p.list("prices").filter { it.optInt("months") > 0 }
                .minByOrNull { it.optInt("months") }
            if (lead != null) {
                val primary = lead.optInt("months")
                showCampaign(lead)
                offer.list("periods").drop(1).firstOrNull {
                    it.optString("campaign").isNotBlank() && it.optString("campaign") != lead.optString("campaign")
                }?.let { v ->
                    menu(v.optString("campaign"), cycle(v.optInt("months")) + " · " + money(v.optLong("total"))) {
                        purchase(p, v.optInt("months"))
                    }
                }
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
            txt(tr("{0} / 月   ·   {1} 台设备", traffic(p.optLong("quota")), p.optInt("devices")), 15, hint, 8)
            planDescription(snapshot.part("planText").list(p.optString("plan")))
            when {
                offer.optString("blocked").isNotBlank() -> txt(failText(offer.optString("blocked")), 14, hint, 12)
                price == null -> txt(tr("此套餐暂无可用周期"), 14, hint, 12)
                else -> btn(tr("立即购买"), true) { purchase(p, lead?.optInt("months") ?: -1) }
            }
        }
    }
}

fun MainActivity.purchase(
    product: JSONObject,
    months: Int = -1,
    coupon: String = "",
    deposit: Long = 0,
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
    }) { q ->
        sheet(tr("确认订单")) {
            txt(if (deposit > 0) tr("钱包充值") else product.optString("name"), 18, ink, 15, true)
            if (action == "purchase") {
                txt(tr("选择周期"), 14, hint, 10)
                available.forEach { n ->
                    val v = q.part("periods").optJSONObject(n.toString())
                    val cost = v?.let { money(it.optLong("final") + it.optLong("credit")) } ?: tr("重新报价")
                    val extra =
                        if (v != null && n > available.first())
                            tr(" · {0}/月", money(v.optLong("monthly")))
                        else ""
                    val saving =
                        if (v != null && v.optInt("discount_bp") > 0)
                            "  −${v.optInt("discount_bp")/100.0}%"
                        else ""
                    btn("${cycle(n)}   $cost$extra$saving", primary = n == active, top = 7) {
                        if (n != active) purchase(product, n, if (v == null) "" else coupon)
                    }
                }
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
                                )
                            }
                            .show()
                    }
                }
                pair(tr("订单类型"), q.orderType())
                if (q.optLong("previous_until") > 0) pair(tr("原到期时间"), day(q.optLong("previous_until")))
                if (q.optLong("estimated_until") > 0) pair(tr("预计到期时间"), day(q.optLong("estimated_until")))
                changeSummary(q)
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
            if (q.part("change").optString("method") == "unverified") return@sheet
            btn(tr("提交订单"), true) {
                val args =
                    obj(
                        "cart" to cart,
                        "expected" to q.optString("version"),
                        "expires" to q.optLong("valid_until"),
                        "key" to orderKey,
                    )
                work({ Core.call("checkout", args) }, error = { code ->
                    if (code in setOf("reconfirm", "coupon_ineligible", "quote_expired")) {
                        modal?.dismiss()
                        notice(tr("价格或优惠已变化，请核对后重新提交。"))
                        refresh {
                            val fresh = snapshot.list("store")
                                .firstOrNull { it.optString("plan") == product.optString("plan") }
                            if (fresh != null || deposit > 0)
                                purchase(fresh ?: product, active, if (coupon == "-") "-" else "", deposit)
                        }
                    } else fail(code)
                }) { order ->
                    modal?.dismiss()
                    if (order.optString("state") == "paid") {
                        notice(tr("订单已完成"))
                        refresh()
                    } else records("orders")
                }
            }
        }
    }
}

fun MainActivity.walletView() {
    sheet(tr("钱包余额")) {
        txt(money(wallet.optLong("balance")), 26, accent, 18, true)
        btn(tr("充值"), true) { form("deposit") }
        btn(tr("礼品卡记录")) { giftHistory() }
        btn(tr("收支明细")) { records("history") }
    }
}

fun MainActivity.invites(body: LinearLayout) {
    with(body) {
        panel {
            val code = wallet.optString("invite_code")
            val link = snapshot.optString("invite_url")
            if (wallet.optBoolean("invite_disabled") || code.isBlank()) {
                txt(tr("邀请已暂停"), 16, hint)
            } else {
                txt(tr("我的邀请码"), 14, hint)
                txt(code, 24, ink, 6, true)
                row(12) {
                    slot(action(tr("复制邀请码")) { copy(tr("邀请码"), code) }, 0, AUTO, 1f)
                    if (link.isNotBlank()) {
                        slot(Space(context), dp(10), 1)
                        slot(action(tr("分享邀请链接"), true) {
                            val intent = Intent(Intent.ACTION_SEND)
                                .setType("text/plain").putExtra(Intent.EXTRA_TEXT, link)
                            startActivity(Intent.createChooser(intent, tr("分享邀请链接")))
                        }, 0, AUTO, 1f)
                    }
                }
            }
            pair(tr("邀请用户"), wallet.optString("invited"))
            menu(tr("有效邀请 ？"), wallet.optString("valid")) {
                sheet(tr("有效邀请")) {
                    txt(tr("受邀人首次完成金额大于零的套餐订单后计为有效，每人只计一次。实际返佣请查看佣金明细。"), 15, hint, 12)
                }
            }
            pair(tr("返佣比例"), "${wallet.optInt("referral_bp") / 100.0}%")
        }
        panel {
            val amount = wallet.optLong("commission")
            txt(tr("可用佣金"), 14, hint)
            txt(money(amount), 26, accent, 8, true)
            referralTerms(this)
            val policy = wallet.part("invitation")
            if (!policy.optBoolean("no_transfer") || !policy.optBoolean("no_withdrawal")) row(12) {
                if (!policy.optBoolean("no_transfer")) {
                    slot(action(tr("划转到钱包"), true) { form("transfer") }, 0, AUTO, 1f).isEnabled = amount > 0
                }
                if (!policy.optBoolean("no_withdrawal")) {
                    if (childCount > 0) slot(Space(context), dp(10), 1)
                    slot(action(tr("申请提现")) { form("withdraw") }, 0, AUTO, 1f).isEnabled =
                        amount > 0 && amount >= policy.optLong("min_withdrawal")
                }
            }
        }
        panel {
            menu(tr("邀请奖励")) { rewards() }
            menu(tr("邀请记录")) { inviteHistory(1) }
            menu(tr("佣金明细")) { records("commission") }
            menu(tr("提现记录")) { records("withdrawals") }
        }
    }
}

private fun MainActivity.inviteHistory(page: Int) {
    call("invites", obj("page" to page)) { result ->
        sheet(tr("邀请记录")) {
            if (result.list().isEmpty()) txt(tr("暂无记录"), 15, hint, 16)
            result.list().forEach { item ->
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

fun MainActivity.form(kind: String) {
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
    sheet(title) {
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
            val amount = field(tr("金额 ¥"), MONEY)
            val to = if (kind == "withdraw") field(tr("收款方式与账号")) else null
            btn(if (kind == "deposit") tr("下一步") else tr("确认{0}", title), true) {
                val raw = amount.value.replace(',', '.')
                val n =
                    if (raw.matches(Regex("[0-9]{1,8}([.][0-9]{1,2})?")))
                        raw.toBigDecimal().movePointRight(2).longValueExact()
                    else 0
                if (n <= 0 || to?.value?.isEmpty() == true) fail("invalid_input")
                else if (kind == "deposit") purchase(obj(), deposit = n)
                else {
                    val args = obj("amount" to n, "key" to serial)
                    if (to != null) args.put("method", "manual").put("destination", to.value)
                    val destination = to?.value ?: tr("钱包余额")
                    confirm(title, tr("确认{0}  {1}？", title, money(n)) + "\n" + destination) {
                        call(kind, args) {
                            modal?.dismiss()
                            notice(tr("已提交"))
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
    val title =
        mapOf(
                "orders" to tr("订单记录"),
                "history" to tr("收支明细"),
                "commission" to tr("佣金明细"),
                "withdrawals" to tr("提现记录"),
            )
            .getValue(kind)
    call(if (kind == "commission") "history" else kind) { r ->
        val items = when (kind) {
            "commission" -> r.list().filter { it.optString("pocket") == "commission" }
            "history" -> r.list().filter { it.optString("pocket") == "balance" }
            else -> r.list()
        }
        sheet(title) {
            if (items.isEmpty()) txt(tr("暂无记录"), 15, hint, 16)
            items.forEach { v ->
                panel {
                    when (kind) {
                        "orders" -> {
                            val quote = v.part("quote")
                            val id = v.optString("id")
                            val args = obj("id" to id)
                            val desc = listOfNotNull(
                                quote.orderType(),
                                quote.optString("plan_name").takeIf { it.isNotBlank() },
                                if (quote.optString("action") == "purchase") cycle(quote.optInt("months")) else null,
                            ).joinToString(" · ")
                            txt("$desc  ·  ${money(quote.optLong("final"))}", 17, bold = true)
                            txt(
                                "${stateLabel(v.optString("state"))}  ·  ${day(v.optLong("created"))}",
                                14,
                                hint,
                                6,
                            )
                            if (v.optLong("refunded") > 0) {
                                txt(tr("已退款") + " · " + money(v.optLong("refunded")), 14, hint, 6)
                            }
                            val number = v.optString("order_no").ifBlank { id }
                            menu(tr("订单号"), tr("复制")) { copy(tr("订单号"), number) }
                            txt(number, 14, hint, 4)
                            if (v.optLong("service_until") > 0) pair(tr("完成后到期时间"), day(v.optLong("service_until")))
                            if (quote.has("change")) {
                                changeSummary(quote,v.optString("state"))
                                pair(tr("旧套餐折抵"), "−" + money(quote.optLong("credit")))
                            }
                            if (quote.optLong("balance") > 0) pair(tr("余额抵扣"), money(quote.optLong("balance")))
                            if (v.optString("state") == "paid") pair(tr("在线支付"), money(quote.optLong("payable")))
                            if (v.optString("state") == "pending") {
                                btn(if (Core.lab) tr("模拟支付") else tr("继续支付"), true) {
                                    call("pay", args) { paid ->
                                        if (paid.optString("state") == "paid") {
                                            modal?.dismiss()
                                            notice(tr("支付成功"))
                                            refresh()
                                        } else open(paid.optString("checkout_url"))
                                    }
                                }
                                btn(tr("取消订单"), danger = true) {
                                    confirm(tr("取消订单？"), tr("确认取消这笔订单？")) {
                                        call("cancel", args) { records("orders") }
                                    }
                                }
                            }
                        }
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

private fun LinearLayout.changeSummary(q: JSONObject, state: String = "pending") {
    if (q.optString("kind") == "renew" && state == "pending") {
        txt(
            if (q.optBoolean("reset_on_renew")) tr("续费后，有效期从原到期日顺延，本期流量立即恢复满额。之后每月仍按原重置日恢复满额。") else tr("续费后，有效期从原到期日顺延，每月仍享有全额套餐流量。本期剩余流量不变，到下个重置日自动恢复满额。"),
            14, context.hint, 6,
        )
    }
    val d = q.optJSONObject("change") ?: return
    pair(tr("原套餐"), d.optString("name") + " · " + day(d.optLong("expires")))
    if (state == "pending") txt(tr("完成后立即切换套餐，重新计算有效期和流量。"), 14, context.hint, 6)
    when (d.optString("method")) {
        "none" -> txt(tr("本次变更不参与折抵。"), 14, context.hint, 6)
        "unverified" -> txt(tr("原套餐记录不完整，请先联系客服核对折抵。"), 14, context.hint, 6)
        else -> {
            if (d.optString("method") == "combined" && d.optLong("period_end") > 0) {
                pair(tr("折抵可用流量"), traffic(d.optLong("remaining")) + " / " + traffic(d.optLong("quota")))
            }
            pair(tr("本期剩余价值"), money(d.optLong("current")))
            if (d.optInt("future_months") > 0) pair(tr("后续周期价值"), money(d.optLong("future")))
        }
    }
    if (q.optLong("returned") > 0 && state in listOf("pending","paid")) {
        pair(if (state == "paid") tr("已退回钱包") else tr("完成后退回钱包"), money(q.optLong("returned")),context.good)
    }
    if (d.optLong("forfeited") > 0) pair(tr("超出部分不退还"), money(d.optLong("forfeited")))
}
