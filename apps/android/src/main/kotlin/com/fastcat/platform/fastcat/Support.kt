package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import android.util.Base64
import android.view.View
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import java.io.ByteArrayOutputStream

internal fun MainActivity.attachment(uri: Uri): String {
    val data = ByteArrayOutputStream()
    contentResolver.openInputStream(uri)?.use { stream ->
        val tmp = ByteArray(8192)
        while (true) {
            val n = stream.read(tmp)
            if (n < 0) break
            if (data.size() + n > 524288) throw Failure("image_size")
            data.write(tmp, 0, n)
        }
    }
    if (data.size() == 0) throw Failure("image_size")
    return Base64.encodeToString(data.toByteArray(), Base64.NO_WRAP)
}

fun MainActivity.chat() {
    if (!logged || mandatory || !features.optBoolean("support")) return
    // A notification for the visible thread must preserve the current text and attachment.
    if (activeChat?.invoke() == true) return
    val session = alertSession
    call("supportOpen") { initial ->
        if (session != alertSession || !logged || mandatory || !features.optBoolean("support")) return@call
        val handoff = HumanHandoff(::key)
        var resumeChat: (() -> Boolean)? = null
        val id = initial.optString("id")
        var info = initial
        var latest = 0L
        var first = 0L
        var image = ""
        var requestKey = key()
        var previous = ""
        var checking = false
        lateinit var messages: LinearLayout
        lateinit var controls: LinearLayout
        lateinit var draft: EditText
        lateinit var before: android.widget.Button
        lateinit var load: (Boolean) -> Unit
        lateinit var refresh: () -> Unit
        lateinit var attach: android.widget.Button
        var synced = false
        var viewing = false
        var renewAt = 0L
        fun reportPresence(visible: Boolean) {
            val now = android.os.SystemClock.elapsedRealtime()
            if (visible == viewing && (!visible || now < renewAt)) return
            viewing = visible
            renewAt = now + 15_000
            Core.worker.execute {
                runCatching { Core.call("supportPresence", obj("thread" to id, "visible" to visible)) }
            }
        }
        val d =
            sheet(tr("在线客服"), onDismiss = {
                if (activeChat === resumeChat) activeChat = null
                reportPresence(false)
            }) {
                controls = slot(context.stack())
                before = btn(tr("查看更早的消息")) { load(true) }.apply { visibility = View.GONE }
                messages = stack().apply { gravity = android.view.Gravity.TOP }
                slot(ScrollView(context).apply { addView(messages) }, FILL, dp(226), top = 10)
                row(6) {
                    listOf(tr("当前套餐"), tr("剩余流量"), tr("订单记录")).forEach { query ->
                        slot(action(query) {
                            if (!busy && draft.text.isEmpty() && image.isEmpty()) {
                                draft.setText(query)
                                draft.setSelection(query.length)
                                requestKey = key()
                            }
                            draft.requestFocus()
                        }, 0, AUTO, 1f)
                    }
                }
                draft =
                    field(tr("输入消息…")).apply {
                        setSingleLine(false)
                        maxLines = 3
                    }
                row(10) {
                    attach =
                        slot(
                            action(tr("添加图片")) {
                                if (image.isNotEmpty()) {
                                    image = ""
                                    attach.text = tr("添加图片")
                                    requestKey = key()
                                } else {
                                    photoHandler = { uri ->
                                        work({ obj("image" to attachment(uri)) }) {
                                            image = it.optString("image")
                                            attach.text = tr("移除图片")
                                            requestKey = key()
                                        }
                                    }
                                    startActivityForResult(
                                        Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                                            type = "image/*"
                                            addCategory(Intent.CATEGORY_OPENABLE)
                                            putExtra(
                                                Intent.EXTRA_MIME_TYPES,
                                                arrayOf("image/png", "image/jpeg"),
                                            )
                                        },
                                        814,
                                    )
                                }
                            },
                            0,
                            AUTO,
                            1f,
                        )
                    slot(android.widget.Space(context), dp(10), 1)
                    slot(
                        action(tr("发送"), true) {
                            val text = draft.value
                            if (text.isNotEmpty() || image.isNotEmpty()) {
                                if (previous != text) requestKey = key()
                                previous = text
                                val args = obj("thread" to id, "key" to requestKey, "text" to text)
                                if (image.isNotEmpty()) args.put("image", image)
                                val selected = image
                                call("supportSend", args) {
                                    if (selected == image) {
                                        image = ""
                                        attach.text = tr("添加图片")
                                    }
                                    if (text == draft.value) draft.setText("")
                                    requestKey = key()
                                    refresh()
                                }
                            }
                        },
                        0,
                        AUTO,
                        1f,
                    )
                }
            }
        val scroll = messages.parent as ScrollView
        fun atLatest(): Boolean {
            if (!synced || !foreground || !d.isShowing || !scroll.hasWindowFocus() ||
                isDestroyed || info.optBoolean("closed") || scroll.canScrollVertically(1)
            ) return false
            val rect = android.graphics.Rect()
            return scroll.getLocalVisibleRect(rect) && rect.bottom >= scroll.height
        }
        scroll.viewTreeObserver.addOnWindowFocusChangeListener { reportPresence(it && atLatest()) }
        scroll.viewTreeObserver.addOnScrollChangedListener { reportPresence(atLatest()) }
        fun toolbar() {
            controls.removeAllViews()
            val state = supportState(
                info.optString("state"), info.optBoolean("assigned"),
                info.optBoolean("closed"), info.optLong("latest"),
            )
            val round = info.optLong("round")
            handoff.sync(round, state)
            if (state != SupportState.Human) {
                val status = when (state) {
                    SupportState.Closed -> tr("会话已结束，可以发消息重新咨询")
                    SupportState.New -> tr("请描述遇到的问题")
                    SupportState.AI -> tr("AI 接待中")
                    else -> tr("等待客服接入")
                }
                if ((state == SupportState.AI || state == SupportState.New) && round > 0L) {
                    val title = when (handoff.status) {
                        HumanHandoff.Status.Sending -> tr("正在申请人工接待…")
                        HumanHandoff.Status.Sent -> tr("已申请人工接待")
                        HumanHandoff.Status.Failed -> tr("重试转人工")
                        HumanHandoff.Status.Ready -> tr("转人工")
                    }
                    controls.row(6) {
                        slot(context.label(status, 14, hint), 0, AUTO, 1f)
                        slot(action(title) {
                            if (busy || !this@chat.foreground || !d.isShowing || isFinishing || isDestroyed) return@action
                            val request = handoff.begin() ?: return@action
                            toolbar()
                            val args = obj("thread" to id, "round" to request.round, "key" to request.key, "text" to "转人工")
                            work(
                                { Core.call("supportSend", args) },
                                error = { code ->
                                    handoff.finish(request, false)
                                    if (d.isShowing && session == alertSession) {
                                        fail(code)
                                        if (code == "conflict") {
                                            controls.removeAllViews()
                                            refresh()
                                        } else toolbar()
                                    }
                                },
                            ) {
                                handoff.finish(request, true)
                                if (d.isShowing && session == alertSession) {
                                    toolbar()
                                    refresh()
                                }
                            }
                        }, AUTO).isEnabled = handoff.status == HumanHandoff.Status.Ready ||
                            handoff.status == HumanHandoff.Status.Failed
                    }
                } else controls.txt(status, 14, hint, 10)
                if (state == SupportState.Closed && info.optInt("rating") in 1..5) {
                    controls.txt(tr("本次评价 · {0}/5", info.optInt("rating").toString()), 14, hint, 6)
                } else if (state == SupportState.Closed && info.optBoolean("can_rate")) {
                    controls.btn(tr("评价本次服务")) {
                        val scores = (5 downTo 1).map { "★".repeat(it) + "   $it/5" }.toTypedArray()
                        AlertDialog.Builder(this@chat)
                            .setTitle(tr("请选择评分，提交后不可修改"))
                            .setItems(scores) { _, index ->
                                if (session != alertSession || !d.isShowing || !info.optBoolean("can_rate") ||
                                    info.optLong("round") != round || busy
                                ) return@setItems
                                val args = obj("thread" to id, "round" to round, "rating" to 5 - index)
                                work(
                                    { Core.call("supportRating", args) },
                                    error = { code ->
                                        if (session == alertSession && d.isShowing) {
                                            if (code != "conflict") fail(code)
                                            refresh()
                                        }
                                    },
                                ) {
                                    if (session == alertSession && d.isShowing) refresh()
                                }
                            }
                            .setNegativeButton(tr("取消"), null)
                            .show()
                    }
                }
                return
            }
            val owner = info.optString("owner_id")
            controls.txt(tr("客服  {0}", info.optString("owner")), 14, hint, 10)
            controls.row(6) {
                listOf("diagnose" to tr("诊断"), "refresh" to tr("刷新线路")).forEach { (scope, title) ->
                    val granted = info.optLong(scope + "_until") > System.currentTimeMillis() / 1000
                    slot(
                        action((if (granted) tr("撤销") else tr("授权")) + title) {
                            val explanation =
                                if (granted) tr("取消当前客服的临时授权。")
                                else if (scope == "diagnose") tr("允许当前客服在 5 分钟内查看诊断摘要。")
                                else tr("允许当前客服在 5 分钟内请求刷新一次线路列表，不会更换线路。")
                            confirm(
                                if (granted) tr("撤销授权？") else tr("授权{0}？", title),
                                explanation,
                            ) {
                                call(
                                    "supportConsent",
                                    obj(
                                        "thread" to id,
                                        "owner" to owner,
                                        "seconds" to if (granted) 0 else 300,
                                        "scope" to scope,
                                    ),
                                ) {
                                    refresh()
                                }
                            }
                        },
                        0,
                        AUTO,
                        1f,
                    )
                }
            }
        }
        load = fetch@{ older ->
            if (checking || !d.isShowing || !foreground) return@fetch
            checking = true
            val args = obj("thread" to id)
            if (older) args.put("before", first) else if (latest > 0) args.put("after", latest)
            Core.worker.execute {
                val result = runCatching { Core.call("supportMessages", args) }
                Core.main.post {
                    checking = false
                    if (!d.isShowing || !foreground || isDestroyed) return@post
                    val page =
                        result.getOrElse {
                            synced = false
                            reportPresence(false)
                            if ((it as? Failure)?.code == "unauthorized") fail("unauthorized")
                            else {
                                controls.removeAllViews()
                                controls.btn(tr("消息同步失败，点击重试")) { refresh() }
                            }
                            return@post
                        }
                    info = page.part("thread")
                    toolbar()
                    synced = true
                    val atEnd = !scroll.canScrollVertically(1)
                    val current = scroll.scrollY
                    val height = messages.height
                    val items = page.list("messages")
                    if (older || latest == 0L)
                        before.visibility = if (page.optBoolean("more")) View.VISIBLE else View.GONE
                    (if (older) items.asReversed() else items).forEach { m ->
                        val seq = m.optLong("seq")
                        if (older && seq >= first || !older && seq <= latest) return@forEach
                        if (first == 0L || seq < first) first = seq
                        latest = maxOf(latest, seq)
                        val bubble =
                            stack().apply {
                                pad(10)
                                val source = messageSource(m.optString("source"), m.optBoolean("staff"))
                                val sender = when (source) {
                                    MessageSource.User -> tr("我")
                                    MessageSource.AI -> tr("AI 助手")
                                    MessageSource.System -> tr("系统")
                                    MessageSource.Human -> m.optString("name").takeIf { it.isNotBlank() }
                                        ?.let { tr("客服  {0}", it) } ?: tr("客服")
                                }
                                val system = source == MessageSource.System
                                if (!system) background = box(if (source == MessageSource.User) tint else surface, 14)
                                txt(sender, 12, if (source == MessageSource.AI) accent else hint, center = system)
                                val text = m.optString("text")
                                if (text.isNotEmpty()) {
                                    val body = if (source == MessageSource.User && text == "转人工") tr("转人工") else text
                                    txt(body, if (system) 13 else 15, if (system) hint else ink, 3, center = system)
                                }
                                val file = m.optString("file")
                                if (file.isNotEmpty())
                                    btn(tr("查看图片")) {
                                        call("supportImage", obj("id" to file)) {
                                            val b =
                                                Base64.decode(it.optString("image"), Base64.DEFAULT)
                                            val preview =
                                                ImageView(this@chat).apply {
                                                    setImageBitmap(
                                                        BitmapFactory.decodeByteArray(b, 0, b.size)
                                                    )
                                                    adjustViewBounds = true
                                                }
                                            AlertDialog.Builder(this@chat)
                                                .setView(preview)
                                                .setPositiveButton(tr("关闭"), null)
                                                .show()
                                        }
                                    }
                            }
                        messages.addView(
                            bubble,
                            if (older) 0 else -1,
                            LinearLayout.LayoutParams(FILL, AUTO).apply { topMargin = dp(7) },
                        )
                    }
                    if (older)
                        scroll.post { scroll.scrollTo(0, current + messages.height - height) }
                    else if (atEnd && items.isNotEmpty())
                        scroll.post { scroll.fullScroll(View.FOCUS_DOWN) }
                    val reading = latest
                    scroll.post {
                        val active = atLatest()
                        reportPresence(active)
                        if (!older && atEnd && active && info.optLong("seen") < reading) {
                            Core.worker.execute {
                                runCatching {
                                    Core.call("supportRead", obj("thread" to id, "seq" to reading))
                                }
                            }
                        }
                    }
                    val refreshID = info.optString("refresh_id")
                    if (refreshID.isNotEmpty() && !busy) {
                        call("supportAssist", obj("id" to refreshID)) {
                            applyLines(it)
                            notice(tr("线路列表已刷新"))
                        }
                    }
                }
            }
        }
        refresh = { load(false) }
        resumeChat = {
            val visible = d.isShowing && modal === d && session == alertSession
            if (visible) refresh()
            visible
        }
        activeChat = resumeChat
        toolbar()
        val tick =
            object : Runnable {
                override fun run() {
                    if (d.isShowing && !isDestroyed) {
                        if (!foreground) reportPresence(false)
                        if (foreground && !busy) refresh()
                        Core.main.postDelayed(this, 3200)
                    }
                }
            }
        tick.run()
    }
}
