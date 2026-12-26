package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.widget.LinearLayout
import org.json.JSONArray
import org.json.JSONObject

fun JSONObject.bonusText(): String = listOfNotNull(
    optInt("months").takeIf { it > 0 }?.let { tr("{0}个月", it) },
    optInt("days").takeIf { it > 0 }?.let { it.toString() + tr(" 天") },
    optLong("bytes").takeIf { it > 0 }?.let { traffic(it) }
).joinToString(" · ")

fun LinearLayout.showCampaign(value: JSONObject) {
    val title = value.optString("campaign")
    if (title.isNotBlank()) {
        val until = value.optLong("until")
        val end = if (until > 0) " · " + tr("至 ") + day(until) else ""
        txt(title + end, 15, context.accent, 8, true)
        value.optString("banner").takeIf { it.isNotBlank() }?.let { txt(it, 14, context.hint, 5) }
    }
    value.part("bonus").bonusText().takeIf { it.isNotEmpty() }?.let {
        pair(tr("加赠"), it, context.good)
    }
}

fun MainActivity.featuredOffer(view: LinearLayout) {
    for (product in snapshot.list("store")) {
        val offer = product.part("offer").list("periods").firstOrNull {
            it.optBoolean("show_home") && it.optString("campaign").isNotBlank() &&
                it.optLong("until") > System.currentTimeMillis() / 1000
        } ?: continue
        view.panel {
            showCampaign(offer)
            menu(product.optString("name") + " · " + cycle(offer.optInt("months")), money(offer.optLong("total"))) {
                purchase(product, offer.optInt("months"))
            }
        }
        break
    }
}

fun JSONObject.fits(plan: String, months: Int): Boolean {
    if (optString("state") != "available" || optString("blocked").isNotBlank()) return false
    // Older servers omit the computed options and still validate prices on checkout.
    if (!has("options")) return optString("plan").let { it.isBlank() || it == plan }
    return list("options").any { it.optString("plan") == plan && it.optInt("months") == months }
}

private fun MainActivity.useCoupon(c: JSONObject) {
    val options = c.list("options")
    val choices = snapshot.list("store").flatMap { product ->
        val id = product.optString("plan")
        if (options.isEmpty()) {
            val n = c.optJSONArray("periods")?.optInt(0, -1) ?: -1
            if (product.optBoolean("visible") && c.fits(id, n)) listOf(product to n) else emptyList()
        } else options.filter { it.optString("plan") == id }.map { product to it.optInt("months") }
    }
    val select: (Int) -> Unit = { i ->
        purchase(choices[i].first, choices[i].second, c.optString("id"))
    }
    when (choices.size) {
        0 -> notice(tr("当前没有适用套餐或周期"))
        1 -> select(0)
        else -> AlertDialog.Builder(this)
            .setTitle(tr("选择套餐"))
            .setItems(choices.map { (product, n) ->
                product.optString("name") + if (n < 0) "" else " · " + cycle(n)
            }.toTypedArray()) { _, index -> select(index) }.show()
    }
}

fun MainActivity.coupons() = refresh { couponSheet() }

private fun MainActivity.couponSheet() {
    sheet(tr("优惠券")) {
        val input = field(tr("优惠码"))
        var previous = ""
        var token = ""
        btn(tr("领取优惠券"), true) {
            val code = input.value.trim()
            if (code.isEmpty()) {
                fail("invalid_input")
                return@btn
            }
            if (previous != code) {
                previous = code
                token = key()
            }
            call("claimCoupon", obj("code" to code, "key" to token)) {
                modal?.dismiss()
                notice(tr("已领取优惠券"))
                coupons()
            }
        }
        if (snapshot.list("coupons").isEmpty()) txt(tr("暂无优惠券"), 15, hint, 20)
        snapshot.list("coupons").forEach { c ->
            val state = c.optString("state")
            panel {
                val d = c.part("discount")
                val value = if (d.optString("type") == "percent")
                    "−" + (d.optLong("value") / 100.0) + "%" else "−" + money(d.optLong("value"))
                pair(c.optString("title"), value, accent)
                val status = if (state == "pending") tr("待生效") else stateLabel(state)
                txt(tr("{0}   ·   至 {1}", status, day(c.optLong("until"))), 14, hint, 6)
                if (c.optLong("minimum") > 0)
                    txt(tr("最低消费 {0}", money(c.optLong("minimum"))), 14, hint, 6)
                if (c.optBoolean("first_only")) txt(tr("仅限首单"), 14, hint, 4)
                if (state == "available") {
                    if (c.optString("blocked").isNotBlank()) txt(tr("当前没有适用套餐或周期"), 14, hint, 8)
                    else btn(tr("去使用")) { useCoupon(c) }
                }
            }.alpha = if (state in listOf("used", "expired", "invalid", "void", "voided")) 0.65f else 1f
        }
    }
}

private fun JSONObject.giftValue(): String {
    val offer = part("offer")
    return if (offer.optString("kind") == "balance") money(offer.optLong("amount"))
        else offer.part("benefit").bonusText()
}

fun MainActivity.previewGift(code: String) {
    if (code.isBlank()) { fail("invalid_input"); return }
    call("giftPreview", obj("code" to code)) { v ->
        val mode = v.optString("mode")
        val title = when (mode) {
            "balance" -> tr("转入余额")
            "defer" -> tr("预约切换套餐")
            "activate" -> tr("开通套餐")
            "renew" -> tr("续期当前套餐")
            "traffic" -> tr("增加流量")
            "duration" -> tr("延长有效期")
            else -> return@call fail("reconfirm")
        }
        val body = buildString {
            append(v.optString("name") + " · ••••" + v.optString("suffix"))
            append("\n" + title + " " + v.optString("plan_name") + " · " + v.giftValue())
            if (mode == "defer")
                append("\n" + tr("原套餐到期后切换，续费将顺延。当前到期日 ") + day(v.optLong("previous")))
            if (v.optLong("until") > 0)
                append("\n" + tr("预计到期时间") + " " + day(v.optLong("until")))
        }
        confirm(tr("确认兑换"), body, tr("确认兑换")) {
            val payload = obj("code" to code, "expected" to v.optString("version"),
                "expires" to v.optLong("expires"), "defer" to (mode == "defer"))
            call("redeem", payload) {
                modal?.dismiss()
                notice(tr("礼品卡已兑换"))
                refresh { giftHistory() }
            }
        }
    }
}

fun MainActivity.giftHistory() {
    call("giftHistory") { response ->
        sheet(tr("礼品卡记录")) {
            btn(tr("兑换礼品卡")) { form("redeem") }
            if (response.list().isEmpty()) txt(tr("暂无记录"), 15, hint, 20)
            response.list().forEach { v ->
                panel {
                    pair(v.optString("name") + " · ••••" + v.optString("suffix"), v.giftValue())
                    val status = if (v.optString("state") == "waiting")
                        tr("待生效") + " " + day(v.optLong("scheduled")) + " · " + tr("续费将顺延")
                    else tr("已生效")
                    txt(day(v.optLong("redeemed")) + " · " + status, 14, hint, 6)
                }
            }
        }
    }
}

fun MainActivity.referralTerms(view: LinearLayout) {
    with(view) {
        if (wallet.optLong("pending_commission") > 0) pair(tr("待结算"), money(wallet.optLong("pending_commission")))
        if (wallet.optLong("commission_debt") > 0) pair(tr("退款待抵扣"), money(wallet.optLong("commission_debt")))
        val policy = wallet.optJSONObject("invitation") ?: return
        if (!policy.optBoolean("no_withdrawal") && policy.optLong("min_withdrawal") > 0)
            pair(tr("最低提现"), money(policy.optLong("min_withdrawal")))
        if (wallet.optBoolean("invite_disabled")) return
        val kinds = policy.optJSONArray("kinds")
        val scope = if (kinds != null && kinds.length() > 0)
            (0 until kinds.length()).joinToString(" / ") { obj("kind" to kinds.optString(it)).orderType() }
        else if (wallet.optBoolean("all_orders")) tr("每次付费购买") else tr("首次付费")
        val delay = policy.optInt("delay_days")
        txt(scope + " · " + if (delay > 0) delay.toString() + tr(" 天后结算") else tr("即时结算"), 14, hint, 10)
        if (policy.optLong("minimum") > 0) pair(tr("最低计佣金额"), money(policy.optLong("minimum")))
        if (policy.optLong("monthly_cap") > 0) pair(tr("月度返佣上限"), money(policy.optLong("monthly_cap")))
        if (policy.optInt("months") > 0) pair(tr("计佣期限"), tr("{0}个月", policy.optInt("months")))
        if (policy.optInt("max_orders") > 0) pair(tr("每位好友计佣上限"), policy.optInt("max_orders").toString())
        policy.part("inviter").bonusText().takeIf { it.isNotEmpty() }?.let { pair(tr("好友首次付费，你获得"), it, good) }
        policy.part("invitee").bonusText().takeIf { it.isNotEmpty() }?.let { pair(tr("好友首次付费，好友获得"), it, good) }
    }
}

fun MainActivity.rewards() {
    call("rewards") { r ->
        sheet(tr("邀请奖励")) {
            if (r.list().isEmpty()) txt(tr("暂无记录"), 15, hint, 20)
            r.list().forEach { v ->
                panel {
                    val state = v.optString("state")
                    val name = when (state) {
                        "settled" -> tr("已结算")
                        "pending" -> tr("待结算")
                        "adjusted" -> tr("已调整")
                        "cancelled" -> tr("已撤销")
                        else -> stateLabel(state)
                    }
                    pair(v.optString("invited"), money(v.optLong("net")), accent)
                    txt(day(v.optLong("created")) + " · " + name, 14, hint, 5)
                    if (state == "pending") pair(tr("预计结算"), day(v.optLong("due")))
                    if (state != "cancelled") v.part("bonus").bonusText().takeIf { it.isNotEmpty() }?.let {
                        pair(tr("加赠"), it)
                    }
                    val diff = v.optLong("original") - v.optLong("net")
                    if (diff > 0) pair(tr("退款扣减"), money(diff), bad)
                }
            }
        }
    }
}

fun MainActivity.marketingInbox() {
    val messages = snapshot.part("marketing").list()
    fun read(items: List<JSONObject>, target: String) {
        val ids = JSONArray(items.filterNot { it.optBoolean("read") }.map { it.optLong("id") })
        fun openTarget() {
            modal?.dismiss()
            refresh {
                when (target) {
                    "coupons" -> couponSheet()
                    "gifts" -> giftHistory()
                    "store", "invite", "home" -> {
                        tab = when (target) { "store" -> 1; "invite" -> 2; else -> 0 }
                        render()
                    }
                    else -> marketingInbox()
                }
            }
        }
        if (ids.length() > 0) call("marketingRead", obj("ids" to ids)) { openTarget() }
        else openTarget()
    }
    sheet(tr("权益消息")) {
        if (messages.any { !it.optBoolean("read") }) btn(tr("本页标为已读")) { read(messages, "") }
        if (messages.isEmpty()) txt(tr("暂无记录"), 15, hint, 20)
        messages.forEach { v ->
            panel {
                val marker = if (v.optBoolean("read")) "" else "● "
                menu(marker + tr(v.optString("title")), day(v.optLong("time"))) {
                    read(listOf(v), v.optString("target"))
                }
                if (v.optString("body").isNotBlank()) txt(tr(v.optString("body")), 14, hint, 5)
            }
        }
    }
}
