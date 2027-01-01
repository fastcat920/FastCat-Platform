package com.fastcat.platform.fastcat

import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.Paint
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.widget.LinearLayout
import org.json.JSONObject

internal fun discountLabel(basisPoints: Int): String? {
    if (basisPoints <= 0) return null
    val percent = basisPoints.toBigDecimal().movePointLeft(2).stripTrailingZeros().toPlainString()
    return "−$percent%"
}

internal fun JSONObject.planQuota() = traffic(optLong("quota")).replace(".00 ", " ").replace(".0 ", " ")

// Measure using the actual sheet width, including split screen and font scaling.
// Keep the amount intact and let it move below long labels when necessary.
private fun LinearLayout.checkoutLine(leading: View, amount: String, top: Int = 0) {
    val value = context.label(amount, 16, bold = true).apply { gravity = Gravity.END }
    slot(object : LinearLayout(context) {
        private val gap = context.dp(8)
        private val start = LayoutParams(0, AUTO, 1f)
        private val end = LayoutParams(AUTO, AUTO)

        init {
            gravity = Gravity.CENTER_VERTICAL
            addView(leading, start)
            addView(value, end)
        }

        override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
            val free = MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED)
            leading.measure(free, free)
            value.measure(free, free)
            val needed = leading.measuredWidth + gap + value.measuredWidth
            val stacked = MeasureSpec.getMode(widthMeasureSpec) != MeasureSpec.UNSPECIFIED &&
                needed > MeasureSpec.getSize(widthMeasureSpec)
            orientation = if (stacked) VERTICAL else HORIZONTAL
            start.width = if (stacked) FILL else 0
            start.weight = if (stacked) 0f else 1f
            end.width = if (stacked) FILL else AUTO
            end.marginStart = if (stacked) 0 else gap
            end.topMargin = if (stacked) context.dp(4) else 0
            super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        }
    }, top = top)
}

internal fun LinearLayout.checkoutOptions(
    product: JSONObject,
    periods: List<Int>,
    active: Int,
    quotes: JSONObject,
    choose: (months: Int, quoted: Boolean) -> Unit,
) {
    panel {
        txt(product.planBandwidth(), 14, context.hint)
        checkoutLine(context.label(product.localized("name"), 16, bold = true),
            tr("{0} / 月", product.planQuota()), top = 6)
    }
    txt(tr("选择周期"), 14, context.hint, 20).pad(16, 0)
    panel(top = 8) {
        pad(0)
        clipToOutline = true
        periods.forEachIndexed { index, months ->
            val quote = quotes.optJSONObject(months.toString())
            val cost = quote?.let { money(it.optLong("final") + it.optLong("credit")) } ?: tr("重新报价")
            val discount = discountLabel(quote?.optInt("discount_bp") ?: 0)
            val showOriginal = months == 1 && discount != null
            val caption = when {
                quote == null -> ""
                showOriginal -> money(quote.optLong("original"))
                else -> tr("{0} / 月", money(quote.optLong("monthly")))
            }
            if (index > 0) separator(16 + 22 + 14)
            row {
                minimumHeight = context.dp(FCLayout.detail)
                pad(16, 9)
                isFocusable = true
                background = RippleDrawable(ColorStateList.valueOf(0x164566AE), null, context.box(Color.WHITE, 0))
                choiceIndicator(months == active, gap = 14)
                val description = context.stack().apply {
                    row {
                        slot(context.label(cycle(months), 16), AUTO)
                        if (discount != null) {
                            val tag = context.label(discount, 12, Color.WHITE, true).apply {
                                includeFontPadding = false
                                background = context.box(Color.parseColor(FCBrand.brand), 100)
                                pad(6, 2)
                            }
                            slot(tag, AUTO).also { (it.layoutParams as LinearLayout.LayoutParams).marginStart = context.dp(6) }
                        }
                    }
                    if (caption.isNotEmpty()) {
                        txt(caption, 13, context.hint, 4).apply {
                            if (showOriginal) {
                                paintFlags = paintFlags or Paint.STRIKE_THRU_TEXT_FLAG
                                contentDescription = tr("套餐原价") + " " + caption
                            }
                        }
                    }
                }
                checkoutLine(description, cost)
                setOnClickListener { if (months != active) choose(months, quote != null) }
            }
        }
    }
}
