package com.fastcat.platform.fastcat

import android.app.Dialog
import android.net.Uri
import android.os.SystemClock
import android.util.Base64
import android.view.Gravity
import android.view.View
import android.widget.*
import java.io.ByteArrayOutputStream
import org.json.JSONObject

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
    if (activeChat?.invoke() == true || busy) return
    MemberConversation(this).show(report)
}

private class MemberConversation(private val owner: MainActivity) {
    private val session = owner.alertSession
    private lateinit var dialog: Dialog
    private lateinit var header: LinearLayout
    private lateinit var composer: MemberComposer
    private lateinit var viewport: ConversationViewport
    private lateinit var history: MemberHistory
    private lateinit var tools: ConversationTools
    private lateinit var syncHint: TextView
    private val slow = Runnable { if (visible && !synced) syncHint.visibility = View.VISIBLE }
    private val persist = Runnable { saveDraft() }
    private fun saveDraft() {
        if (::chat.isInitialized && owner.logged && session == owner.alertSession)
            composer.snapshot(chat)?.let(Core::saveChatDraft)
    }
    private lateinit var chat: JSONObject
    private val id get() = chat.optString("id")
    private var checking = false
    private var followUp = false
    private var synced = false
    private var reading = 0L
    private var seen = 0L
    private var viewing = false
    private var renewAt = 0L
    private val visible get() = dialog.isShowing && owner.modal === dialog && owner.logged &&
        !owner.isDestroyed && !owner.isFinishing && owner.alertSession == session &&
        owner.features.optBoolean("support") && !owner.mandatory

    private val resume: () -> Boolean = {
        if (visible && ::chat.isInitialized) load()
        visible
    }
    private val tick = object : Runnable {
        override fun run() {
            if (!visible) return
            if (!owner.foreground) presence(false)
            else if (!owner.busy && !checking) load()
            Core.main.postDelayed(this, 3200)
        }
    }

    fun show(report: String) {
        composer = MemberComposer(owner, report, ::send)
        viewport = ConversationViewport(owner, composer, ::readIfVisible) { load(older = true) }
        history = MemberHistory(owner, viewport)
        dialog = owner.memberPage(tr("在线客服"), plain = true, onDismiss = {
            if (::tools.isInitialized) tools.closeRemote()
            Core.main.removeCallbacks(tick)
            Core.main.removeCallbacks(slow)
            Core.main.removeCallbacks(persist)
            saveDraft()
            if (owner.activeChat === resume) owner.activeChat = null
            if (::chat.isInitialized) presence(false)
            if (owner.logged && session == owner.alertSession && !owner.isDestroyed && !owner.isFinishing &&
                owner.modal == null && !owner.busy) owner.render()
        }, beforeMeasure = { height ->
            val available = composer.fitInput(height)
            composer.compact = available in 1..owner.dp(390)
            header.visibility = if (available in 1..owner.dp(295) && viewport.visibility == View.VISIBLE)
                View.GONE else View.VISIBLE
        }) {
            header = slot(context.stack())
            separator(16)
            syncHint = slot(context.label(tr("正在同步消息…"), 12, context.hint).apply {
                visibility = View.GONE
                gravity = Gravity.CENTER
                pad(0, 4)
            })
            slot(viewport, FILL, 0, 1f)
            slot(composer.palette, FILL, 0)
        }
        owner.activeChat = resume
        tools = ConversationTools(owner, header, { visible }, { load() })
        composer.edited = {
            Core.main.removeCallbacks(persist)
            Core.main.postDelayed(persist, 300)
        }
        Core.main.postDelayed(slow, 1000)
        Core.cachedConversation(obj()) { page ->
            if (!visible) return@cachedConversation
            val stored = page.part("thread")
            if (stored.optString("id").isEmpty()) {
                open()
            } else {
                chat = stored
                val draft = page.part("draft")
                if (draft.optString("thread") == id && draft.optLong("round") == chat.optLong("round"))
                    composer.restore(draft)
                tools.update(chat, verified = false)
                history.apply(page, false)
                tick.run()
            }
        }
    }

    private fun endHint() {
        Core.main.removeCallbacks(slow)
        syncHint.visibility = View.GONE
    }

    private fun open() {
        if (!visible) return
        if (owner.busy) {
            Core.main.postDelayed({ open() }, 150)
            return
        }
        header.removeAllViews()
        owner.work({ Core.call("supportOpen") }, error = { code ->
            if (visible) {
                endHint()
                header.btn(tr("消息同步失败，点击重试")) { open() }
                if (code == "unauthorized") owner.fail(code)
            }
        }) { initial ->
            if (!visible) return@work
            chat = initial
            tools.update(chat, verified = false)
            tick.run()
        }
    }

    private fun presence(active: Boolean) {
        val now = SystemClock.elapsedRealtime()
        if (!::chat.isInitialized || viewing == active && (!active || now < renewAt)) return
        viewing = active
        renewAt = now + 15_000
        val thread = id
        Core.worker.execute {
            runCatching { Core.call("supportPresence", obj("thread" to thread, "visible" to active)) }
        }
    }

    private fun readIfVisible() {
        if (!::dialog.isInitialized || !visible || !::chat.isInitialized) return
        val present = synced && owner.foreground && viewport.atBottom
        presence(present && !chat.optBoolean("closed"))
        val latest = history.latest
        if (!present || reading != 0L || latest <= seen || latest <= 0) return
        reading = latest
        val thread = id
        Core.worker.execute {
            val ok = runCatching { Core.call("supportRead", obj("thread" to thread, "seq" to latest)) }.isSuccess
            Core.main.post {
                reading = 0L
                if (!ok || owner.alertSession != session || !owner.logged || owner.isDestroyed || owner.isFinishing) return@post
                seen = maxOf(seen, latest)
                if (visible && history.latest == latest && owner.unread > 0) {
                    owner.chatCountReady = true
                    owner.unread = 0
                    owner.cacheCounts()
                    if (owner.modal == null) owner.render()
                }
                if (history.latest > latest) readIfVisible()
            }
        }
    }

    private fun send(post: Outgoing): Boolean {
        if (!visible || !synced || !owner.foreground || owner.busy || composer.sending || !::chat.isInitialized) return false
        if (post.replyTo > 0 && post.round != chat.optLong("round")) return false
        val args = obj("thread" to id, "key" to post.key, "text" to post.text)
        if (post.image.isNotEmpty()) args.put("image", post.image)
        if (post.replyTo > 0) args.put("reply_to", post.replyTo).put("round", post.round)
        composer.sending = true
        history.showPending(post)
        owner.work({ Core.call("supportSend", args) }, error = { code ->
            if (visible) {
                composer.sending = false
                history.failed(post) { send(post) }
                if (code == "unauthorized") owner.fail(code)
                else load()
            }
        }) {
            if (visible) {
                composer.sending = false
                history.sent(post.key, it.optLong("seq"))
                load()
            }
        }
        return true
    }

    private fun load(older: Boolean = false) {
        if (!visible || !owner.foreground || !::chat.isInitialized) return
        if (checking) {
            if (!older) followUp = true
            return
        }
        checking = true
        viewport.before.isEnabled = false
        val args = obj("thread" to id)
        val cursor = history.latest
        if (older) {
            args.put("before", history.first)
            Core.cachedConversation(args) { page ->
                if (!visible) return@cachedConversation
                val stored = page.part("thread")
                if (stored.optString("id") == id && stored.optLong("round") == chat.optLong("round") &&
                    page.list("messages").isNotEmpty()) {
                    checking = false
                    viewport.before.isEnabled = true
                    history.apply(page, true)
                    if (followUp) { followUp = false; load() }
                } else fetch(args, true, cursor)
            }
            return
        }
        // Request a live copy of any unread authorization prompt, never act on a cached one.
        val after = if (!synced && chat.optInt("unread") > 0) history.first - 1 else cursor
        if (after > 0) args.put("after", after)
        fetch(args, false, cursor)
    }

    private fun fetch(args: JSONObject, older: Boolean, cursor: Long) {
        Core.worker.execute {
            val response = runCatching { Core.call("supportMessages", args) }
            Core.main.post {
                checking = false
                if (!visible) return@post
                viewport.before.isEnabled = true
                if (!owner.foreground) return@post
                endHint()
                val page = response.getOrElse {
                    synced = false
                    presence(false)
                    composer.verified = false
                    val code = (it as? Failure)?.code
                    if (code in listOf("unauthorized", "not_found", "forbidden", "disabled")) {
                        dialog.dismiss()
                        if (code == "unauthorized") owner.fail(code)
                        else owner.fail(code ?: "unavailable")
                    } else tools.retry()
                    return@post
                }
                val next = page.part("thread")
                if (next.optString("id") != id) {
                    synced = false
                    composer.verified = false
                    presence(false)
                    tools.retry()
                    return@post
                }
                if (chat.optLong("round") != next.optLong("round")) composer.changeRound()
                else if (next.optBoolean("closed") && !chat.optBoolean("closed")) composer.reply(null, false)
                chat = next
                seen = maxOf(seen, chat.optLong("seen"))
                tools.update(chat, verified = !older || synced)
                history.apply(page, older)
                if (!older) {
                    synced = true
                    composer.verified = true
                    tools.assistance(page, history.latest)
                }
                // A fresh signal can arrive while we are fetching a page. Drain
                // additional pages only when the forward cursor really advanced.
                if (followUp || !older && cursor > 0 && history.latest > cursor && page.optBoolean("more")) {
                    followUp = false
                    load()
                }
            }
        }
    }
}
