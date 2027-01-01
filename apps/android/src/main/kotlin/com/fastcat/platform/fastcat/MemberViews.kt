package com.fastcat.platform.fastcat

import android.animation.ValueAnimator
import android.app.Dialog
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.drawable.InsetDrawable
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.Window
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
import android.view.animation.PathInterpolator
import android.widget.*
import kotlin.math.abs

internal fun Context.roundAction(title: String, icon: Int, size: Int = 24, floating: Boolean = false, click: () -> Unit) =
    object : ImageButton(this) {
        private val outlineGlass = if (floating) GlassPanel(context) else null
        private val inset = context.dp((FCLayout.touch - TOOL_PILL_DP) / 2)
        override fun draw(canvas: Canvas) {
            outlineGlass?.drawControl(canvas, width, height, inset)
            super.draw(canvas)
        }
    }.apply {
        contentDescription = title
        setImageResource(icon)
        scaleType = ImageView.ScaleType.FIT_CENTER
        setColorFilter(context.ink)
        val margin = context.dp((FCLayout.touch - FCLayout.icon) / 2)
        background = InsetDrawable(
            RippleDrawable(ColorStateList.valueOf(0x304566AE),
                null, context.box(Color.WHITE, 100)), margin
        )
        pad((FCLayout.touch - size) / 2)
        stateListAnimator = null
        setOnClickListener { click() }
    }

internal fun LinearLayout.separator(inset: Int = 0) {
    slot(View(context).apply { setBackgroundColor(context.line) }, h = 1)
        .also { (it.layoutParams as LinearLayout.LayoutParams).marginStart = context.dp(inset) }
}

// A native back target on the leading edge and equal trailing space keep
// the title centered even when only one side has an action.
internal fun LinearLayout.memberHeader(title: String, action: View? = null, back: () -> Unit) {
    row {
        pad(12, 4)
        val side = context.dp(FCLayout.touch)
        slot(context.roundAction(tr("返回"), R.drawable.ic_arrow, floating = true, click = back).apply {
            scaleX = if (resources.configuration.layoutDirection == View.LAYOUT_DIRECTION_RTL) 1f else -1f
        }, side, side)
        slot(context.label(title, 17, context.ink, true).apply {
            gravity = Gravity.CENTER
            if (android.os.Build.VERSION.SDK_INT >= 28) isAccessibilityHeading = true
        }, 0, AUTO, 1f)
        slot(action ?: Space(context), if(action is TextView)AUTO else side,side)
    }
}

// Secondary pages have a fixed header and no tab bar. Use ScrollView's
// distance-aware fade in their own viewport, not an overlay on the header.
internal fun ScrollView.memberEdges() {
    setFadingEdgeLength(context.dp(14))
    isVerticalFadingEdgeEnabled = true
}

internal fun MainActivity.memberForm(
    title: String, parentPage: (() -> Unit)? = null,
    footer: (LinearLayout.() -> Unit)? = null, body: LinearLayout.() -> Unit,
): Dialog = memberPage(title, parentPage = parentPage) {
    val column = context.stack().apply { pad(16, 8); body() }
    slot(ScrollView(context).apply {
        memberEdges()
        isVerticalScrollBarEnabled = false
        addView(column)
    }, FILL, 0, 1f)
    if (footer != null) {
        val actions = context.stack().apply { pad(16, 10); footer() }
        if (actions.childCount > 0) slot(actions)
    }
}

// Keep the title and actions outside the body scroll view. Each dialog owns its
// insets, so the conversation never needs a second scrolling parent.
internal fun MainActivity.memberPage(
    title: String, plain: Boolean = false, action: View? = null, parentPage: (() -> Unit)? = null,
    onDismiss: () -> Unit = {}, beforeMeasure: ((Int) -> Unit)? = null,
    serviceStyle: Boolean = false,
    content: LinearLayout.(Dialog) -> Unit,
): Dialog {
    val prior = modal as? DetailDialog
    val same = prior?.titleKey == title
    val under = if (!same && parentPage != null) prior?.deck?.takePage() else null
    modal?.dismiss()
    rebuildLines = null
    val theme = if (dark) android.R.style.Theme_Material_NoActionBar else android.R.style.Theme_Material_Light_NoActionBar
    val dialog = DetailDialog(this, theme).apply { titleKey = title }
    val base = if (serviceStyle) serviceBackground else if (plain) card else surface
    val window = requireNotNull(dialog.window)
    window.requestFeature(Window.FEATURE_NO_TITLE)
    @Suppress("DEPRECATION")
    window.decorView.systemUiVisibility = if (dark) 0 else
        View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
    window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE or
        WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN)
    @Suppress("DEPRECATION")
    window.statusBarColor = base
    @Suppress("DEPRECATION")
    window.navigationBarColor = base
    val root = FrameLayout(this).apply {
        setBackgroundColor(base)
        insetForSystemBars(window)
    }
    val pane = object : LinearLayout(this) {
        init { orientation = VERTICAL }
        override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
            beforeMeasure?.invoke(MeasureSpec.getSize(heightMeasureSpec))
            val available = minOf(MeasureSpec.getSize(widthMeasureSpec), context.dp(if (serviceStyle) 760 else 620))
            super.onMeasure(MeasureSpec.makeMeasureSpec(available, MeasureSpec.EXACTLY), heightMeasureSpec)
        }
    }
    root.addView(pane, FrameLayout.LayoutParams(FILL, FILL, Gravity.CENTER_HORIZONTAL))
    pane.memberHeader(title, action) { dialog.cancel() }
    pane.content(dialog)
    // A user back/cancel can reopen the parent. Programmatic dismissals
    // (success, replacing the quote, logout) must never reopen stale data.
    if (parentPage != null) {
        val session = alertSession
        dialog.setOnCancelListener {
            if (modal === dialog && logged && alertSession == session && !mandatory && !isFinishing && !isDestroyed)
                try {
                    returningToParent = true
                    parentPage()
                } finally { returningToParent = false }
        }
    }
    dialog.setOnDismissListener {
        if (modal === dialog) {
            modal = null
            rebuildLines = null
            photoHandler = null
        }
        onDismiss()
    }
    dialog.present(root, under, animate = !same && !returningToParent)
    window.setLayout(FILL, FILL)
    modal = dialog
    return dialog
}

internal fun LinearLayout.segmentBar(
    title: String, options: List<String>, selected: Int, changed: (Int) -> Unit,
): RadioGroup {
    val bar = RadioGroup(context).apply {
        orientation = RadioGroup.HORIZONTAL
        contentDescription = title
        background = InsetDrawable(context.box(context.tone("#E1E1E1", "#303030"), 100), 0, context.dp(4), 0, context.dp(4))
        pad(3, 0)
    }
    options.forEachIndexed { index, text ->
        val option = RadioButton(context).apply {
            id = View.generateViewId()
            buttonDrawable = null
            gravity = Gravity.CENTER
            minHeight = context.dp(FCLayout.touch)
            minWidth = 0
            pad(2, 8)
            this.text = text
            textSize = 14f
            setTypeface(typeface, android.graphics.Typeface.BOLD)
            setTextColor(ColorStateList(arrayOf(intArrayOf(android.R.attr.state_checked), intArrayOf()),
                intArrayOf(context.ink, context.hint)))
            background = android.graphics.drawable.StateListDrawable().apply {
                addState(intArrayOf(android.R.attr.state_checked),
                    InsetDrawable(context.box(context.card, 100), 0, context.dp(6), 0, context.dp(6)))
            }
            setOnClickListener { changed(index) }
        }
        bar.addView(option, RadioGroup.LayoutParams(0, AUTO, 1f))
        if (index == selected) bar.check(option.id)
    }
    return bar
}

// Two pages can share one neighbour in a circular deck. Keep a single live
// instance of each page, repositioning the neighbour on a direction change.
internal class MemberPager(
    context: Context, private val circular: Boolean, private val gap: Int = 0,
) : FrameLayout(context) {
    var selectedPage = 0
        private set
    var onPageLeaving: ((Int) -> Unit)? = null
    var onSelected: (Int) -> Unit = {}
    var onInteraction: (Boolean) -> Unit = {}
    var onPosition: ((Int, Int, Float) -> Unit)? = null
    private var animator: ValueAnimator? = null
    private var dx = 0f
    private var downX = 0f
    private var downY = 0f
    private var dragging = false
    private var vertical = false
    private val slop = ViewConfiguration.get(context).scaledTouchSlop

    private fun neighbour(direction: Int): Int {
        val target = selectedPage + direction
        if (childCount < 2 || !circular && target !in 0 until childCount) return -1
        return (target + childCount) % childCount
    }

    fun select(target: Int, animate: Boolean = true, direction: Int = target.compareTo(selectedPage)) {
        if (target !in 0 until childCount) return
        animator?.cancel()
        val step = if (target == selectedPage) 0 else direction
        if (step != 0) onPageLeaving?.invoke(selectedPage)
        fun finish() {
            selectedPage = target
            animator = null
            move(0f, -1)
            onSelected(target)
        }
        if (!animate || width == 0 || !ValueAnimator.areAnimatorsEnabled() || step == 0 && dx == 0f) {
            finish()
            return
        }
        val other = if (step == 0) neighbour(if (dx < 0) 1 else -1) else target
        animator = ValueAnimator.ofFloat(dx, -step * (width + gap).toFloat()).apply {
            duration = if (step == 0) 180 else 320
            interpolator = PathInterpolator(0.215f, 0.61f, 0.355f, 1f)
            addUpdateListener { move(it.animatedValue as Float, other) }
            addListener(object : android.animation.AnimatorListenerAdapter() {
                private var cancelled = false
                override fun onAnimationCancel(animation: android.animation.Animator) { cancelled = true }
                override fun onAnimationEnd(animation: android.animation.Animator) { if (!cancelled) finish() }
            })
            start()
        }
    }

    fun next() { if (animator == null && !dragging) select(neighbour(1), direction = 1) }

    private fun move(offset: Float, other: Int) {
        dx = offset
        onPosition?.invoke(selectedPage, other, pageProgress(offset, width + gap))
        for (i in 0 until childCount) {
            val child = getChildAt(i)
            child.visibility = if (i == selectedPage || i == other) VISIBLE else INVISIBLE
            child.importantForAccessibility = if (i == selectedPage) IMPORTANT_FOR_ACCESSIBILITY_AUTO
                else IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
            child.translationX = when (i) {
                selectedPage -> dx
                other -> dx + if (dx < 0) width + gap else -width - gap
                else -> 0f
            }
        }
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                animator?.end()
                downX = event.x
                downY = event.y
                dragging = false
                vertical = false
                onInteraction(true)
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> onInteraction(false)
        }
        return super.dispatchTouchEvent(event)
    }

    override fun onInterceptTouchEvent(event: MotionEvent): Boolean {
        if (childCount > 1 && !vertical && event.actionMasked == MotionEvent.ACTION_MOVE) {
            val x = abs(event.x - downX)
            val y = abs(event.y - downY)
            if (x > slop && x > 2 * y) {
                dragging = true
                parent.requestDisallowInterceptTouchEvent(true)
                return true
            }
            if (y > slop) vertical = true
        }
        return false
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        val delta = (event.x - downX).coerceIn(-width.toFloat(), width.toFloat())
        val step = if (delta < 0f) 1 else -1
        val target = neighbour(step)
        when (event.actionMasked) {
            MotionEvent.ACTION_MOVE -> {
                if (!dragging && !vertical) onInterceptTouchEvent(event)
                if (dragging && target >= 0 && ValueAnimator.areAnimatorsEnabled()) move(delta, target)
                else if (dx != 0f) move(0f, -1)
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                val turn = event.actionMasked == MotionEvent.ACTION_UP && dragging &&
                    target >= 0 && abs(delta) >= context.dp(30)
                dragging = false
                if (turn) select(target, direction = step) else if (dx != 0f) select(selectedPage)
            }
        }
        return true
    }

    override fun onInitializeAccessibilityNodeInfo(info: AccessibilityNodeInfo) {
        super.onInitializeAccessibilityNodeInfo(info)
        info.isScrollable = childCount > 1
        if (neighbour(1) >= 0) info.addAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_FORWARD)
        if (neighbour(-1) >= 0) info.addAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SCROLL_BACKWARD)
    }

    override fun performAccessibilityAction(action: Int, arguments: android.os.Bundle?): Boolean {
        val step = when (action) {
            AccessibilityNodeInfo.ACTION_SCROLL_FORWARD -> 1
            AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD -> -1
            else -> return super.performAccessibilityAction(action, arguments)
        }
        val page = neighbour(step)
        if (page < 0) return false
        select(page, direction = step)
        return true
    }

    override fun onDetachedFromWindow() {
        animator?.cancel()
        animator = null
        dragging = false
        vertical = false
        if (dx != 0f) move(0f, -1)
        super.onDetachedFromWindow()
    }
}
