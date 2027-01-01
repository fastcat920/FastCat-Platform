package com.fastcat.platform.fastcat

import android.graphics.Canvas
import android.graphics.ColorFilter
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PixelFormat
import android.graphics.drawable.Drawable

// The six dp gutter is always reserved, so ending a group never reflows its text.
internal class ChatBubble(private val own: Boolean, color: Int, private val unit: Float) : Drawable() {
    private val brush = Paint(Paint.ANTI_ALIAS_FLAG).apply { this.color = color }
    private val tip = Path()
    var tail = true
        set(value) {
            if (field == value) return
            field = value
            invalidateSelf()
        }

    override fun draw(canvas: Canvas) {
        val saved = canvas.save()
        canvas.translate(bounds.left.toFloat(), bounds.top.toFloat())
        val width = bounds.width().toFloat()
        val bottom = bounds.height().toFloat()
        if (!own) canvas.scale(-1f, 1f, width / 2, 0f)
        val right = width - 6 * unit
        val radius = minOf(16 * unit, right / 2, bottom / 2)
        canvas.drawRoundRect(0f, 0f, right, bottom, radius, radius, brush)
        if (tail) {
            tip.rewind()
            tip.moveTo(right, bottom - radius)
            tip.cubicTo(right, bottom - 7 * unit, right + unit, bottom - 4 * unit, width, bottom - unit)
            tip.quadTo(right, bottom + unit, right - 6 * unit, bottom - 3 * unit)
            tip.quadTo(right - 10 * unit, bottom, right - radius, bottom)
            tip.lineTo(right - radius, bottom - radius)
            tip.close()
            canvas.drawPath(tip, brush)
        }
        canvas.restoreToCount(saved)
    }

    override fun setAlpha(alpha: Int) { brush.alpha = alpha; invalidateSelf() }
    override fun setColorFilter(colorFilter: ColorFilter?) { brush.colorFilter = colorFilter; invalidateSelf() }
    @Deprecated("Deprecated in Android") override fun getOpacity() = PixelFormat.TRANSLUCENT
}
