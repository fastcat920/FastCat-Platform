package com.fastcat.platform.fastcat

import android.animation.ValueAnimator
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.drawable.RippleDrawable
import android.view.*
import android.view.animation.Interpolator
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import kotlin.math.abs

internal val easeOutQuint = Interpolator {
    val x = 1f - it
    1f - x * x * x * x * x
}

// Keep the tab views alive across refreshes. The selector can thus continue
// its flight even if the overview response arrives before the spring settles.
internal class RootNavigation(context: Context, private val open: (Int) -> Unit) : LinearLayout(context) {
    private val selector = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = (context.accent and 0xffffff) or (23 shl 24)
    }
    private val items = ArrayList<Button>()
    private val slop = ViewConfiguration.get(context).scaledTouchSlop
    private var current = -1
    private var center = Float.NaN
    private var destination = Float.NaN
    private var slide: ValueAnimator? = null
    private var startX = 0f
    private var startY = 0f
    private var dragging = false
    private var tracking = false
    private val hold = Runnable { if (tracking) startDrag(startX) }
    private val badge = context.unreadPill(root = true)
    private var count = -1

    init {
        orientation = HORIZONTAL
        clipChildren = false
        gravity = Gravity.CENTER_VERTICAL
        pad(NAV_INNER_DP)
        minimumHeight = context.dp(NAV_BODY_DP)
        val icons = intArrayOf(R.drawable.nav_home, R.drawable.nav_bag, R.drawable.nav_invite, R.drawable.nav_profile)
        icons.forEachIndexed { index, icon ->
            val item = Button(context).apply {
                isAllCaps = false
                textSize = 12f
                minWidth = 0
                minHeight = 0
                minimumWidth = 0
                minimumHeight = context.dp(FCLayout.touch)
                maxLines = 2
                includeFontPadding = false
                pad(0)
                gravity = Gravity.CENTER
                setCompoundDrawablesWithIntrinsicBounds(0, icon, 0, 0)
                compoundDrawablePadding = context.dp(2)
                stateListAnimator = null
                background = RippleDrawable(ColorStateList.valueOf(0x224566AE), null, context.box(Color.WHITE, 100))
                setOnClickListener { open(index) }
            }
            items.add(item)
            val wrapper = FrameLayout(context)
            wrapper.addView(item, FrameLayout.LayoutParams(FILL, AUTO, Gravity.CENTER))
            if (index == 0) {
                wrapper.clipChildren = false
                wrapper.addView(badge, FrameLayout.LayoutParams(AUTO, AUTO, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
            }
            slot(wrapper, 0, AUTO, 1f)
        }
    }

    fun show(index: Int, labels: List<String>, unread: Int, hidden: (Int) -> Boolean) {
        val animate = isLaidOut && current != -1
        val changed = current != index
        current = index
        items.forEachIndexed { i, button ->
            getChildAt(i).visibility = if (hidden(i)) GONE else VISIBLE
            if (button.text != labels[i]) button.text = labels[i]
            if (button.compoundDrawableTintList == null || button.isSelected != (i == index)) {
                button.isSelected = i == index
                val color = if (i == index) context.accent else context.ink
                button.setTextColor(color)
                button.compoundDrawableTintList = ColorStateList.valueOf(color)
            }
        }
        showUnread(unread, animate)
        if (changed && animate && !dragging && getChildAt(index).width > 0) settle(true)
    }

    fun showUnread(unread: Int, animate: Boolean = isLaidOut) {
        items[0].contentDescription = items[0].text.toString() + if (unread > 0) ", " + tr("{0} 条未读", unread) else ""
        if (unread != count) {
            count = unread
            badge.animate().cancel()
            badge.visibility = if (unread > 0) VISIBLE else GONE
            badge.text = unread.badgeText()
            if (unread > 0 && animate && ValueAnimator.areAnimatorsEnabled()) {
                badge.scaleX = 0.7f
                badge.scaleY = 0.7f
                badge.animate().scaleX(1f).scaleY(1f).setInterpolator(easeOutQuint).setDuration(NAV_MOTION_MS).start()
            } else {
                badge.scaleX = 1f
                badge.scaleY = 1f
            }
        }
    }

    private fun midpoint(i: Int): Float = getChildAt(i).let { (it.left + it.right) * 0.5f }

    private fun nearest(x: Float): Int = items.indices.filter { getChildAt(it).visibility == VISIBLE }
        .minByOrNull { abs(midpoint(it) - x) } ?: current

    private fun settle(animated: Boolean) {
        val target = midpoint(current)
        if (target == destination && (slide?.isRunning == true || center == target)) return
        slide?.cancel()
        destination = target
        if (!animated || !center.isFinite() || center == target || !ValueAnimator.areAnimatorsEnabled()) {
            center = target
            invalidate()
            return
        }
        slide = ValueAnimator.ofFloat(center, target).apply {
            interpolator = Interpolator(::selectorSpring)
            duration = NAV_MOTION_MS
            addUpdateListener {
                center = it.animatedValue as Float
                invalidate()
            }
            start()
        }
    }

    override fun onLayout(changed: Boolean, l: Int, t: Int, r: Int, b: Int) {
        super.onLayout(changed, l, t, r, b)
        if (badge.visibility == VISIBLE) {
            val icon = items[0].compoundDrawables[1]?.bounds?.width() ?: 0
            val offset = tabBadgeOffset(items[0].width, icon, badge.width)
            badge.translationX = if (layoutDirection == LAYOUT_DIRECTION_RTL) -offset else offset
        }
        if (!dragging && current >= 0 && destination != midpoint(current)) settle(false)
    }

    override fun dispatchDraw(canvas: Canvas) {
        if (current >= 0 && center.isFinite()) {
            val half = getChildAt(current).width / 2f
            val radius = (height - paddingTop - paddingBottom) / 2f
            val x = center.coerceIn(paddingLeft + half, maxOf(paddingLeft + half, width - paddingRight - half))
            canvas.drawRoundRect(x - half, paddingTop.toFloat(), x + half, (height - paddingBottom).toFloat(),
                radius, radius, selector)
        }
        super.dispatchDraw(canvas)
    }

    private fun startDrag(x: Float) {
        removeCallbacks(hold)
        slide?.cancel()
        dragging = true
        destination = Float.NaN
        center = x
        cancelPendingInputEvents()
        for (button in items) button.isPressed = false
        if (ValueAnimator.areAnimatorsEnabled()) {
            animate().scaleX(1.019f).scaleY(1.019f).setDuration(NAV_MOTION_MS).setInterpolator(easeOutQuint).start()
        }
        invalidate()
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        val x = event.x
        val y = event.y
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                startX = x
                startY = y
                tracking = true
                postDelayed(hold, ViewConfiguration.getLongPressTimeout() * 3L / 4)
            }
            MotionEvent.ACTION_MOVE -> {
                if (!dragging && tracking && abs(x - startX) > slop && abs(x - startX) > abs(y - startY))
                    startDrag(x)
                if (abs(y - startY) > slop) removeCallbacks(hold)
                if (dragging) {
                    center = x
                    invalidate()
                    return true
                }
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                tracking = false
                removeCallbacks(hold)
                if (dragging) {
                    dragging = false
                    val cancel = MotionEvent.obtain(event)
                    cancel.action = MotionEvent.ACTION_CANCEL
                    super.dispatchTouchEvent(cancel)
                    cancel.recycle()
                    animate().scaleX(1f).scaleY(1f).setDuration(NAV_MOTION_MS).setInterpolator(easeOutQuint).start()
                    if (event.actionMasked == MotionEvent.ACTION_UP && x in 0f..width.toFloat() && y in 0f..height.toFloat()) {
                        val index = nearest(x)
                        if (index != current) items[index].performClick()
                    }
                    settle(true)
                    return true
                }
            }
        }
        return super.dispatchTouchEvent(event) || tracking
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(hold)
        slide?.cancel()
        animate().cancel()
        tracking = false
        dragging = false
        scaleX = 1f
        scaleY = 1f
        // A profile detail can detach the tabs halfway through a selection.
        destination = Float.NaN
        super.onDetachedFromWindow()
    }
}
