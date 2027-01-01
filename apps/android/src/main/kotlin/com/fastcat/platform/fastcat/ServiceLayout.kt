package com.fastcat.platform.fastcat

import android.app.Dialog
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.widget.*
import androidx.swiperefreshlayout.widget.SwipeRefreshLayout
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import org.json.JSONObject

internal fun serviceText(label: String) = InterfaceLanguage.serviceText(label)

internal val Context.serviceSuccess
    get() = tone("#4CAF50", "#66BB6A")
internal val Context.serviceWarning
    get() = tone("#FF9800", "#FFB74D")
internal val Context.serviceError
    get() = tone("#F44336", "#EF5350")
internal val Context.serviceBackground
    get() = tone("#FAFBFD", "#121318")
internal val Context.serviceSurface
    get() = tone("#FFFFFF", "#1A1B20")
internal val Context.serviceInk
    get() = tone("#2A4D94", "#B0C6FF")
internal val Context.serviceBorder
    get() = tone("#EEF0F4", "#2E8E909C")
internal val Context.serviceChevron
    get() = tone("#BCC3CE", "#BCC3CE")

internal fun serviceDate(seconds: Long): String =
    if (seconds > 0) {
        SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.ROOT).format(Date(seconds * 1000L))
    } else "—"

internal fun serviceTraffic(bytes: Long): String {
    if (bytes <= 0) return "0 B"
    val units = listOf("B", "KB", "MB", "GB")
    var n = bytes.toDouble()
    var i = 0
    while (n >= 1024 && i < 3) {
        n /= 1024
        i++
    }
    return String.format(
        Locale.ROOT,
        when {
            n >= 100 -> "%.0f %s"
            n >= 10 -> "%.1f %s"
            else -> "%.2f %s"
        },
        n,
        units[i],
    )
}

// All card rows use the same 24-unit source outlines as the native Apple pages.
private object ServicePaths {
    private var shapes: JSONObject? = null
    private val cache = mutableMapOf<String, Path>()

    fun glyph(context: Context, key: String): Path =
        cache.getOrPut(key) {
            val source =
                shapes
                    ?: context.assets.open("ServiceIcons.json").bufferedReader().use {
                        JSONObject(it.readText()).also { shapes = it }
                    }
            val tokens = source.getString(key).split(" ").iterator()
            fun coordinate() = tokens.next().toFloat()
            Path().apply {
                while (tokens.hasNext()) when (tokens.next()) {
                    "M" -> moveTo(coordinate(), coordinate())
                    "L" -> lineTo(coordinate(), coordinate())
                    "C" ->
                        cubicTo(
                            coordinate(),
                            coordinate(),
                            coordinate(),
                            coordinate(),
                            coordinate(),
                            coordinate(),
                        )
                    "Z" -> close()
                }
            }
        }
}

internal fun Context.serviceIcon(
    glyph: String,
    size: Int = 24,
    tint: Int = serviceInk,
    boxSize: Int = size,
): View =
    object : View(this) {
        val path = ServicePaths.glyph(context, glyph)
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = tint }

        init {
            minimumHeight = context.dp(boxSize)
            minimumWidth = minimumHeight
            importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
        }

        override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
            setMeasuredDimension(
                resolveSize(minimumWidth, widthMeasureSpec),
                resolveSize(minimumHeight, heightMeasureSpec),
            )
        }

        override fun onDraw(canvas: Canvas) {
            val scale = context.dp(size) / 24f
            canvas.save()
            canvas.translate(width / 2f - 12f * scale, height / 2f - 12f * scale)
            canvas.scale(scale, scale)
            canvas.drawPath(path, paint)
            canvas.restore()
        }
    }

internal fun LinearLayout.glyph(
    name: String,
    size: Int = 24,
    color: Int = context.serviceInk,
    side: Int = size,
) = slot(context.serviceIcon(name, size, color, side), context.dp(side), context.dp(side))

internal fun View.serviceTap(radius: Int = 24, action: () -> Unit) {
    isFocusable = true
    foreground = RippleDrawable(ColorStateList.valueOf(0x244566AE), null, context.box(-1, radius))
    setOnClickListener { action() }
}

internal fun Context.serviceControl(name: String, label: String, action: () -> Unit) =
    serviceIcon(name, 24, serviceInk, 44).apply {
        background = box(serviceSurface, 22, serviceBorder)
        elevation = dp(1).toFloat()
        contentDescription = label
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
        serviceTap(22, action)
    }

// The first column of an order can wrap the title and order number.
// Its date and the trailing amount must still fit. Traffic columns are equal.
internal fun serviceColumnsWidth(widths: IntArray, gap: Int, firstMinimum: Int? = null): Int {
    if (widths.isEmpty()) return 0
    val content =
        if (firstMinimum == null) widths.max() * widths.size
        else firstMinimum + widths.sum() - widths[0]
    return content + gap * (widths.size - 1)
}

internal class ServiceColumns(context: Context, private val firstMinimum: Int? = null) :
    LinearLayout(context) {
    // Record rows are rebuilt when their data or text preferences change.
    private val gap = context.dp(12)
    private var required: Int? = null

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val needed =
            required
                ?: serviceColumnsWidth(
                        IntArray(childCount) { i ->
                            val child = getChildAt(i)
                            child.measure(MeasureSpec.UNSPECIFIED, MeasureSpec.UNSPECIFIED)
                            child.measuredWidth
                        },
                        gap,
                        firstMinimum,
                    )
                    .also { required = it }
        val across =
            MeasureSpec.getMode(widthMeasureSpec) == MeasureSpec.UNSPECIFIED ||
                needed <= MeasureSpec.getSize(widthMeasureSpec)
        orientation = if (across) HORIZONTAL else VERTICAL
        for (i in 0 until childCount) {
            val lp = getChildAt(i).layoutParams as LayoutParams
            val flexible = firstMinimum == null || i == 0
            lp.weight = if (across && flexible) 1f else 0f
            lp.width =
                when {
                    !flexible -> AUTO
                    across -> 0
                    else -> FILL
                }
            lp.marginStart = if (across && i > 0) gap else 0
            lp.resolveLayoutDirection(layoutDirection)
            lp.topMargin = if (!across && i > 0) gap else 0
        }
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
    }
}

internal fun LinearLayout.gap(dp: Int) = slot(Space(context), context.dp(dp), 1)

private fun View.serviceTextMetrics() {
    if (this is TextView && this !is EditText && this !is Button) includeFontPadding = false
    if (this is android.view.ViewGroup)
        for (i in 0 until childCount) getChildAt(i).serviceTextMetrics()
}

internal fun LinearLayout.serviceCard(
    top: Int = 12,
    inset: Int = 16,
    init: LinearLayout.() -> Unit,
) =
    slot(
        context.stack().apply {
            background = context.box(context.serviceSurface, 24, context.serviceBorder)
            pad(inset)
            init()
            serviceTextMetrics()
        },
        top = top,
    )

internal fun LinearLayout.serviceSection(title: String, top: Int = 16) =
    txt(title, 14, context.hint, top, true).apply {
        if (android.os.Build.VERSION.SDK_INT >= 28) isAccessibilityHeading = true
    }

internal fun LinearLayout.serviceItem(
    glyph: String,
    title: String,
    subtitle: String = "",
    tint: Int = context.serviceInk,
    end: View? = null,
    tap: (() -> Unit)? = null,
) = row {
    minimumHeight = context.dp(62)
    pad(0, 5)
    glyph(glyph, 24, tint)
    gap(16)
    slot(
        context.stack().apply {
            txt(title, 16)
            if (subtitle.isNotEmpty()) txt(subtitle, 13, context.hint, 4)
        },
        0,
        AUTO,
        1f,
    )
    gap(10)
    if (end != null) slot(end, AUTO)
    else if (tap != null) glyph("chevron_right", 24, context.serviceChevron)
    if (tap != null) serviceTap(14, tap)
}

internal fun LinearLayout.servicePill(value: String, color: Int, vertical: Int = 3) =
    slot(
        context.label(value, 12, color, true).apply {
            background = context.box(color and 0xFFFFFF or 0x1F000000, 8)
            pad(8, vertical)
            gravity = Gravity.CENTER
        },
        AUTO,
    )

internal fun LinearLayout.serviceEmpty(icon: String, title: String, detail: String = "") {
    slot(
        context.stack().apply {
            gravity = Gravity.CENTER
            minimumHeight = context.dp(240)
            glyph(icon, 64, context.hint)
            txt(title, 16, context.hint, 16, center = true)
            if (detail.isNotEmpty()) txt(detail, 14, context.hint, 12, center = true)
        }
    )
}

internal fun LinearLayout.serviceScroll(
    refresh: (() -> Unit)? = null,
    body: LinearLayout.() -> Unit,
) {
    val column =
        context.stack().apply {
            setPadding(context.dp(16), context.dp(12), context.dp(16), context.dp(24))
            body()
        }
    val scroll =
        ScrollView(context).apply {
            memberEdges()
            isVerticalScrollBarEnabled = false
            addView(
                object : FrameLayout(context) {
                        override fun onMeasure(w: Int, h: Int) {
                            val available = MeasureSpec.getSize(w)
                            column.layoutParams.width = minOf(available, context.dp(760))
                            super.onMeasure(w, h)
                        }
                    }
                    .apply {
                        addView(
                            column,
                            FrameLayout.LayoutParams(FILL, AUTO, Gravity.CENTER_HORIZONTAL),
                        )
                    }
            )
        }
    val content =
        if (refresh == null) scroll
        else
            SwipeRefreshLayout(context).apply {
                addView(scroll)
                setColorSchemeColors(context.serviceInk)
                setProgressBackgroundColorSchemeColor(context.serviceSurface)
                setOnRefreshListener {
                    isRefreshing = false
                    refresh()
                }
            }
    slot(content, FILL, 0, 1f)
}

internal fun MainActivity.serviceForm(
    title: String,
    action: View? = null,
    parentPage: (() -> Unit)? = null,
    refresh: (() -> Unit)? = null,
    body: LinearLayout.() -> Unit,
): Dialog =
    memberPage(title, action = action, parentPage = parentPage, serviceStyle = true) {
        serviceScroll(refresh, body)
    }

// Append a page when its boundary reaches the viewport. Removing the destination
// releases the scroll listener, even when a second page is still in flight.
internal fun LinearLayout.onServiceEnd(action: () -> Unit) {
    val edge = slot(View(context), FILL, 1)
    val visible = android.graphics.Rect()
    val listener =
        object :
            android.view.ViewTreeObserver.OnScrollChangedListener,
            View.OnAttachStateChangeListener {
            var consumed = false

            override fun onScrollChanged() {
                if (consumed || !edge.isAttachedToWindow || !edge.getLocalVisibleRect(visible))
                    return
                consumed = true
                edge.post {
                    if (edge.isAttachedToWindow) {
                        removeView(edge)
                        action()
                    }
                }
            }

            override fun onViewAttachedToWindow(v: View) {
                v.viewTreeObserver.addOnScrollChangedListener(this)
                v.post { onScrollChanged() }
            }

            override fun onViewDetachedFromWindow(v: View) {
                if (v.viewTreeObserver.isAlive)
                    v.viewTreeObserver.removeOnScrollChangedListener(this)
            }
        }
    edge.addOnAttachStateChangeListener(listener)
    if (edge.isAttachedToWindow) listener.onViewAttachedToWindow(edge)
}
