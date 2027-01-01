package com.fastcat.platform.fastcat

import android.animation.ValueAnimator
import android.app.Dialog
import android.content.Context
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Build
import android.view.*
import android.widget.FrameLayout
import android.window.BackEvent
import android.window.OnBackAnimationCallback
import android.window.OnBackInvokedDispatcher
import kotlin.math.abs
import kotlin.math.max

// A delayed first frame must not consume the transition before it is visible.
internal fun detailStep(elapsedMs: Float, first: Boolean): Float =
    if (first && elapsedMs > 40f) 0f else elapsedMs.coerceIn(0f, 18f)

// FastCatAPP CommonPageTransition uses Flutter's two-segment primary curve.
private fun cubic(t: Float, a: Float, b: Float, end: Float): Float {
    val r = 1f - t
    return t * (3f * r * (r * a + t * b) + t * t * end)
}

private fun curve(x: Float, ax: Float, ay: Float, bx: Float, by: Float,
                  endX: Float = 1f, endY: Float = 1f): Float {
    if (x <= 0f) return 0f
    if (x >= endX) return endY
    var lo = 0f
    var hi = 1f
    repeat(16) {
        val mid = (lo + hi) * .5f
        if (cubic(mid, ax, bx, endX) < x) lo = mid else hi = mid
    }
    return cubic((lo + hi) * .5f, ay, by, endY)
}

internal fun detailEase(t: Float): Float =
    if (t <= .198f) curve(t, .056f, .024f, .108f, .3085f, .198f, .541f)
    else .541f + curve(t - .198f, .1675f, .459f, .3485f, .448f, .802f, .459f)

internal fun detailBehind(t: Float) = curve(t, .35f, .91f, .33f, .97f) / 3f

internal fun commitDetailBack(fraction: Float, velocityDp: Float) =
    velocityDp > -800f && (fraction >= 1f / 3f || velocityDp >= 800f && fraction > .05f)

// Both the activity and transparent full-screen dialogs use this stack.
// The window behind a dialog supplies the lower layer without a bitmap.
internal class DetailDeck(context: Context) : FrameLayout(context) {
    var canGoBack: () -> Boolean = { false }
    var navigateBack: () -> Unit = {}
    var barProgress: ((Float) -> Unit)? = null
    var backdrop: View? = null
    private var movingPage: View? = null
    private var lowerPage: View? = null
    private var offset = 0f
    private var behind = 0f
    private val shade = android.graphics.Paint()
    private var shadeWidth = 0

    private fun place(x: Float, depth: Float) {
        offset = x
        behind = depth.coerceIn(0f, 1f - x.coerceIn(0f, 1f))
        val span = width * direction.toFloat()
        movingPage?.translationX = span * x
        lowerPage?.translationX = -span * behind
        barProgress?.invoke(1f - x)
        invalidate()
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        if (movingPage != null) place(offset, behind)
    }

    override fun dispatchDraw(canvas: android.graphics.Canvas) {
        super.dispatchDraw(canvas)
        if (movingPage == null || offset <= 0f || offset >= 1f || width == 0) return
        if (shadeWidth != width) {
            shadeWidth = width
            shade.shader = android.graphics.LinearGradient(0f, 0f, width.toFloat(), 0f,
                Color.BLACK, Color.TRANSPARENT, android.graphics.Shader.TileMode.CLAMP)
        }
        shade.alpha = (5 * detailBehind(1f - offset) * 3).toInt()
        val save = canvas.save()
        canvas.translate(if (direction > 0) width * offset else width * (1f - offset), 0f)
        canvas.scale(-direction.toFloat(), 1f)
        canvas.drawRect(0f, 0f, width.toFloat(), height.toFloat(), shade)
        canvas.restoreToCount(save)
    }

    private fun resetLayers() {
        movingPage?.translationX = 0f
        lowerPage?.translationX = 0f
        movingPage = null
        lowerPage = null
        offset = 0f
        behind = 0f
        invalidate()
    }

    private var front: View? = null
    private var preview: View? = null
    private var outgoing: View? = null
    private var animation: Runnable? = null
    private var direction = 1
    private var progress = 0f
    private var closing = false
    private var committed = false
    private var tracking = false
    private val slop = ViewConfiguration.get(context).scaledTouchSlop
    private var downX = 0f
    private var downY = 0f
    private var candidate = false
    private var velocity: VelocityTracker? = null

    private fun stop() {
        animation?.let { removeCallbacks(it) }
        animation = null
    }

    private fun animateFor(duration: Float, apply: (Float) -> Unit, end: () -> Unit) {
        stop()
        val scale = if (Build.VERSION.SDK_INT >= 33) ValueAnimator.getDurationScale() else 1f
        if (!ValueAnimator.areAnimatorsEnabled() || scale <= 0 || duration <= 0f) {
            apply(1f)
            end()
            return
        }
        var last = System.nanoTime()
        var first = true
        var time = 0f
        val frame = object : Runnable {
            override fun run() {
                if (animation !== this) return
                val now = System.nanoTime()
                time += detailStep((now - last) / 1_000_000f, first)
                last = now
                first = false
                val fraction = (time / (duration * scale)).coerceAtMost(1f)
                apply(fraction)
                if (fraction < 1f) postOnAnimation(this) else {
                    animation = null
                    end()
                }
            }
        }
        animation = frame
        postOnAnimation(frame)
    }

    private fun View.position(alpha: Float = 1f, x: Float = 0f) {
        this.alpha = alpha
        translationX = x
    }

    private fun attach(page: View, behind: Boolean = false) {
        if (page.parent == null) addView(page, if (behind) 0 else childCount, LayoutParams(FILL, FILL))
        page.importantForAccessibility = if (behind) IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS else IMPORTANT_FOR_ACCESSIBILITY_AUTO
        page.requestApplyInsets()
    }

    private fun settle() {
        stop()
        resetLayers()
        outgoing?.let { removeView(it); it.position() }
        outgoing = null
        preview?.let { if (it.parent === this) removeView(it) }
        front?.position()
        barProgress?.invoke(1f)
        tracking = false
        closing = false
        progress = 0f
    }

    fun display(page: View, back: Boolean = false, motion: Boolean = true, under: View? = null) {
        val old = front
        settle()
        val play = motion && !committed && ValueAnimator.areAnimatorsEnabled()
        if (old != null && !play) removeView(old)
        preview = under ?: if (!back && motion) old else if (!back && canGoBack()) preview else null
        front = page
        if (under != null && play && !back) attach(under, true)
        attach(page)
        if (!play) return
        old?.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        val moving = if (back && old != null) {
            outgoing = old
            bringChildToFront(old)
            old
        } else page
        direction = if (layoutDirection == LAYOUT_DIRECTION_RTL) -1 else 1
        movingPage = moving
        lowerPage = if (moving === old) page else old ?: under ?: backdrop
        fun drawStep(t: Float) {
            if (moving === old) place(detailEase(t), 1f / 3f - detailBehind(t))
            else place(1f - detailEase(t), detailBehind(t))
        }
        drawStep(0f)
        animateFor(DETAIL_MS.toFloat(), ::drawStep, ::settle)
    }

    // Transfer only a non-interactive background for a nested dialog.
    fun takePage(): View? {
        settle()
        val page = front ?: return null
        removeView(page)
        front = null
        return page
    }

    fun close(done: () -> Unit) {
        if (committed || !isAttachedToWindow) { done(); return }
        if (closing) return
        val page = front ?: return done()
        stop()
        preview?.let { attach(it, true) }
        closing = true
        val start = offset
        val depth = if (movingPage == null) 1f / 3f else behind
        movingPage = page
        lowerPage = preview ?: backdrop
        direction = if (layoutDirection == LAYOUT_DIRECTION_RTL) -1 else 1
        animateFor(DETAIL_MS * (1f - start), { t ->
            place(start + (1f - start) * detailEase(t), depth * (1f - 3f * detailBehind(t)))
        }, done)
    }

    private fun begin(sign: Int) {
        if (tracking || closing || !canGoBack() || !ValueAnimator.areAnimatorsEnabled()) return
        settle()
        preview?.let { attach(it, true) }
        movingPage = front
        lowerPage = preview ?: backdrop
        direction = sign
        tracking = true
    }

    private fun move(amount: Float) {
        if (!tracking) return
        progress = amount.coerceIn(0f, 1f)
        place(progress, (1f - progress) / 3f)
    }

    private fun release(finish: Boolean) {
        if (!tracking) return
        val complete = finish && canGoBack()
        val from = progress
        val to = if (complete) 1f else 0f
        closing = true
        animateFor(max(60f, DETAIL_MS * abs(to - from)), { move(from + (to - from) * detailEase(it)) }) {
            if (complete && canGoBack()) {
                committed = true
                try { navigateBack() } finally { committed = false }
            }
            settle()
        }
    }

    fun back() {
        if (closing || !canGoBack()) return
        if (tracking) release(true) else navigateBack()
    }

    override fun onInterceptTouchEvent(e: MotionEvent): Boolean {
        if (closing) return true
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = e.x
                downY = e.y
                direction = if (layoutDirection == LAYOUT_DIRECTION_RTL) -1 else 1
                candidate = canGoBack() && (if (direction > 0) downX else width - downX) <= context.dp(24)
                if (animation != null) settle()
                if (candidate) {
                    velocity?.recycle()
                    velocity = VelocityTracker.obtain().also { it.addMovement(e) }
                }
            }
            MotionEvent.ACTION_MOVE -> if (candidate) {
                val dx = direction * (e.x - downX)
                val dy = abs(e.y - downY)
                if (dy > slop || dx < -slop) candidate = false
                else if (dx > slop && dx > dy * 2) {
                    begin(direction)
                    if (tracking) {
                        move(dx / width.coerceAtLeast(1))
                        return true
                    }
                }
            }
            MotionEvent.ACTION_POINTER_DOWN, MotionEvent.ACTION_CANCEL, MotionEvent.ACTION_UP -> clearTouch()
        }
        return false
    }

    private fun clearTouch() {
        candidate = false
        velocity?.recycle()
        velocity = null
    }

    override fun onTouchEvent(e: MotionEvent): Boolean {
        if (closing) return true
        // Empty areas have no child touch target after DOWN.
        if (!tracking) {
            if (!candidate) return super.onTouchEvent(e)
            if (e.actionMasked != MotionEvent.ACTION_DOWN) onInterceptTouchEvent(e)
            return true
        }
        velocity?.addMovement(e)
        when (e.actionMasked) {
            MotionEvent.ACTION_MOVE -> move(direction * (e.x - downX) / width.coerceAtLeast(1))
            MotionEvent.ACTION_UP -> {
                velocity?.computeCurrentVelocity(1000)
                val speed = direction * (velocity?.xVelocity ?: 0f) / resources.displayMetrics.density
                clearTouch()
                release(commitDetailBack(progress, speed))
            }
            MotionEvent.ACTION_POINTER_DOWN, MotionEvent.ACTION_CANCEL -> {
                clearTouch()
                release(false)
            }
        }
        return true
    }

    @android.annotation.TargetApi(34)
    fun predictive(dispatcher: OnBackInvokedDispatcher, fallback: () -> Unit) {
        dispatcher.registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT,
            object : OnBackAnimationCallback {
                override fun onBackStarted(event: BackEvent) {
                    begin(if (event.swipeEdge == BackEvent.EDGE_RIGHT) -1 else 1)
                }
                override fun onBackProgressed(event: BackEvent) = move(event.progress)
                override fun onBackCancelled() = release(false)
                override fun onBackInvoked() {
                    if (!closing) { if (tracking) release(true) else fallback() }
                }
            })
    }

    override fun onDetachedFromWindow() {
        clearTouch()
        stop()
        resetLayers()
        super.onDetachedFromWindow()
    }
}

internal class DetailDialog(private val owner: MainActivity, theme: Int) : Dialog(owner, theme) {
    var titleKey: String? = null
    val deck = DetailDeck(owner)
    var leaving = false
        private set

    fun finishPendingClose() {
        if (leaving && isShowing) dismiss()
    }

    fun present(page: View, under: View? = null, animate: Boolean = true) {
        val win = requireNotNull(window)
        win.setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
        win.clearFlags(WindowManager.LayoutParams.FLAG_DIM_BEHIND)
        win.setWindowAnimations(0)
        @Suppress("DEPRECATION")
        if (Build.VERSION.SDK_INT >= 30) {
            win.navigationBarColor = Color.TRANSPARENT
            win.statusBarColor = Color.TRANSPARENT
            win.isNavigationBarContrastEnforced = false
        } else {
            val from = (under?.background as? ColorDrawable)?.color ?: owner.surface
            val to = (page.background as? ColorDrawable)?.color ?: owner.surface
            val blend = android.animation.ArgbEvaluator()
            deck.barProgress = { visible ->
                win.navigationBarColor = blend.evaluate((4f * visible).coerceIn(0f, 1f), from, to) as Int
            }
        }
        deck.backdrop = owner.pages
        deck.canGoBack = { isShowing && !leaving && !owner.isFinishing && !owner.isDestroyed }
        deck.navigateBack = { cancel() }
        setContentView(deck)
        deck.display(page, motion = animate, under = under)
        show()
        if (Build.VERSION.SDK_INT >= 34) deck.predictive(onBackInvokedDispatcher) { cancel() }
    }

    override fun cancel() {
        if (leaving) return
        leaving = true
        deck.close { if (isShowing) super.cancel() }
    }
}
