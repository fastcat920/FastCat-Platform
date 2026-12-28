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

fun MainActivity.chat() = chatWithReport("")

fun MainActivity.chatWithReport(report: String) {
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
        val pendingReceipts = mutableMapOf<Long, () -> Unit>()
        val dayFormat = android.text.format.DateFormat.getMediumDateFormat(this@chatWithReport)
        val clock = android.text.format.DateFormat.getTimeFormat(this@chatWithReport)
        var lastDay = ""
        var firstDivider: android.widget.TextView? = null
        var firstDay = ""
        data class Sender(val source: MessageSource, val actor: String, val name: String)
        data class Edge(val sender: Sender, val at: Long, val title: View?, val row: View) {
            fun groupWith(previous: Edge) {
                if (sender == previous.sender && sender.source != MessageSource.System && at - previous.at in 0L..299L) {
                    title?.visibility = View.GONE
                    (row.layoutParams as LinearLayout.LayoutParams).topMargin = row.context.dp(5)
                }
            }
        }
        var oldest: Edge? = null
        var newest: Edge? = null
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
        lateinit var emojiPanel: ScrollView
        lateinit var emojiSwitch: android.widget.Button
        lateinit var sendButton: android.widget.Button
        lateinit var feedback: android.widget.TextView
        lateinit var newer: android.widget.Button
        val keyboard = getSystemService(android.view.inputmethod.InputMethodManager::class.java)
        var imeHeight = dp(280)
        var unseen = 0
        var pendingKey = ""
        var confirmedSeq = 0L
        fun dismissPanel() {
            emojiPanel.visibility = View.GONE
            emojiSwitch.text = "☺"
            emojiSwitch.contentDescription = tr("表情")
        }
        fun hideInput() {
            dismissPanel()
            keyboard.hideSoftInputFromWindow(draft.windowToken, 0)
            draft.clearFocus()
        }
        val d =
            sheet(tr("在线客服"), onDismiss = {
                if (activeChat === resumeChat) activeChat = null
                reportPresence(false)
            }) {
                controls = slot(context.stack())
                before = btn(tr("查看更早的消息")) { load(true) }.apply { visibility = View.GONE }
                messages = stack().apply { gravity = android.view.Gravity.TOP }
                slot(ScrollView(context).apply { addView(messages) }, FILL, dp((resources.configuration.screenHeightDp * 0.38f).toInt().coerceIn(190, 440)), top = 10)
                newer = btn("", top = 2) {
                    (messages.parent as ScrollView).smoothScrollTo(0,messages.height)
                }.apply { visibility = View.GONE }
                feedback = txt("", 13, hint, 4).apply {
                    background = context.box(tint, 14)
                    pad(12, 8)
                    layoutParams = LinearLayout.LayoutParams(AUTO, AUTO).apply {
                        gravity = android.view.Gravity.END
                        topMargin = dp(6)
                        marginStart = dp(36)
                    }
                    gravity = android.view.Gravity.END
                    visibility = View.GONE
                }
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
                row(10) {
                    background = context.box(context.surface, 20, context.line)
                    pad(5)
                    gravity = android.view.Gravity.BOTTOM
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
                            AUTO,
                            AUTO,
                        ).apply { textSize = 13f; pad(8, 12) }
                    draft = field(tr("输入消息…")).apply {
                        setSingleLine(false)
                        maxLines = 5
                        minimumHeight = context.dp(44)
                        background = null
                        pad(8, 10)
                        layoutParams = LinearLayout.LayoutParams(0, AUTO, 1f)
                    }
                    if (report.isNotEmpty() && report.toByteArray().size <= 6000 && draft.text.isEmpty()) {
                        draft.setText(report)
                        draft.setSelection(report.length)
                    }
                    draft.setOnClickListener { dismissPanel() }
                    emojiSwitch = slot(action("☺") {
                        draft.requestFocus()
                        if (emojiPanel.visibility == View.VISIBLE) {
                            dismissPanel()
                            draft.post { keyboard.showSoftInput(draft, 0) }
                        } else {
                            keyboard.hideSoftInputFromWindow(draft.windowToken,0)
                            emojiPanel.layoutParams.height = imeHeight
                            emojiPanel.visibility = View.VISIBLE
                            emojiSwitch.text = "⌨"
                            emojiSwitch.contentDescription = tr("键盘")
                            emojiPanel.post { emojiPanel.requestRectangleOnScreen(android.graphics.Rect(0,0,emojiPanel.width,emojiPanel.height)) }
                        }
                    },dp(40),dp(44)).apply { pad(0);textSize=22f;contentDescription=tr("表情") }
                    sendButton = slot(
                        action(tr("发送"), true) {
                            if (busy) return@action
                            val text = draft.value
                            if (text.isNotEmpty() || image.isNotEmpty()) {
                                if (previous != text) requestKey = key()
                                previous = text
                                val args = obj("thread" to id, "key" to requestKey, "text" to text)
                                if (image.isNotEmpty()) args.put("image", image)
                                val selected = image
                                val op = requestKey
                                pendingKey = op
                                confirmedSeq = 0L
                                val preview = text.ifEmpty { tr("附件") }
                                feedback.apply {
                                    visibility = View.VISIBLE
                                    this.text = preview + "  ◷"
                                    contentDescription = preview + " " + tr("发送中")
                                    maxLines = 3
                                    setTextColor(context.hint)
                                    setOnClickListener(null)
                                }
                                work({Core.call("supportSend", args)}, error = { code ->
                                    if (pendingKey == op) {
                                        feedback.text = preview + "  ❗ " + tr("重试发送")
                                        feedback.contentDescription = tr("重试发送")
                                        feedback.setTextColor(android.graphics.Color.rgb(210,62,60))
                                        feedback.setOnClickListener {
                                            if (op == requestKey && draft.value == text && image == selected) sendButton.performClick()
                                            else feedback.visibility = View.GONE
                                        }
                                    }
                                    if (code == "unauthorized") fail(code)
                                }) {
                                    if (pendingKey == op) {
                                        confirmedSeq = it.optLong("seq")
                                        feedback.text = preview + "  ✓"
                                        feedback.contentDescription = preview + " " + tr("已发送")
                                    }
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
                        AUTO,
                        AUTO,
                    )
                }
                emojiPanel = slot(ScrollView(context).apply {
                    visibility=View.GONE
                    addView(stack().apply {
                        "😀 😃 😄 😁 😆 😅 😂 🤣 😊 🙂 🙃 😉 😍 🥰 😘 😎 🤔 🧐 😮 😯 😱 😢 😭 😓 😬 🥹 😔 😤 😡 🤯 😴 🫡 👍 👎 👌 🙌 👏 🤝 🙏 💪 👋 🤗 🤞 🫶 ❤️ 💙 💚 💛 🎉 🎊 ✨ 🔥 💡 ✅ ❌ ⚠️ ❓ 💬 📱 💻 🌐 🔗 🐱 🚀 ⌫".split(" ").chunked(7).forEach { symbols ->
                            row(0) {
                                symbols.forEach { symbol ->
                                    slot(action(symbol) {
                                        val start = minOf(draft.selectionStart,draft.selectionEnd).coerceAtLeast(0)
                                        val end = maxOf(draft.selectionStart,draft.selectionEnd).coerceAtLeast(start)
                                        if(symbol=="⌫"){
                                            val from = if(start==end && start>0) Character.offsetByCodePoints(draft.text,start,-1) else start
                                            draft.text.delete(from,end)
                                        } else draft.text.replace(start,end,symbol)
                                    },0,dp(46),1f).apply { pad(0); textSize=22f; background=null }
                                }
                                repeat(7-symbols.size) { slot(View(context),0,dp(46),1f) }
                            }
                        }
                    })
                },FILL,imeHeight)
            }
        val scroll = messages.parent as ScrollView
        val visibleFrame = android.graphics.Rect()
        draft.viewTreeObserver.addOnGlobalLayoutListener {
            if (draft.hasFocus() && emojiPanel.visibility!=View.VISIBLE) {
                draft.getWindowVisibleDisplayFrame(visibleFrame)
                val h = if (android.os.Build.VERSION.SDK_INT >= 30) {
                    draft.rootWindowInsets?.let { insets ->
                        val ime = insets.getInsets(android.view.WindowInsets.Type.ime()).bottom
                        val bar = insets.getInsets(android.view.WindowInsets.Type.navigationBars()).bottom
                        ime - bar
                    } ?: 0
                } else resources.displayMetrics.heightPixels - visibleFrame.bottom
                if (h > dp(120)) imeHeight = h
            }
        }
        d.window?.let { win ->
            val original = win.callback
            win.callback = object: android.view.Window.Callback by original {
                override fun dispatchTouchEvent(event: android.view.MotionEvent): Boolean {
                    if (event.actionMasked == android.view.MotionEvent.ACTION_DOWN) {
                        val loc = IntArray(2)
                        fun inside(view:View):Boolean {
                            view.getLocationOnScreen(loc)
                            return view.isShown && event.rawX>=loc[0] && event.rawX<loc[0]+view.width &&
                                event.rawY>=loc[1] && event.rawY<loc[1]+view.height
                        }
                        if (!inside(draft) && !inside(emojiSwitch) && !inside(emojiPanel)) hideInput()
                    }
                    return original.dispatchTouchEvent(event)
                }
            }
        }
        fun atLatest(): Boolean {
            if (!synced || !foreground || !d.isShowing || !scroll.hasWindowFocus() ||
                isDestroyed || info.optBoolean("closed") || scroll.canScrollVertically(1)
            ) return false
            val rect = android.graphics.Rect()
            return scroll.getLocalVisibleRect(rect) && rect.bottom >= scroll.height
        }
        scroll.viewTreeObserver.addOnWindowFocusChangeListener { reportPresence(it && atLatest()) }
        scroll.viewTreeObserver.addOnScrollChangedListener {
            if (atLatest()) { unseen=0; newer.visibility=View.GONE }
            reportPresence(atLatest())
        }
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
                            if (busy || !this@chatWithReport.foreground || !d.isShowing || isFinishing || isDestroyed) return@action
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
                        AlertDialog.Builder(this@chatWithReport)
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
            controls.txt(info.optString("owner").ifBlank { tr("客服") }, 14, hint, 10)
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
                    val readThrough = info.optLong("peer_seen")
                    pendingReceipts.keys.filter { it <= readThrough }.forEach { pendingReceipts.remove(it)?.invoke() }
                    toolbar()
                    synced = true
                    val atEnd = latest == 0L || !scroll.canScrollVertically(1)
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
                        if (pendingKey.isNotEmpty() && (confirmedSeq == seq || page.optJSONObject("own_keys")?.optString(seq.toString()) == pendingKey)) {
                            if (draft.value == previous && requestKey == pendingKey) {
                                draft.setText("")
                                image = ""
                                attach.text = tr("添加图片")
                                requestKey = key()
                            }
                            pendingKey = ""
                            feedback.visibility = View.GONE
                        }
                        if (!older && !atEnd && m.optBoolean("staff")) unseen++
                        val date = java.util.Date(m.optLong("at") * 1000)
                        val day = dayFormat.format(date)
                        val addDay = older || lastDay != day
                        if (older && day == firstDay) firstDivider?.let { messages.removeView(it) }
                        if (!older) lastDay = day
                        val source = messageSource(m.optString("source"), m.optBoolean("staff"))
                        var heading: View? = null
                        val bubble =
                            stack().apply {
                                pad(13, 10)
                                val sender = when (source) {
                                    MessageSource.User -> tr("我")
                                    MessageSource.AI -> tr("AI 助手")
                                    MessageSource.System -> tr("系统")
                                    MessageSource.Human -> m.optString("name").ifBlank { tr("客服") }
                                }
                                val system = source == MessageSource.System
                                if (!system) background = box(if (source == MessageSource.User) tint else surface, 14)
                                val own = source == MessageSource.User
                                if (!system && !own) {
                                    val ref = page.optJSONObject("speakers")?.optString(seq.toString()).orEmpty()
                                    val photo = page.optJSONObject("portraits")?.optString(ref).orEmpty()
                                    heading = slot(stack(true).apply {
                                        gravity = android.view.Gravity.CENTER_VERTICAL
                                        val bitmap = if(photo.isEmpty()) null else runCatching {
                                            val bytes = Base64.decode(photo,Base64.DEFAULT)
                                            BitmapFactory.decodeByteArray(bytes,0,bytes.size)
                                        }.getOrNull()
                                        if(bitmap!=null) slot(ImageView(context).apply {
                                            setImageBitmap(bitmap)
                                            scaleType=ImageView.ScaleType.CENTER_CROP
                                            background=box(surface,14)
                                            clipToOutline=true
                                        },dp(28),dp(28))
                                        else slot(label(if(source==MessageSource.AI) "✦" else "🎧",17,accent),AUTO,AUTO)
                                        txt("  "+sender,12,if(source==MessageSource.AI) accent else hint,bold=true)
                                    })
                                }
                                val text = m.optString("text")
                                val body = if (own && text == "转人工") tr("转人工") else text
                                val line = txt(body, if(system) 13 else 15, if(system) hint else ink,3,center=system)
                                val file = m.optString("file")
                                if (file.isNotEmpty())
                                    btn(tr("查看图片")) {
                                        call("supportImage", obj("id" to file)) {
                                            val b =
                                                Base64.decode(it.optString("image"), Base64.DEFAULT)
                                            val preview =
                                                ImageView(this@chatWithReport).apply {
                                                    setImageBitmap(
                                                        BitmapFactory.decodeByteArray(b, 0, b.size)
                                                    )
                                                    adjustViewBounds = true
                                                }
                                            AlertDialog.Builder(this@chatWithReport)
                                                .setView(preview)
                                                .setPositiveButton(tr("关闭"), null)
                                                .show()
                                        }
                                    }
                                val stamp = clock.format(date)
                                val footer = if(file.isEmpty()) line else txt("",12,hint,4)
                                fun receipt(read:Boolean) {
                                    val prefix = if(file.isEmpty()) body else ""
                                    val suffix = "  "+stamp+if(!own) "" else if(read) " ✓✓" else " ✓"
                                    footer.text = android.text.SpannableString(prefix+suffix).apply {
                                        setSpan(android.text.style.RelativeSizeSpan(0.8f),prefix.length,length,33)
                                        setSpan(android.text.style.ForegroundColorSpan(hint),prefix.length,length,33)
                                    }
                                    if(own) footer.contentDescription = prefix+" "+stamp+" "+if(read)tr("已读") else tr("已发送")
                                }
                                receipt(seq<=readThrough)
                                if(own && seq>readThrough) pendingReceipts[seq]={receipt(true)}
                            }
                        messages.addView(
                            bubble,
                            if (older) 0 else -1,
                            LinearLayout.LayoutParams(AUTO, AUTO).apply {
                                topMargin = dp(10)
                                when (source) {
                                    MessageSource.User -> { gravity = android.view.Gravity.END; marginStart = dp(36) }
                                    MessageSource.System -> gravity = android.view.Gravity.CENTER_HORIZONTAL
                                    else -> { gravity = android.view.Gravity.START; marginEnd = dp(36) }
                                }
                            },
                        )
                        val edge = Edge(Sender(source, m.optString("actor"), m.optString("name")), m.optLong("at"), heading, bubble)
                        if (older && day == firstDay) oldest?.groupWith(edge)
                        if (!older && !addDay) newest?.let { edge.groupWith(it) }
                        if (older || oldest == null) oldest = edge
                        if (!older) newest = edge
                        if (addDay) {
                            val divider = label(day, 12, hint).apply {
                                gravity = android.view.Gravity.CENTER
                                pad(0, 10)
                            }
                            messages.addView(divider, if (older) 0 else messages.childCount - 1)
                            if (older || firstDivider == null) {
                                firstDivider = divider
                                firstDay = day
                            }
                        }
                    }
                    if (!older && !atEnd && unseen>0) {
                        newer.text = "↓ "+tr("{0} 条新消息",unseen)
                        newer.visibility = View.VISIBLE
                    }
                    if (older)
                        scroll.post { scroll.scrollTo(0, current + messages.height - height) }
                    else if (atEnd && items.isNotEmpty())
                        scroll.post { scroll.scrollTo(0, messages.height) }
                    val reading = latest
                    scroll.post {
                        val active = atLatest()
                        reportPresence(active)
                        if (!older && atEnd && active && info.optLong("seen") < reading) {
                            Core.worker.execute {
                                runCatching {
                                    Core.call("supportRead", obj("thread" to id, "seq" to reading))
                                }.onSuccess {
                                    Core.main.post {
                                        if (session == alertSession && logged && !isDestroyed && !isFinishing) {
                                            if (latest == reading && unread > 0) {
                                                unread = 0
                                                render()
                                            }
                                            syncAlerts()
                                        }
                                    }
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
