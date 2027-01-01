package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color
import android.text.SpannableString
import android.text.Spanned
import android.text.format.DateFormat
import android.text.style.ForegroundColorSpan
import android.text.style.RelativeSizeSpan
import android.util.Base64
import android.view.Gravity
import android.view.View
import android.widget.*
import org.json.JSONObject
import java.util.Date

private fun decodePhoto(data: String, maxSize: Int): Bitmap? {
    if (data.isEmpty()) return null
    return runCatching {
        val bytes = Base64.decode(data, Base64.DEFAULT)
        val options = BitmapFactory.Options().apply { inJustDecodeBounds = true; inSampleSize = 1 }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
        if (options.outWidth <= 0 || options.outHeight <= 0) return null
        options.inJustDecodeBounds = false
        while (maxOf(options.outWidth, options.outHeight) / options.inSampleSize > maxSize)
            options.inSampleSize *= 2
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
    }.getOrNull()
}

internal fun LinearLayout.portrait(encoded: String, ai: Boolean, size: Int) {
    val bitmap = decodePhoto(encoded, context.dp(size * 2))
    val avatar = if (ai && bitmap == null) context.label("✦", size / 2, context.accent).apply {
        gravity = Gravity.CENTER
    } else ImageView(context).apply {
        if (bitmap != null) {
            setImageBitmap(bitmap)
            scaleType = ImageView.ScaleType.CENTER_CROP
        } else {
            setImageResource(R.drawable.ic_headset)
            setColorFilter(context.accent)
            pad(size / 4)
        }
    }
    avatar.background = context.box(context.surface, size)
    avatar.clipToOutline = true
    avatar.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
    slot(avatar, context.dp(size), context.dp(size))
}

internal fun quotePreview(message: JSONObject): String {
    val name = message.optString("name").ifBlank {
        if (message.optString("source") == "ai") tr("AI 助手") else if (message.optBoolean("staff")) tr("客服") else tr("我")
    }
    return name + " · " + message.optString("text").take(160).ifBlank { tr("附件") }
}

private enum class Delivery(val symbol: String) { Sending("◷"), Sent("✓"), Read("✓✓"), Failed("!") }

private fun TextView.stamped(body: String, stamp: String, outgoing: Delivery?) {
    val status = when (outgoing) {
        Delivery.Sending -> tr("发送中")
        Delivery.Sent -> tr("已发送")
        Delivery.Read -> tr("已读")
        Delivery.Failed -> tr("重试发送")
        null -> ""
    }
    val marker = when (outgoing) {
        null -> ""
        Delivery.Failed -> " ! " + status
        else -> " " + outgoing.symbol
    }
    val detail = (if (body.isBlank()) "" else "  ") + stamp.replace(' ', ' ') + marker
    contentDescription = listOf(body, stamp, status).filter(String::isNotEmpty).joinToString(" ")
    text = SpannableString(body + detail).apply {
        setSpan(RelativeSizeSpan(0.78f), body.length, length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        val tone = if (outgoing == null) context.hint else Color.argb(220, 255, 255, 255)
        setSpan(ForegroundColorSpan(tone), body.length, length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
    }
}

internal class MemberHistory(private val owner: MainActivity, private val timeline: ConversationViewport) {
    private val days = DateFormat.getMediumDateFormat(owner)
    private val clock = DateFormat.getTimeFormat(owner)
    private val messages = timeline.history
    private var currentRound = 0L
    private var closed = false
    private var firstDay = ""
    private var lastDay = ""
    private var firstDivider: View? = null
    private var oldest: Edge? = null
    private var newest: Edge? = null
    var latest = 0L
        private set
    var first = 0L
        private set
    private val receipts = mutableMapOf<Long, () -> Unit>()
    private val outbox = mutableMapOf<String, Pending>()

    private data class Pending(val view: TextView, val preview: String, val time: String, var seq: Long = 0)
    private data class Edge(val sender: ChatSender, val title: View?, val row: View, val bubble: ChatBubble?) {
        fun groupWith(previous: Edge) {
            if (sender.continues(previous.sender)) {
                previous.bubble?.tail = false
                title?.visibility = View.GONE
                (row.layoutParams as LinearLayout.LayoutParams).topMargin = row.context.dp(4)
            }
        }
    }

    private fun params(source: MessageSource) = LinearLayout.LayoutParams(AUTO, AUTO).apply {
        topMargin = owner.dp(9)
        when (source) {
            MessageSource.User -> { gravity = Gravity.END; marginStart = owner.dp(42) }
            MessageSource.System -> gravity = Gravity.CENTER_HORIZONTAL
            else -> { gravity = Gravity.START; marginEnd = owner.dp(42) }
        }
    }

    private fun View.styleBubble(own: Boolean) {
        val fill = if (own) Color.parseColor(FCBrand.brand) else context.tone("#F0F0F0", "#323232")
        background = ChatBubble(own, fill, resources.displayMetrics.density)
        setPadding(context.dp(if (own) 13 else 19), context.dp(9),
            context.dp(if (own) 19 else 13), context.dp(9))
    }

    fun showPending(post: Outgoing) {
        val pending = outbox.getOrPut(post.key) {
            val view = owner.label("", 16, Color.WHITE).apply { styleBubble(true) }
            messages.addView(view, params(MessageSource.User))
            Pending(view, post.text.ifEmpty { tr("附件") }, clock.format(Date()))
        }
        updatePendingTails()
        pending.view.setOnClickListener(null)
        pending.view.isClickable = false
        pending.view.stamped(pending.preview, pending.time, Delivery.Sending)
        timeline.bottom()
    }

    private fun updatePendingTails() {
        if (newest?.sender?.source == MessageSource.User) newest?.bubble?.tail = outbox.isEmpty()
        outbox.values.forEachIndexed { index, item ->
            (item.view.background as? ChatBubble)?.tail = index == outbox.size - 1
        }
    }

    fun sent(key: String, seq: Long) {
        val pending = outbox[key] ?: return
        pending.seq = seq
        pending.view.stamped(pending.preview, pending.time, Delivery.Sent)
    }

    fun failed(post: Outgoing, retry: () -> Unit) {
        val pending = outbox[post.key] ?: return
        pending.view.stamped(pending.preview, pending.time, Delivery.Failed)
        pending.view.setOnClickListener { retry() }
    }

    fun apply(page: JSONObject, older: Boolean) {
        if (!older) {
            currentRound = page.part("thread").optLong("round")
            closed = page.part("thread").optBoolean("closed")
        }
        val readThrough = page.part("thread").optLong("peer_seen")
        receipts.keys.filter { it <= readThrough }.forEach { receipts.remove(it)?.invoke() }
        val items = page.list("messages")
        if (older && items.isNotEmpty()) timeline.prepend()
        if (older || latest == 0L)
            timeline.before.visibility = if (page.optBoolean("more")) View.VISIBLE else View.GONE
        var incoming = 0
        for (message in if (older) items.asReversed() else items) {
            val seq = message.optLong("seq")
            if (seq <= 0 || older && seq >= first || !older && seq <= latest) continue
            if (first == 0L || seq < first) first = seq
            latest = maxOf(latest, seq)
            val key = page.optJSONObject("own_keys")?.optString(seq.toString()).orEmpty()
            val pending = outbox.remove(key) ?: outbox.entries.firstOrNull { it.value.seq == seq }?.let { outbox.remove(it.key) }
            if (pending != null) messages.removeView(pending.view)
            val source = messageSource(message.optString("source"), message.optBoolean("staff"))
            if (!older && (source == MessageSource.Human || source == MessageSource.AI)) incoming++
            val date = Date(message.optLong("at") * 1000)
            val day = days.format(date)
            val addDay = older || lastDay != day
            if (older && day == firstDay) firstDivider?.let { messages.removeView(it) }
            if (!older) lastDay = day
            val edge = bubble(page, message, source, seq, clock.format(date), readThrough)
            messages.addView(edge.row, if (older) 0 else -1, params(source))
            if (older && day == firstDay) oldest?.groupWith(edge)
            if (!older && !addDay) newest?.let { edge.groupWith(it) }
            if (older || oldest == null) oldest = edge
            if (!older) newest = edge
            if (addDay) {
                val divider = owner.label(day, 12, owner.hint).apply { gravity = Gravity.CENTER; pad(0, 9) }
                messages.addView(divider, if (older) 0 else messages.childCount - 1,
                    LinearLayout.LayoutParams(FILL, AUTO))
                if (older || firstDivider == null) {
                    firstDivider = divider
                    firstDay = day
                }
            }
        }
        updatePendingTails()
        timeline.incoming(incoming)
    }

    private fun bubble(
        page: JSONObject, item: JSONObject, source: MessageSource, seq: Long, stamp: String, readThrough: Long,
    ): Edge {
        val system = source == MessageSource.System
        val own = source == MessageSource.User
        val sender = when (source) {
            MessageSource.User -> tr("我")
            MessageSource.AI -> tr("AI 助手")
            MessageSource.System -> tr("系统")
            MessageSource.Human -> item.optString("name").ifBlank { tr("客服") }
        }
        val text = item.optString("text")
        val body = if (own && text == "转人工") tr("转人工") else text
        val file = item.optString("file")
        var title: View? = null
        val row = owner.stack()
        if (!system && !own) {
            // The assigned agent's portrait belongs to the conversation header.
            title = row.slot(owner.stack(true).apply {
                pad(6, 3)
                if (source == MessageSource.AI) {
                    slot(context.label("✦", 14, context.hint), AUTO)
                } else {
                    slot(ImageView(context).apply {
                        setImageResource(R.drawable.ic_headset)
                        setColorFilter(context.hint)
                        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
                    }, context.dp(15), context.dp(15))
                }
                slot(Space(context), context.dp(5), 1)
                slot(context.label(sender, 13, context.hint, true), AUTO)
            }, AUTO)
        }
        val card = row.slot(owner.stack(), AUTO).apply {
            if (!system) styleBubble(own) else pad(8, 5)
            val ink = when { system -> context.hint; own -> Color.WHITE; else -> context.ink }
            val quote = page.optJSONObject("quotes")?.optJSONObject(seq.toString())
            if (quote != null) {
                slot(context.label(quotePreview(quote), 13, if (own) Color.WHITE else context.accent).apply {
                    background = context.box(if (own) 0x24FFFFFF else 0x14797979, 9)
                    pad(8, 5)
                    maxLines = 2
                    ellipsize = android.text.TextUtils.TruncateAt.END
                }, AUTO)
                slot(Space(context), 1, context.dp(4))
            }
            if (file.isNotEmpty()) {
                if (body.isNotBlank()) txt(body, 16, ink)
                slot(context.action(tr("查看附件"), size = ActionSize.Small) { showPhoto(file) }, AUTO)
            }
            val line = slot(context.label("", if (system) 13 else 16, ink), AUTO)
            if (!system) setOnLongClickListener {
                val copy = tr("复制")
                val reply = tr("引用回复")
                val options = buildList {
                    if (timeline.composer.verified && currentRound == item.optLong("round") && !closed) add(reply)
                    if (body.isNotBlank()) add(copy)
                }
                if (options.isEmpty()) return@setOnLongClickListener false
                AlertDialog.Builder(owner).setItems(options.toTypedArray()) { _, index ->
                    if (options[index] == copy) owner.copy(sender, body)
                    else if (!closed && currentRound == item.optLong("round")) timeline.composer.reply(item)
                }.show()
                true
            }
            val prefix = if (file.isEmpty()) body else ""
            line.stamped(prefix, stamp, when {
                !own -> null
                seq <= readThrough -> Delivery.Read
                else -> Delivery.Sent
            })
            if (own && seq > readThrough) receipts[seq] = { line.stamped(prefix, stamp, Delivery.Read) }
        }
        val identity = ChatSender(source, item.optLong("round"), sender, item.optString("actor"))
        return Edge(identity, title, row, card.background as? ChatBubble)
    }

    private fun showPhoto(id: String) {
        owner.call("supportImage", obj("id" to id)) { result ->
            if (!messages.isShown) return@call
            val data = result.optString("image")
            if (result.optString("type") == "text/plain") {
                val text = runCatching { String(Base64.decode(data, Base64.DEFAULT), Charsets.UTF_8) }.getOrNull()
                if (text == null) { owner.fail("unavailable"); return@call }
                val preview = ScrollView(owner).apply {
                    addView(owner.label(text, 14, owner.ink).apply {
                        pad(16, 12)
                        setTextIsSelectable(true)
                    })
                }
                AlertDialog.Builder(owner).setTitle(tr("附件")).setView(preview)
                    .setPositiveButton(tr("关闭"), null).show()
                return@call
            }
            val image = decodePhoto(data, 2048)
            if (image == null) { owner.fail("image_size"); return@call }
            val preview = ImageView(owner).apply {
                setImageBitmap(image)
                adjustViewBounds = true
                contentDescription = tr("附件")
            }
            AlertDialog.Builder(owner).setView(preview).setPositiveButton(tr("关闭"), null).show()
        }
    }
}
