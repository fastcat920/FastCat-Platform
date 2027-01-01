package com.fastcat.platform.fastcat

import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.widget.FrameLayout
import android.widget.ScrollView
import kotlin.math.abs

internal const val CHAT_GLASS_RADIUS_DP = 22
internal const val CHAT_GLASS_INSET_DP = (FCLayout.touch - CHAT_GLASS_RADIUS_DP * 2) / 2

// Messages draw behind each floating control. Reserve exactly the measured
// composer height at the end of the scroll range, including multiline drafts.
internal class ConversationViewport(
    private val owner: MainActivity, val composer: MemberComposer,
    private val changed: () -> Unit, earlier: () -> Unit,
) : GlassFrame(owner, owner.card) {
    val history = owner.stack()
    val before = owner.action(tr("查看更早的消息"), tap = earlier).apply { visibility = GONE }
    private val column = owner.stack().apply {
        gravity = Gravity.TOP
        pad(14, 0)
        slot(before)
        slot(history)
    }
    private var pinned = true
    private var unseen = 0
    private var anchor: Int? = null
    private var layoutInProgress = false
    private val jump = FrameLayout(owner).apply { visibility = GONE }
    private var previousCount = -1
    private val refresh = Runnable { update() }
    private val scroll = object : ScrollView(owner) {
        private var downX = 0f
        private var downY = 0f
        private val threshold = ViewConfiguration.get(owner).scaledTouchSlop

        override fun onLayout(changed: Boolean, l: Int, t: Int, r: Int, b: Int) {
            layoutInProgress = true
            super.onLayout(changed, l, t, r, b)
            val offset = anchor
            when {
                offset != null -> scrollTo(0, history.height - offset)
                pinned -> scrollTo(0, column.height)
            }
            anchor = null
            layoutInProgress = false
            schedule()
        }

        override fun onScrollChanged(l: Int, t: Int, oldL: Int, oldT: Int) {
            super.onScrollChanged(l, t, oldL, oldT)
            if (!layoutInProgress) {
                pinned = !canScrollVertically(1)
                schedule()
            }
        }

        override fun dispatchTouchEvent(event: MotionEvent): Boolean {
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> { downX = event.x; downY = event.y }
                MotionEvent.ACTION_UP -> if (abs(event.y - downY) < threshold && abs(event.x - downX) < threshold)
                    composer.hideInput()
            }
            return super.dispatchTouchEvent(event)
        }
    }.apply {
        isVerticalScrollBarEnabled = false
        addView(column)
    }
    private val controls = owner.stack().apply {
        slot(composer.reference)
        slot(composer)
    }
    val atBottom get() = !scroll.canScrollVertically(1) && scroll.height > controls.height && scroll.hasWindowFocus()

    init {
        addView(scroll, LayoutParams(FILL, FILL))
        val size = owner.dp(FCLayout.touch)
        addView(jump, LayoutParams(size, size, Gravity.BOTTOM or Gravity.END).apply {
            marginEnd = owner.dp(8)
        })
        addView(controls, LayoutParams(FILL, AUTO, Gravity.BOTTOM))
        // Keep the spaces between controls clear. The input may grow to five
        // lines, but the corner radius and the two flanking circles stay put.
        val inset = owner.dp(CHAT_GLASS_INSET_DP)
        panelGlass().follow(jump, inset)
        panelGlass().follow(composer.attach, inset)
        panelGlass(owner.tone("#F3F3F3", "#303030"))
            .follow(composer.inputBubble, inset, owner.dp(CHAT_GLASS_RADIUS_DP))
        panelGlass().follow(composer.submit, inset)
        controls.addOnLayoutChangeListener { _, _, top, _, bottom, _, _, _, _ ->
            val gap = bottom - top + owner.dp(6)
            if (gap != column.paddingBottom) {
                column.setPadding(column.paddingLeft, 0, column.paddingRight, gap)
                jump.layoutParams = (jump.layoutParams as LayoutParams).apply { bottomMargin = gap }
            }
        }
    }

    private fun schedule() {
        removeCallbacks(refresh)
        post(refresh)
    }

    override fun onWindowFocusChanged(hasWindowFocus: Boolean) {
        super.onWindowFocusChanged(hasWindowFocus)
        schedule()
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(refresh)
        super.onDetachedFromWindow()
    }

    private fun update() {
        if (!isShown) return
        val more = scroll.canScrollVertically(1)
        if (!more) { unseen = 0; pinned = true }
        jump.visibility = if (more) VISIBLE else GONE
        if (more && previousCount != unseen) {
            previousCount = unseen
            jump.removeAllViews()
            val title = tr("查看最新消息")
            val arrow = owner.roundAction(title, R.drawable.ic_down, 20) { bottom() }
            jump.addView(arrow.withUnread(unseen, title), LayoutParams(FILL, FILL))
        }
        changed()
    }

    fun prepend() {
        anchor = history.height - scroll.scrollY
    }

    fun incoming(received: Int) {
        if (!pinned) unseen += received
        schedule()
    }

    fun bottom() {
        pinned = true
        anchor = null
        scroll.scrollTo(0, column.height)
        scroll.requestLayout()
        schedule()
    }
}

// The system already subtracts the keyboard from the dialog's usable height.
// Only reserve the remainder of the same slot for our own emoji keyboard.
internal fun paletteSpace(full: Int, available: Int, requested: Int, minimumChat: Int): Int {
    val occupied = (full - available).coerceAtLeast(0)
    val target = requested.coerceAtMost((full - minimumChat).coerceAtLeast(0))
    return (target - occupied).coerceAtLeast(0)
}
