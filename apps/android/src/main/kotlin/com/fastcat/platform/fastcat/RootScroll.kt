package com.fastcat.platform.fastcat

import android.content.Context
import android.os.SystemClock
import android.view.MotionEvent
import android.widget.ScrollView

// At rest updates are synchronous. During a gesture the latest binding wins.
// Each native scroll sample extends the quiet period, including fling and
// accessibility scrolling. No frame polling is needed while the user holds.
internal class ScrollUpdates {
    private var touching = false
    private var quietAt = 0L
    private var latest: (() -> Unit)? = null

    fun down() { touching = true }

    fun moved(now: Long) {
        quietAt = now + 90L
    }

    fun released(now: Long) {
        touching = false
        moved(now)
    }

    fun submit(update: () -> Unit) {
        latest = update
    }

    // A positive delay requests a single wakeup. A new DOWN can interrupt it.
    fun drain(now: Long): Long {
        val apply = latest ?: return 0
        if (touching) return 0
        if (quietAt > now) return quietAt - now
        latest = null
        apply()
        return 0
    }

    fun reset() {
        latest = null
        touching = false
        quietAt = 0
    }
}

internal fun rootHasScrollRange(content: Int, viewport: Int) =
    viewport > 0 && content > viewport

// The floating bars reserve space *inside* the scroller. The framework
// compares the child's bottom with the full view height before taking a
// drag away from a button, missing scroll ranges shorter than paddingBottom.
// Use the same padded viewport as ScrollView.scrollTo, in both directions.
internal fun rootCanScroll(content: Int, viewport: Int, offset: Int, direction: Int): Boolean {
    if (!rootHasScrollRange(content, viewport)) return false
    return when {
        direction < 0 -> offset > 0
        direction > 0 -> offset < content - viewport
        else -> false
    }
}

internal class RootScroll(context: Context) : ScrollView(context) {
    override fun canScrollVertically(direction: Int): Boolean {
        val body = getChildAt(0) ?: return false
        return rootCanScroll(body.height, height - paddingTop - paddingBottom, scrollY, direction)
    }

    override fun onLayout(changed: Boolean, l: Int, t: Int, r: Int, b: Int) {
        super.onLayout(changed, l, t, r, b)
        val body = getChildAt(0) ?: return
        val viewport = height - paddingTop - paddingBottom
        // Use the padded range here too. The framework's automatic check
        // can miss a short list behind the floating navigation bar.
        val mode = if (rootHasScrollRange(body.height, viewport)) OVER_SCROLL_ALWAYS else OVER_SCROLL_NEVER
        if (overScrollMode != mode) overScrollMode = mode
    }

    private val updates = ScrollUpdates()
    private val bind = object : Runnable {
        override fun run() {
            val delay = updates.drain(SystemClock.uptimeMillis())
            if (delay > 0) postDelayed(this, delay)
        }
    }

    fun whenIdle(update: () -> Unit) {
        removeCallbacks(bind)
        updates.submit(update)
        bind.run()
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        val action = event.actionMasked
        if (action == MotionEvent.ACTION_DOWN) {
            removeCallbacks(bind)
            updates.down()
        }
        val handled = super.dispatchTouchEvent(event)
        if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL ||
            (action == MotionEvent.ACTION_DOWN && !handled)) {
            updates.released(SystemClock.uptimeMillis())
            bind.run()
        }
        return handled
    }

    override fun onScrollChanged(l: Int, t: Int, oldL: Int, oldT: Int) {
        super.onScrollChanged(l, t, oldL, oldT)
        if (t != oldT) updates.moved(SystemClock.uptimeMillis())
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(bind)
        updates.reset()
        super.onDetachedFromWindow()
    }
}
