package com.fastcat.platform.fastcat

import android.animation.ValueAnimator
import android.os.Build
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.accessibility.AccessibilityManager
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout

// One feedback slot per activity, including its foreground dialog. It never
// consumes taps or participates in the scroll view's measurement.
internal class MemberFeedback(private val owner: MainActivity) {
    private var current: View? = null
    private var timeout: Runnable? = null

    fun clear() {
        timeout?.let(Core.main::removeCallbacks)
        timeout = null
        current?.let {
            it.animate().cancel()
            (it.parent as? ViewGroup)?.removeView(it)
        }
        current = null
    }

    fun show(text: String, success: Boolean = false, error: Boolean = false) {
        if (text.isBlank() || owner.isFinishing || owner.isDestroyed) return
        val dialog = owner.modal?.takeIf { it.isShowing }
        val window = dialog?.window ?: owner.window
        val host = window.findViewById<View>(android.R.id.content) as? FrameLayout ?: return
        val replace = current?.parent === host
        clear()
        val motion = ValueAnimator.areAnimatorsEnabled()
        val bubble = owner.stack(horizontal = true).apply {
            background = context.box(context.ink, 22)
            gravity = Gravity.CENTER
            pad(16, 11)
            elevation = context.dp(4).toFloat()
            accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
            if (success) addView(ImageView(context).apply {
                importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
                setImageResource(R.drawable.ic_check)
                setColorFilter(context.surface)
            }, LinearLayout.LayoutParams(context.dp(18), context.dp(18)).apply { marginEnd = context.dp(8) })
            addView(context.label(text, 14, context.surface, bold = true).apply {
                maxWidth = context.dp(360)
                gravity = Gravity.CENTER
            }, AUTO, AUTO)
        }
        val params = FrameLayout.LayoutParams(AUTO, AUTO, Gravity.CENTER_HORIZONTAL or Gravity.BOTTOM)
        params.setMargins(owner.dp(16), 0, owner.dp(16), 0)
        // Keep the hint above the navigation, keyboard or fixed submit bar.
        val clearance = owner.dp(if (dialog == null && owner.showsRootBar)
            NAV_BODY_DP + NAV_MARGIN_DP * 2 else FCLayout.action + 24)
        params.bottomMargin = clearance
        if (Build.VERSION.SDK_INT >= 30) {
            bubble.setOnApplyWindowInsetsListener { view, insets ->
                val bottom = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.ime()).bottom
                val available = host.height - bottom - owner.dp(80)
                val desired = bottom + if (available < clearance) owner.dp(8) else clearance
                if (params.bottomMargin != desired) {
                    params.bottomMargin = desired
                    view.layoutParams = params
                }
                insets
            }
        }
        current = bubble
        host.addView(bubble, params)
        bubble.requestApplyInsets()
        if (motion && !replace) {
            bubble.alpha = 0f
            bubble.translationY = owner.dp(6).toFloat()
            bubble.animate().alpha(1f).translationY(0f).setDuration(FCInteraction.feedbackMs.toLong()).start()
        }
        val duration = if (error) FCInteraction.errorMs else FCInteraction.toastMs
        val wait = if (Build.VERSION.SDK_INT >= 29) owner.getSystemService(AccessibilityManager::class.java)
            .getRecommendedTimeoutMillis(duration, AccessibilityManager.FLAG_CONTENT_TEXT) else duration
        timeout = Runnable {
            if (current !== bubble) return@Runnable
            if (!motion || !bubble.isAttachedToWindow) clear()
            else bubble.animate().alpha(0f).setDuration(FCInteraction.feedbackMs.toLong())
                .withEndAction { if (current === bubble) clear() }.start()
        }.also { Core.main.postDelayed(it, wait.toLong()) }
    }
}
