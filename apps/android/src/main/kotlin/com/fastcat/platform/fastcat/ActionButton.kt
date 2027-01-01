package com.fastcat.platform.fastcat

import android.animation.AnimatorSet
import android.animation.ObjectAnimator
import android.animation.StateListAnimator
import android.animation.ValueAnimator
import android.content.Context
import android.graphics.Canvas
import android.graphics.drawable.Animatable
import android.graphics.drawable.Drawable
import android.os.Build
import android.view.View
import android.view.animation.OvershootInterpolator
import android.widget.Button
import android.widget.ProgressBar

// The rounded CTA variant is capped at 24 dp. Smaller controls must still
// fit their own paint bounds, even though their touch targets are taller.
internal fun actionCorner(heightDp: Int) = minOf(24, heightDp / 2)

private fun View.pressMotion(): StateListAnimator {
    fun to(scale: Float, time: Long) = AnimatorSet().apply {
        playTogether(ObjectAnimator.ofFloat(this@pressMotion, View.SCALE_X, scale),
            ObjectAnimator.ofFloat(this@pressMotion, View.SCALE_Y, scale))
        duration = time
    }
    return StateListAnimator().apply {
        addState(intArrayOf(android.R.attr.state_enabled, android.R.attr.state_pressed), to(.98f, 80))
        addState(intArrayOf(), to(1f, 350).apply { interpolator = OvershootInterpolator(1.2f) })
    }
}

// Keep the Button's text and measured bounds during a request. Only its
// contents transition. The original accessible label stays available.
internal class ActionButton(context: Context) : Button(context) {
    private var allowed = true
    private var indicator: Drawable? = null
    private var anim: ValueAnimator? = null
    private var amount = 0f
    private var pending = false

    init {
        stateListAnimator = pressMotion()
    }

    override fun setEnabled(enabled: Boolean) {
        allowed = enabled
        super.setEnabled(enabled && !pending)
    }

    override fun performClick(): Boolean = isEnabled && super.performClick()

    fun pending(value: Boolean) {
        if (pending == value) return
        pending = value
        isActivated = value
        super.setEnabled(allowed && !value)
        if (Build.VERSION.SDK_INT >= 30) stateDescription = if (value) tr("加载中") else null
        if (value && indicator == null) {
            indicator = ProgressBar(context, null, android.R.attr.progressBarStyleSmall)
                .indeterminateDrawable?.mutate()?.also {
                    it.callback = this
                    it.setTint(currentTextColor)
                }
        }
        anim?.cancel()
        val end = if (value) 1f else 0f
        if (!isShown || !ValueAnimator.areAnimatorsEnabled() || end == amount) {
            amount = end
            updateIndicator(isShown)
            invalidate()
            return
        }
        anim = ValueAnimator.ofFloat(amount, end).apply {
            duration = 240
            interpolator = easeOutQuint
            addUpdateListener {
                amount = it.animatedValue as Float
                if (amount == 0f) updateIndicator(isShown)
                invalidate()
            }
            start()
        }
        updateIndicator(isShown)
    }

    private fun updateIndicator(visible: Boolean) {
        val spinner = indicator as? Animatable ?: return
        if (visible && (pending || amount > 0f) && ValueAnimator.areAnimatorsEnabled()) {
            if (!spinner.isRunning) spinner.start()
        } else if (spinner.isRunning) spinner.stop()
    }

    override fun verifyDrawable(who: Drawable): Boolean = who === indicator || super.verifyDrawable(who)

    override fun onVisibilityAggregated(isVisible: Boolean) {
        super.onVisibilityAggregated(isVisible)
        updateIndicator(isVisible)
    }

    override fun onDetachedFromWindow() {
        anim?.cancel()
        anim = null
        amount = if (pending) 1f else 0f
        updateIndicator(false)
        super.onDetachedFromWindow()
    }

    override fun onDraw(canvas: Canvas) {
        val spinner = indicator
        if (spinner == null || amount <= 0f) {
            super.onDraw(canvas)
            return
        }
        val cx = width * .5f
        val cy = height * .5f
        if (amount < 1f) {
            val label = canvas.saveLayerAlpha(0f, 0f, width.toFloat(), height.toFloat(), ((1f - amount) * 255).toInt())
            val scale = 1f - .2f * amount
            canvas.scale(scale, scale, cx, cy)
            super.onDraw(canvas)
            canvas.restoreToCount(label)
        }
        val save = canvas.save()
        canvas.translate(cx, cy)
        val scale = .6f + .4f * amount
        canvas.scale(scale, scale)
        val r = context.dp(12)
        spinner.setBounds(-r, -r, r, r)
        spinner.alpha = (amount * 255).toInt()
        spinner.draw(canvas)
        canvas.restoreToCount(save)
    }
}
