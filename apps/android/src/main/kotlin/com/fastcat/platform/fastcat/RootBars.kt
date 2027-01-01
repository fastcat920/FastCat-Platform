package com.fastcat.platform.fastcat

import android.animation.Animator
import android.animation.AnimatorListenerAdapter
import android.animation.ValueAnimator
import android.view.MotionEvent
import android.content.Context
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.Shader
import android.view.Gravity
import android.view.View
import android.view.animation.PathInterpolator
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Space

internal class RootHeader(context: Context, title: String, brand: Boolean, val shortcuts: View) : LinearLayout(context) {
    private val titleSize = if (brand) 17 else 21
    val heading = context.label(title, titleSize, context.ink, true).apply {
        maxLines = 1
        setAutoSizeTextTypeUniformWithConfiguration(12, titleSize, 1, android.util.TypedValue.COMPLEX_UNIT_SP)
        if (android.os.Build.VERSION.SDK_INT >= 28) isAccessibilityHeading = true
    }

    init {
        orientation = HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
        pad(16, 4)
        minimumHeight = context.dp(56)
        clipChildren = false
        clipToPadding = false
        // Do not activate list items under the title. Keep only the title
        // and the actual buttons in the accessibility tree.
        isClickable = true
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
        if (brand) {
            slot(ImageView(context).apply { setImageResource(R.drawable.fastcat_logo) }, context.dp(36), context.dp(36))
            slot(Space(context), context.dp(6), 1)
        }
        slot(heading, 0, AUTO, 1f)
        slot(shortcuts, AUTO, context.dp(FCLayout.touch))
    }
}

internal class RootBars(context: Context, open: (Int) -> Unit) : GlassFrame(context) {
    val navigation = RootNavigation(context, open)
    private val gap = context.dp(NAV_MARGIN_DP)
    private val lensScale = rootLensScale(context.resources.displayMetrics.density)
    private val sampleGuard = context.dp(6)
    private val controls = panelGlass(scale = lensScale)
    private var systemTop = 0
    private var systemBottom = 0
    private var lowerTop = 0
    private val titleBand = Rect()
    private val transition = PathInterpolator(.23f, 1f, .32f, 1f)
    private var titleVisible: Boolean? = null
    private var titleFactor = 0f
    private var titleAnimator: ValueAnimator? = null
    private val rampPosition = Matrix()
    private fun ramp(colors: IntArray) = Paint().apply {
        shader = LinearGradient(0f, 0f, 0f, 1f, colors, null, Shader.TileMode.CLAMP)
    }
    private fun Paint.place(top: Int, length: Int) {
        rampPosition.setScale(1f, length.toFloat())
        rampPosition.postTranslate(0f, top.toFloat())
        shader.setLocalMatrix(rampPosition)
    }
    private val curve = PathInterpolator(.42f, 0f, .58f, 1f)
    private val mask = ramp(titleProtection(-1, 255, curve::getInterpolation))
    private val tint = ramp(titleProtection(context.surface, 160, curve::getInterpolation))
    private val fallback = ramp(titleProtection(context.surface, 210, curve::getInterpolation))
    private val lower = ramp(bottomProtection(context.surface))
    private lateinit var page: ScrollView
    private lateinit var header: RootHeader
    var home: HomeStage? = null
        private set
    private var tab = -1
    private var slide: ValueAnimator? = null
    private var previousAccessibility = 0
    private val offsets = IntArray(4)
    // Keep a single instance per tab. Detached pages have no active glass
    // scene and the home pager and chronometer stop when offscreen.
    private var dashboard: RootHome? = null

    fun homePage(controls: HomeControls, create: () -> RootHome): RootHome =
        dashboard?.takeIf { it.stage.controls == controls } ?: create().also { dashboard = it }

    private val pages = arrayOfNulls<RootList>(4)

    fun systemEdges(top: Int, bottom: Int) {
        if (systemTop == top && systemBottom == bottom) return
        systemTop = top
        systemBottom = bottom
        requestLayout()
    }

    fun list(index: Int, create: () -> RootList): RootList =
        pages[index] ?: create().also { pages[index] = it }

    init {
        addView(navigation, LayoutParams(FILL, AUTO, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL).apply {
            setMargins(gap, 0, gap, gap)
        })
        panelGlass(scale = lensScale).follow(navigation)
    }

    fun display(index: Int, content: ScrollView, bar: RootHeader, stage: HomeStage? = null) {
        // Removing and reattaching even the same ScrollView cancels a drag.
        if (index == tab && page === content) return
        finishSlide()
        val distance = if (isLaidOut && ValueAnimator.areAnimatorsEnabled())
            tabTravel(tab, index, width, layoutDirection == View.LAYOUT_DIRECTION_RTL) else 0
        home = stage
        if (tab >= 0) {
            page.setOnScrollChangeListener(null)
            clearTitleTransition()
            if (page.isLaidOut) offsets[tab] = page.scrollY
            removeView(header)
            if (distance == 0) removeView(page)
            else {
                previousAccessibility = page.importantForAccessibility
                page.importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
                outgoingContent = page
            }
        }
        tab = index
        page = content
        header = bar
        controls.follow(header.shortcuts, context.dp((FCLayout.touch - TOOL_PILL_DP) / 2), context.dp(TOOL_PILL_DP / 2))
        page.clipToPadding = false
        page.setOnScrollChangeListener { _, _, _, _, _ -> updateTitle() }
        addView(page, 0, LayoutParams(FILL, FILL, Gravity.TOP or Gravity.START))
        addView(header, 1, LayoutParams(FILL, AUTO, Gravity.TOP))
        if (distance != 0) slideFrom(distance)
    }

    private fun slideFrom(distance: Int) {
        val old = outgoingContent ?: return
        page.translationX = distance.toFloat()
        header.heading.alpha = 0f
        val motion = ValueAnimator.ofFloat(0f, 1f)
        slide = motion
        motion.duration = TAB_PAGE_MS
        motion.interpolator = transition
        motion.addUpdateListener {
            val fraction = it.animatedValue as Float
            val offset = distance * fraction
            old.translationX = -offset
            page.translationX = distance - offset
            header.heading.alpha = fraction
            invalidate()
        }
        motion.addListener(object : AnimatorListenerAdapter() {
            override fun onAnimationEnd(animation: Animator) = finishSlide()
        })
        motion.start()
    }

    private fun finishSlide() {
        val old = outgoingContent ?: return
        outgoingContent = null
        slide?.removeAllListeners()
        slide?.cancel()
        slide = null
        old.importantForAccessibility = previousAccessibility
        old.translationX = 0f
        page.translationX = 0f
        header.heading.alpha = 1f
        removeView(old)
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        // A new gesture belongs to the selected page, never the departing one.
        if (outgoingContent != null && event.actionMasked == MotionEvent.ACTION_DOWN &&
            (event.y < navigation.top || event.y >= navigation.bottom ||
                event.x < navigation.left || event.x >= navigation.right)) finishSlide()
        return super.dispatchTouchEvent(event)
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val params = navigation.layoutParams as LayoutParams
        (header.layoutParams as LayoutParams).topMargin = systemTop
        params.bottomMargin = systemBottom + gap
        val space = MeasureSpec.getSize(widthMeasureSpec) - params.leftMargin - params.rightMargin
        params.width = minOf(space.coerceAtLeast(0), context.dp(NAV_MAX_DP))
        measureChildWithMargins(header, widthMeasureSpec, 0, heightMeasureSpec, 0)
        measureChildWithMargins(navigation, widthMeasureSpec, 0, heightMeasureSpec, 0)
        val content = page.layoutParams as LayoutParams
        content.topMargin = -listOverscan(systemTop, context.dp(8), context.dp(48))
        content.bottomMargin = -listOverscan(systemBottom, context.dp(8), context.dp(48))
        val top = systemTop + header.measuredHeight + context.dp(12) - content.topMargin
        val bottom = systemBottom + navigation.measuredHeight + 2 * gap - content.bottomMargin
        if (page.paddingTop != top || page.paddingBottom != bottom)
            page.setPadding(0, top, 0, bottom)
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        // Fit before the first draw. A layout callback would expose a frame
        // at the natural card height before moving the disk to the center.
        home?.let { stage ->
            val start = top + content.topMargin + context.dp(HOME_PADDING)
            val end = bottom + content.bottomMargin + context.dp(HOME_PADDING)
            if (stage.fit((measuredHeight - start - end).coerceAtLeast(0), measuredHeight / 2 - start))
                super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        }
    }

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        super.onLayout(changed, left, top, right, bottom)
        if (offsets[tab] > 0) {
            page.scrollTo(0, offsets[tab])
            offsets[tab] = 0
        }
        titleBand.set(0, 0, width, header.bottom)
        fun Paint.fromTitleEdge(dp: Int) {
            val span = minOf(context.dp(dp), titleBand.height()).coerceAtLeast(1)
            place(titleBand.bottom - span, span)
        }
        mask.fromTitleEdge(TITLE_MASK_DP)
        tint.fromTitleEdge(TITLE_TINT_DP)
        fallback.fromTitleEdge(TITLE_FALLBACK_DP)
        updateTitle()
        lowerTop = navigation.top - gap
        lower.place(lowerTop, context.dp(NAV_FADE_DP))
    }

    private fun clearTitleTransition() {
        titleAnimator?.cancel()
        titleAnimator = null
        titleVisible = null
    }

    override fun onDetachedFromWindow() {
        finishSlide()
        clearTitleTransition()
        super.onDetachedFromWindow()
    }

    private fun updateTitle() {
        // FastCat has a fixed title instead of a collapsible avatar. The end
        // of the leading spacer is the boundary that can cross the toolbar.
        val visible = titleCovered(page.top + page.paddingTop - page.scrollY, header.bottom)
        if (visible == titleVisible) return
        val animate = titleVisible != null && ValueAnimator.areAnimatorsEnabled()
        clearTitleTransition()
        titleVisible = visible
        val target = if (visible) 1f else 0f
        if (!animate || titleFactor == target) {
            titleFactor = target
            invalidate()
            return
        }
        titleAnimator = ValueAnimator.ofFloat(titleFactor, target).apply {
            duration = TITLE_TRANSITION_MS
            interpolator = transition
            addUpdateListener {
                titleFactor = it.animatedValue as Float
                invalidate()
            }
            start()
        }
    }

    override fun needsPanelSample(area: Rect): Boolean {
        val body = page.getChildAt(0) ?: return false
        val offset = page.top - page.scrollY
        return overlapsPanel(body.top + offset, body.bottom + offset, area.top, area.bottom, sampleGuard)
    }

    override fun drawProtection(canvas: Canvas, source: RecordedScene?) {
        drawFadedFrost(canvas, source, titleBand, edgeOpacity(titleFactor, 1f), mask, tint, fallback)
        canvas.drawRect(0f, lowerTop.toFloat(), width.toFloat(), height.toFloat(), lower)
    }
}
