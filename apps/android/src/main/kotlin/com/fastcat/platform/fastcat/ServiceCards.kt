package com.fastcat.platform.fastcat

import android.content.Context
import android.view.Gravity
import android.view.View
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.Space
import java.text.DateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.ceil

internal fun serviceTimestamp(seconds: Long): String {
    if (seconds <= 0) return "—"
    val locale = if (InterfaceLanguage.usesEnglish()) Locale.UK else Locale.CHINA
    return DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT, locale)
        .format(Date(seconds * 1000L))
}

internal enum class CheckStatus { OK, WARNING, SKIPPED, TIMEOUT, CERTIFICATE, FAILED }

// Use the same categories as finishReport in sdk/terminal/tool_reports.go.
internal fun checkStatus(value: String) = when (value) {
    "ok" -> CheckStatus.OK
    "warning", "restricted", "verification", "uncertain", "originalsOnly" -> CheckStatus.WARNING
    "skipped" -> CheckStatus.SKIPPED
    "timeout" -> CheckStatus.TIMEOUT
    "certificate" -> CheckStatus.CERTIFICATE
    else -> CheckStatus.FAILED
}

internal class MediaSelection(private val services: List<String>, saved: List<String>) {
    val chosen = saved.intersect(services.toSet()).toMutableSet()
    var custom = chosen.isNotEmpty() && chosen.size < services.size

    init {
        if (!custom) chosen.addAll(services)
    }

    fun targets(): List<String> = if (custom) services.filter { it in chosen } else services
}

internal val Context.caution get() = tone("#965200", "#FFB762")

private fun Int.wash() = (this and 0x00ffffff) or 0x19000000

internal fun LinearLayout.serviceLabel(icon: Int, title: String, subtitle: String = "", tone: Int = context.accent) {
    slot(ImageView(context).apply {
        setImageResource(icon)
        setColorFilter(tone)
        background = context.box(tone.wash(), 11)
        pad(9)
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
    }, context.dp(FCLayout.medium), context.dp(FCLayout.medium))
    slot(context.stack().apply {
        setPaddingRelative(context.dp(FCLayout.gap), 0, context.dp(8), 0)
        txt(title, 16, bold = true)
        if (subtitle.isNotBlank()) txt(subtitle, 13, context.hint, 3)
    }, 0, AUTO, 1f)
}

internal fun LinearLayout.stateChip(value: String, color: Int) {
    if (value.isBlank()) return
    slot(context.label(value, 12, color, true).apply {
        background = context.box(color.wash(), 100)
        pad(9, 4)
        gravity = Gravity.CENTER
    }, AUTO)
}

internal data class ServiceStat(val name: String, val value: String, val symbol: String, val color: Int)

internal fun LinearLayout.serviceStats(vararg items: ServiceStat, top: Int = 0) =
    slot(ServiceStats(context, items), top = top)

// Use the measured card width, including split screen and the current font scale.
// Keep the original text views when switching between columns and key/value rows.
internal class ServiceStats(context: Context, items: Array<out ServiceStat>) : LinearLayout(context) {
    private val gap = context.dp(8)
    private var widest = 0
    private var stacked: Boolean? = null

    init {
        for (item in items) {
            val key = context.label(item.name, 13, context.hint)
            val glyph = context.label(item.symbol, 14, item.color, true).apply {
                importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
            }
            val number = context.label(item.value, 16, bold = true).apply {
                fontFeatureSettings = "tnum"
            }
            val title = key.paint.measureText(item.name) + glyph.paint.measureText(item.symbol) + context.dp(5)
            widest = maxOf(widest, ceil(maxOf(title, number.paint.measureText(item.value))).toInt() + gap)
            slot(context.stack().apply {
                row {
                    gravity = Gravity.CENTER
                    slot(glyph, AUTO)
                    slot(Space(context), context.dp(5), 1)
                    slot(key, AUTO)
                }
                slot(number)
            })
        }
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val narrow = MeasureSpec.getSize(widthMeasureSpec) < widest * childCount
        if (stacked != narrow) {
            stacked = narrow
            orientation = if (narrow) VERTICAL else HORIZONTAL
            for (i in 0 until childCount) {
                val cell = getChildAt(i) as LinearLayout
                (cell.layoutParams as LayoutParams).apply {
                    width = if (narrow) FILL else 0
                    weight = if (narrow) 0f else 1f
                    topMargin = if (narrow && i > 0) gap else 0
                }
                cell.orientation = if (narrow) HORIZONTAL else VERTICAL
                val label = cell.getChildAt(0) as LinearLayout
                label.gravity = if (narrow) Gravity.START or Gravity.CENTER_VERTICAL else Gravity.CENTER
                (label.layoutParams as LayoutParams).apply {
                    width = if (narrow) 0 else FILL
                    weight = if (narrow) 1f else 0f
                }
                val value = cell.getChildAt(1) as android.widget.TextView
                value.gravity = if (narrow) Gravity.END else Gravity.CENTER
                (value.layoutParams as LayoutParams).apply {
                    width = if (narrow) AUTO else FILL
                    topMargin = if (narrow) 0 else context.dp(5)
                }
            }
        }
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
    }
}
