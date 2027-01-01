package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.text.format.DateFormat
import android.view.View
import android.widget.LinearLayout
import android.widget.Space
import org.json.JSONObject
import java.util.Date

internal class ConversationTools(
    private val owner: MainActivity, private val bar: LinearLayout,
    private val visible: () -> Boolean, private val refresh: () -> Unit,
) {
    private lateinit var chat: JSONObject
    private val handoff = HumanHandoff(::key)
    private var lastPrompt = 0L
    private var remote = JSONObject()
    private var pendingRemote = ""
    private var deliveredThrough = 0L
    private var remoteDialog: AlertDialog? = null
    private var pendingPrompt: Runnable? = null

    fun closeRemote() {
        pendingPrompt?.let { bar.removeCallbacks(it) }
        pendingPrompt = null
        pendingRemote = ""
        remoteDialog?.dismiss()
        remoteDialog = null
    }
    private var lastAssist = ""
    private var signature: List<Any> = emptyList()
    private val state get() = supportState(
        chat.optString("state"), chat.optBoolean("assigned"), chat.optBoolean("closed"), chat.optLong("latest")
    )
    private val automated get() = state == SupportState.New || state == SupportState.AI
    private fun granted(scope: String) = chat.optLong(scope + "_until") > System.currentTimeMillis() / 1000
    private val ready get() = visible() && !owner.busy && owner.foreground

    private var retryVisible = false
    fun retry() {
        if (retryVisible) return
        update(chat, verified = false)
        retryVisible = true
        bar.btn(tr("消息同步失败，点击重试")) { refresh() }
    }

    fun update(next: JSONObject, verified: Boolean = true) {
        if (::chat.isInitialized && (next.optLong("round") != chat.optLong("round") || next.optString("id") != chat.optString("id") || next.optBoolean("closed"))) {
            remote = JSONObject()
            deliveredThrough = 0L
            closeRemote()
        }
        chat = next
        val round = chat.optLong("round")
        val situation = state
        handoff.sync(round, situation)
        val human = situation == SupportState.Human
        val member = chat.optBoolean("member")
        val inspect = human && granted("diagnose")
        val renew = human && granted("refresh")
        val avatar = if (human) chat.optString("owner_avatar") else ""
        val name = chat.optString("owner")
        val display = listOf(verified, situation, round, member, name, avatar, inspect, renew, handoff.status, remoteTitle())
        if (display == signature) return
        signature = display
        retryVisible = false
        bar.removeAllViews()
        val status = when (situation) {
            SupportState.Human -> name.ifBlank { tr("人工客服接待中") }
            SupportState.Closed -> tr("会话已结束，可以发消息重新咨询")
            SupportState.AI -> tr("AI 助手接待中")
            SupportState.New -> tr("请描述遇到的问题")
            SupportState.Waiting -> tr("已排队，等待人工客服接待")
        }
        val detail = when {
            inspect && renew -> tr("已允许查询和刷新")
            inspect -> tr("已允许信息查询")
            renew -> tr("已允许刷新一次")
            else -> ""
        }
        val tools = owner.stack(true).apply {
            if (automated && round > 0) {
                val title = when (handoff.status) {
                    HumanHandoff.Status.Sending -> tr("正在申请人工接待…")
                    HumanHandoff.Status.Sent -> tr("已申请人工接待")
                    HumanHandoff.Status.Failed -> tr("重试转人工")
                    HumanHandoff.Status.Ready -> tr("转人工")
                }
                slot(owner.action(title, size = ActionSize.Small) { transfer() }, AUTO).isEnabled =
                    handoff.status == HumanHandoff.Status.Ready || handoff.status == HumanHandoff.Status.Failed
            }
            if (member && (automated || human && (inspect || renew) && chat.optBoolean("assigned"))) {
                if (childCount > 0) slot(Space(context), owner.dp(6), 1)
                slot(owner.action(if (human) tr("授权管理") else tr("智能排查"), size = ActionSize.Small) {
                    assistanceMenu()
                }, AUTO)
            }
        }
        if (!verified) {
            for (index in 0 until tools.childCount) tools.getChildAt(index).isEnabled = false
        }
        val available = owner.dp(minOf(owner.resources.configuration.screenWidthDp, 620) - 32)
        tools.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
        val secondRow = tools.childCount > 0 && tools.measuredWidth + owner.dp(158) > available
        bar.row {
            pad(16, 3)
            portrait(avatar, situation == SupportState.AI, 36)
            slot(Space(context), owner.dp(10), 1)
            slot(owner.stack().apply {
                txt(status, 15, owner.ink, bold = true)
                if (detail.isNotBlank()) txt(detail, 12, owner.hint, 2)
            }, 0, AUTO, 1f)
            if (!secondRow) slot(tools, AUTO)
        }
        if (secondRow) {
            for (i in 0 until tools.childCount) {
                val child = tools.getChildAt(i)
                if (child !is Space) child.layoutParams = LinearLayout.LayoutParams(0, AUTO, 1f)
            }
            tools.pad(14, 0)
            bar.slot(tools)
        }
        if (member && situation != SupportState.Closed && verified && remoteTitle().isNotEmpty()) {
            bar.btn(tr("远程协助") + " · " + remoteTitle()) { showRemote() }
        }
    }

    private fun pending() = remote.list("grants").firstOrNull {
        it.optBoolean("current") && it.optString("state") in setOf("pending", "later")
    }

    private fun remoteTitle(): String {
        if (remote.list("grants").isEmpty()) return ""
        return pending()?.localized("title") ?: remote.list("tasks").firstOrNull()?.localized("title") ?: tr("协助记录")
    }

    private fun loadRemote(action: String, request: String = "", after: (JSONObject) -> Unit = {}) {
        if (!ready) return
        val target = contact()
        val body = obj("thread" to target.thread, "round" to target.round, "action" to action)
        if (request.isNotEmpty()) body.put("request", request)
        owner.work({ Core.call("supportRemote", body) }, error = { code ->
            if (visible()) {
                if (code == "conflict" || code == "forbidden") owner.notice(tr("协助状态已改变，请刷新后重试。"))
                else owner.fail(code)
                refresh()
            }
        }) { result ->
            if (visible() && target == contact()) {
                remote = result
                update(chat)
                after(result)
                if (action != "state") refresh()
            }
        }
    }

    private fun mayShow(grant: JSONObject, automatic: Boolean) = canShowAssistance(
        grant.optString("state"), grant.optBoolean("current"), grant.optLong("seq"),
        deliveredThrough, ready, automatic,
    )

    private fun askRemote(grant: JSONObject) {
        val id = grant.optString("id")
        val target = contact()
        if (id.isEmpty() || !grant.optBoolean("current") || target.round <= 0 || !visible()) return
        if (pending()?.optString("id") != id || !mayShow(grant, false)) return
        pendingPrompt?.let { bar.removeCallbacks(it) }
        pendingPrompt = null
        pendingRemote = id
        fun reply(action: String) {
            if (target == contact() && pending()?.optString("id") == id) loadRemote(action, id)
        }
        remoteDialog?.dismiss()
        remoteDialog = AlertDialog.Builder(owner)
            .setTitle(grant.localized("title"))
            .setMessage(grant.optString("name") + "\n\n" + grant.localized("explanation"))
            .setPositiveButton(tr("允许本次操作")) { _, _ -> reply("allow") }
            .setNegativeButton(tr("拒绝")) { _, _ -> reply("decline") }
            .setNeutralButton(tr("稍后处理")) { _, _ -> reply("later") }
            .setOnCancelListener { reply("later") }.show()
    }

    private fun showRemote() {
        loadRemote("state") { data ->
            val formatter = DateFormat.getTimeFormat(owner)
            val active = data.list("grants").filter { it.optString("state") in setOf("granted", "pending", "later") }
            val choices = active.map { grant ->
                val approve = grant.optBoolean("current") && grant.optString("state") != "granted"
                val title = if (approve) tr("授权请求") else tr("撤销授权")
                title + " · " + grant.localized("title") + "\n" + grant.optString("name") + " · " +
                    grant.optString("target").take(6) + " · " + formatter.format(Date(grant.optLong("expires") * 1000))
            } + tr("协助记录")
            AlertDialog.Builder(owner).setTitle(tr("远程协助")).setItems(choices.toTypedArray()) { _, index ->
                if (index < active.size) {
                    val grant = active[index]
                    if (grant.optBoolean("current") && grant.optString("state") != "granted") {
                        if (data.optLong("now") < grant.optLong("created") + 3L) refresh() else askRemote(grant)
                    } else {
                        loadRemote("revoke", grant.optString("id"))
                    }
                } else {
                    val body = buildString {
                        data.list("tasks").forEach {
                            appendLine(it.localized("title"))
                            appendLine(it.optString("source"))
                            appendLine(it.localized("detail"))
                            appendLine()
                        }
                        data.list("events").forEach {
                            appendLine(formatter.format(Date(it.optLong("at") * 1000)) + "  " + it.localized("title"))
                        }
                    }
                    AlertDialog.Builder(owner).setTitle(tr("协助记录")).setMessage(body.ifEmpty { tr("暂无协助记录") })
                        .setPositiveButton(tr("关闭"), null).show()
                }
            }.setNegativeButton(tr("关闭"), null).show()
        }
    }

    private fun syncRemote(page: JSONObject) {
        remote = page.optJSONObject("remote") ?: JSONObject()
        update(chat)
        val next = pending()
        val id = next?.optString("id").orEmpty()
        if (pendingRemote != id) {
            closeRemote()
        }
        if (next == null || id == pendingRemote || id.isEmpty() || !mayShow(next, true)) return
        val target = contact()
        pendingRemote = id
        val prompt = Runnable {
            pendingPrompt = null
            val latest = pending()
            if (pendingRemote == id && target == contact() && latest?.optString("id") == id) {
                if (bar.hasWindowFocus() && mayShow(latest, true)) askRemote(latest) else pendingRemote = ""
            }
        }
        pendingPrompt = prompt
        bar.postDelayed(prompt, 3000L)
    }

    private fun transfer() {
        if (!ready) return
        val request = handoff.begin() ?: return
        update(chat)
        val args = obj("thread" to chat.getString("id"), "round" to request.round, "key" to request.key, "text" to "转人工")
        owner.work({ Core.call("supportSend", args) }, error = { code ->
            handoff.finish(request, false)
            if (visible()) {
                owner.fail(code)
                update(chat)
                if (code == "conflict") refresh()
            }
        }) {
            handoff.finish(request, true)
            if (visible()) {
                update(chat)
                refresh()
            }
        }
    }

    private data class Contact(val thread: String, val round: Long, val owner: String, val name: String)
    private fun contact() = Contact(chat.getString("id"), chat.optLong("round"), chat.optString("owner_id"),
        chat.optString("owner").ifBlank { tr("客服") })

    private fun assistanceMenu() {
        if (!ready) return
        val target = contact()
        val actions = if (automated) listOf("check" to tr("检查套餐和线路"), "local" to tr("刷新本机线路"))
        else listOf("diagnose" to tr("撤销诊断授权"), "refresh" to tr("撤销刷新授权")).filter { granted(it.first) }
        if (actions.isEmpty()) return
        val revoke = actions.map { granted(it.first) }
        val labels = actions.mapIndexed { i, (scope, title) ->
            if (!revoke[i]) title else {
                val until = DateFormat.getTimeFormat(owner).format(Date(chat.optLong(scope + "_until") * 1000))
                if (scope == "diagnose") tr("撤销诊断授权") + " · " + tr("信息查询至 {0}", until)
                else tr("撤销刷新授权") + " · " + tr("单次刷新至 {0}", until)
            }
        }
        AlertDialog.Builder(owner).setTitle(tr("排查协助"))
            .setItems(labels.toTypedArray()) { _, index -> allow(target, actions[index].first, revoke[index]) }
            .setNegativeButton(tr("取消"), null).show()
    }

    private fun allow(target: Contact, scope: String, revoke: Boolean = false) {
        val title = when {
            revoke -> tr("撤销授权？")
            scope == "check" -> tr("允许智能排查一次？")
            scope == "local" -> tr("刷新本机线路？")
            scope == "refresh" -> tr("授权刷新线路？")
            else -> tr("允许客服查询信息？")
        }
        val explanation = when {
            revoke -> tr("取消当前客服的临时授权。")
            scope == "check" -> tr("系统只读检查套餐、流量、设备名额和线路可用性。结果仅自己可见，不发送给外部模型或人工客服。")
            scope == "local" -> tr("立即更新本机线路列表，不会切换当前连接，也不会授予客服操作权限。")
            scope == "refresh" -> tr("允许 {0} 在 5 分钟内刷新本机线路列表一次。不会切换当前连接，执行前可随时撤销。", target.name)
            else -> tr("允许 {0} 在 5 分钟内查看套餐、流量、设备数量和线路可用性。有订单权限的客服还可查看最近订单状态。仅限查询，可随时撤销。", target.name)
        }
        owner.confirm(title, explanation) {
            if (!ready) return@confirm
            val personal = scope == "check" || scope == "local"
            if (target != contact() || !chat.optBoolean("member") || state == SupportState.Closed ||
                personal != automated || !personal && (!chat.optBoolean("assigned") || granted(scope) != revoke)) {
                owner.notice(tr("接待状态已变化，请重新确认。"))
                return@confirm
            }
            val args = obj("thread" to target.thread, "round" to target.round)
            owner.work({
                when (scope) {
                    "check" -> Core.call("supportSelfCheck", args)
                    "local" -> Core.call("network")
                    else -> Core.call("supportConsent", args.put("scope", scope).put("owner", target.owner)
                        .put("seconds", if (revoke) 0 else 300))
                }
            }, error = { code ->
                if (visible()) {
                    if (code == "conflict" || code == "forbidden") owner.notice(tr("接待状态或授权已变化，请核对当前授权后重试。"))
                    else owner.fail(code)
                    refresh()
                }
            }) { result ->
                if (!visible()) return@work
                if (scope == "check") {
                    AlertDialog.Builder(owner).setTitle(tr("智能排查结果"))
                        .setMessage(result.optString("finding") + "\n\n" + result.optString("reply"))
                        .setPositiveButton(tr("关闭"), null).show()
                } else if (scope == "local") {
                    owner.applyLines(result)
                    owner.notice(tr("线路列表已刷新"))
                }
                refresh()
            }
        }
    }

    fun assistance(page: JSONObject, through: Long) {
        deliveredThrough = through
        if (visible() && chat.optBoolean("member")) syncRemote(page)
        if (!ready || !chat.optBoolean("member") || !chat.optBoolean("assigned") || state != SupportState.Human) return
        val seq = page.optLong("assistance_seq")
        val scope = page.optString("assistance")
        // A staff request only presents the native consent dialog.
        if (seq > lastPrompt && bar.hasWindowFocus() && (scope == "diagnose" || scope == "refresh") && !granted(scope)) {
            lastPrompt = seq
            val target = contact()
            bar.postDelayed({
                if (visible() && bar.hasWindowFocus() && ready && lastPrompt == seq &&
                    state == SupportState.Human && target == contact() && chat.optBoolean("assigned") &&
                    chat.optBoolean("member") && !granted(scope)) allow(target, scope)
            }, 3000L)
            return
        }
        val token = chat.optString("refresh_id")
        if (token.isNotBlank() && token != lastAssist && granted("refresh")) {
            lastAssist = token
            owner.work({ Core.call("supportAssist", obj("id" to token)) }, error = { code ->
                lastAssist = ""
                if (visible()) owner.fail(code)
            }) {
                if (visible()) {
                    owner.applyLines(it)
                    owner.notice(tr("线路列表已刷新"))
                }
            }
        }
    }
}
