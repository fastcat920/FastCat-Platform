package com.fastcat.platform.fastcat

import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.drawable.InsetDrawable
import android.graphics.drawable.RippleDrawable
import android.text.Editable
import android.text.InputType
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.view.inputmethod.InputMethodManager
import android.widget.*
import org.json.JSONObject

internal data class Outgoing(
    val text: String, val image: String, val key: String = key(),
    val replyTo: Long = 0L, val round: Long = 0L,
)

// The emoji palette and the IME share one EditText. Changing panels never
// replaces its input connection, cursor or selection.
internal class MemberComposer(
    private val owner: MainActivity, report: String, private val send: (Outgoing) -> Boolean,
) : LinearLayout(owner) {
    private val keyboard = context.getSystemService(InputMethodManager::class.java)
    private val size = context.dp(FCLayout.touch)
    private val draft = EditText(owner).apply {
        hint = tr("输入消息…")
        setHintTextColor(context.hint)
        setTextColor(context.ink)
        textSize = 16f
        background = null
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES
        maxLines = 5
        minHeight = size
        gravity = Gravity.CENTER_VERTICAL
        pad(0, 9)
        if (report.isNotBlank() && report.toByteArray().size <= 6000) {
            setText(report)
            setSelection(report.length)
        }
    }
    var verified = false
        set(value) { field = value; updateActions() }
    var edited: () -> Unit = {}
    private var diagnostic = report.isNotEmpty()
    private var quote: JSONObject? = null
    private var restoredDraft = false
    val reference = owner.stack(true).apply {
        visibility = GONE
        pad(10, 2)
        background = context.box(context.card, 16)
    }
    fun reply(message: JSONObject?, focus: Boolean = true) {
        quote = message
        reference.removeAllViews()
        reference.visibility = if (message != null) VISIBLE else GONE
        if (message != null) {
            reference.slot(context.label(quotePreview(message), 14, context.ink).apply {
                maxLines = 2
                ellipsize = android.text.TextUtils.TruncateAt.END
            }, 0, AUTO, 1f)
            reference.slot(owner.roundAction(tr("取消引用"), R.drawable.ic_close, 18) { reply(null) }, size, size)
            if (focus) showKeyboard()
        }
        edited()
    }

    fun restore(saved: JSONObject) {
        if (diagnostic || draft.text.isNotEmpty()) return
        draft.setText(saved.optString("text"))
        restoredDraft = true
        draft.setSelection(draft.length())
        saved.optJSONObject("quote")?.let { reply(it, false) }
    }

    fun changeRound() {
        if (restoredDraft) draft.text.clear()
        reply(null, false)
    }

    fun snapshot(thread: JSONObject): JSONObject? {
        if (diagnostic || thread.optString("id").isBlank()) return null
        return obj("thread" to thread.optString("id"), "round" to thread.optLong("round"),
            "text" to draft.text.toString(), "reply_to" to (quote?.optLong("seq") ?: 0L)).also { data ->
            quote?.let { data.put("quote", it) }
        }
    }

    val attach = owner.roundAction(tr("添加图片"), R.drawable.ic_photo, 23) { pick() }
    private val emoji = ImageButton(owner).apply {
        setImageResource(R.drawable.ic_smile)
        contentDescription = tr("表情")
        setColorFilter(context.hint)
        background = null
        pad(13)
        scaleType = ImageView.ScaleType.FIT_CENTER
        setOnClickListener { toggleEmoji() }
    }
    private var imeHeight = context.dp(270)
    private var fullHeight = 0
    private var awaitingKeyboard = false
    private val releasePalette = Runnable {
        // A hardware keyboard or an IME that declined the request will not resize us.
        if (awaitingKeyboard) closePalette()
    }
    private var image = ""
    val submit = owner.roundAction(tr("发送"), R.drawable.ic_send, 22) {
        val outgoing = Outgoing(draft.value, image, replyTo = quote?.optLong("seq") ?: 0L,
            round = quote?.optLong("round") ?: 0L)
        if ((outgoing.text.isNotEmpty() || image.isNotEmpty()) && send(outgoing)) {
            image = ""
            draft.text.clear()
            reply(null)
            updateActions()
        }
    }
    val palette = ScrollView(owner).apply {
        visibility = GONE
        addView(context.stack().apply {
            val symbols = "😀 😂 😊 😅 😍 🤔 😭 😇 😕 😔 😢 😮 😡 🙏 👍 👎 👌 👋 💪 🤝 ❤️ 🎉 ✨ 🔥 💯 ✅ ❓ 🙌 💬 📱 💻 🌐 🔗 🐱 🚀 ⌫"
                .split(" ").distinct()
            val columns = ((resources.configuration.screenWidthDp / FCLayout.touch).coerceIn(5, 8))
            symbols.chunked(columns).forEach { line ->
                row {
                    line.forEach { symbol ->
                        slot(context.action(symbol) { insert(symbol) }, 0, AUTO, 1f).apply {
                            pad(0, 2)
                            minimumWidth = 0
                            textSize = 21f
                            background = null
                            if (symbol == "⌫") contentDescription = tr("删除表情")
                        }
                    }
                    repeat(columns - line.size) { slot(Space(context), 0, 1, 1f) }
                }
            }
        })
    }
    var compact = false
        set(value) {
            if (field == value) return
            field = value
            draft.maxLines = if (value) 3 else 5
            updateActions()
        }
    var sending = false
        set(value) { field = value; updateActions() }

    val inputBubble = owner.stack(true).apply {
        gravity = Gravity.BOTTOM
        setPaddingRelative(context.dp(14), 0, 0, 0)
        slot(draft, 0, AUTO, 1f)
        slot(emoji, size, size)
    }

    init {
        orientation = HORIZONTAL
        gravity = Gravity.BOTTOM
        pad(8, 6)
        clipChildren = false
        clipToPadding = false
        slot(attach, size, size)
        slot(Space(context), context.dp(5), 1)
        slot(inputBubble, 0, AUTO, 1f)
        slot(Space(context), context.dp(5), 1)
        slot(submit, size, size)
        draft.setOnClickListener { if (palette.isShown) showKeyboard() }
        draft.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) {
                restoredDraft = false
                if (s.isNullOrEmpty()) diagnostic = false
                updateActions()
                edited()
            }
        })
        updateActions()
    }

    private fun updateActions() {
        val ready = draft.text.isNotBlank() || image.isNotEmpty()
        val enabled = verified && ready && !sending
        if (submit.isEnabled != enabled || submit.tag == null) {
            submit.tag = true
            submit.isEnabled = enabled
            submit.setColorFilter(if (enabled) Color.WHITE else context.hint)
            // The viewport paints glass behind the transparent idle state.
            val fill = if (enabled) context.box(Color.parseColor(FCBrand.brand), 100) else null
            submit.background = InsetDrawable(RippleDrawable(ColorStateList.valueOf(0x35FFFFFF),
                fill, context.box(Color.WHITE, 100)), context.dp(CHAT_GLASS_INSET_DP))
            submit.pad((FCLayout.touch - 22) / 2)
        }
        val hasImage = image.isNotEmpty()
        if (attach.tag != hasImage) {
            attach.tag = hasImage
            attach.setImageResource(if (hasImage) R.drawable.ic_close else R.drawable.ic_photo)
            attach.contentDescription = if (hasImage) tr("移除图片") else tr("添加图片")
            attach.setColorFilter(if (hasImage) context.bad else context.ink)
        }
    }

    private fun pick() {
        if (image.isNotEmpty()) {
            image = ""
            updateActions()
            return
        }
        if (owner.busy) return
        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
            type = "image/*"
            addCategory(Intent.CATEGORY_OPENABLE)
            putExtra(Intent.EXTRA_MIME_TYPES, arrayOf("image/png", "image/jpeg"))
        }
        owner.photoHandler = { uri ->
            if (isAttachedToWindow) owner.work({ obj("image" to owner.attachment(uri)) }) {
                if (isAttachedToWindow) {
                    image = it.optString("image")
                    updateActions()
                }
            }
        }
        runCatching { owner.startActivityForResult(intent, 814) }.onFailure {
            owner.photoHandler = null
            owner.fail("unavailable")
        }
    }

    private fun insert(symbol: String) {
        val edit = draft.text
        val start = minOf(draft.selectionStart, draft.selectionEnd).coerceAtLeast(0)
        val end = maxOf(draft.selectionStart, draft.selectionEnd).coerceAtLeast(start)
        if (symbol == "⌫") {
            val from = if (start == end && start > 0) {
                android.icu.text.BreakIterator.getCharacterInstance().apply {
                    setText(edit.toString())
                }.preceding(start).coerceAtLeast(0)
            } else start
            edit.delete(from, end)
        } else edit.replace(start, end, symbol)
    }

    // Called before the parent measures the message history. Room for one input
    // method is transferred synchronously, never removed or reserved twice.
    fun fitInput(available: Int): Int {
        fullHeight = maxOf(fullHeight, available)
        val occupied = fullHeight - available
        val imeVisible = occupied >= context.dp(100)
        if (imeVisible && (palette.visibility != VISIBLE || awaitingKeyboard)) imeHeight = occupied
        if (imeVisible && awaitingKeyboard) closePalette()
        if (palette.visibility != VISIBLE) return available
        val reserved = paletteSpace(fullHeight, available, imeHeight, context.dp(192))
        palette.layoutParams.height = reserved
        return available - reserved
    }

    private fun closePalette() {
        removeCallbacks(releasePalette)
        awaitingKeyboard = false
        palette.visibility = GONE
        draft.showSoftInputOnFocus = true
        emoji.setImageResource(R.drawable.ic_smile)
        emoji.contentDescription = tr("表情")
    }

    private fun showKeyboard() {
        if (palette.visibility == VISIBLE) {
            awaitingKeyboard = true
            removeCallbacks(releasePalette)
            postDelayed(releasePalette, 850)
        }
        draft.showSoftInputOnFocus = true
        draft.requestFocus()
        draft.post { if (draft.isShown && draft.hasFocus() && (awaitingKeyboard || !palette.isShown)) {
            keyboard.showSoftInput(draft, 0)
        } }
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(releasePalette)
        super.onDetachedFromWindow()
    }

    private fun toggleEmoji() {
        if (palette.isShown && !awaitingKeyboard) { showKeyboard(); return }
        removeCallbacks(releasePalette)
        awaitingKeyboard = false
        draft.showSoftInputOnFocus = false
        draft.requestFocus()
        keyboard.hideSoftInputFromWindow(draft.windowToken, 0)
        palette.visibility = VISIBLE
        emoji.setImageResource(R.drawable.ic_keyboard)
        emoji.contentDescription = tr("键盘")
    }

    fun hideInput() {
        if (!draft.hasFocus() && !palette.isShown) return
        closePalette()
        keyboard.hideSoftInputFromWindow(draft.windowToken, 0)
        draft.clearFocus()
    }
}
