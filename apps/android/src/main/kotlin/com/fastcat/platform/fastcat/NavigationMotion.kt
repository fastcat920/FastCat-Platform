package com.fastcat.platform.fastcat

import kotlin.math.cos
import kotlin.math.exp
import kotlin.math.sin
import kotlin.math.sqrt

// Unit-mass damped spring (medium stiffness and low bounce). The animator
// supplies normalized time so the system animation-duration scale is honored.
internal fun selectorSpring(fraction: Float): Float {
    if (fraction <= 0f) return 0f
    if (fraction >= 1f) return 1f
    val t = fraction * NAV_MOTION_MS / 1000.0
    val decay = 0.75 * sqrt(1500.0)
    val frequency = sqrt(1500.0 - decay * decay)
    return (1.0 - exp(-decay * t) * (cos(frequency * t) + decay / frequency * sin(frequency * t))).toFloat()
}

internal const val NAV_MOTION_MS = 380L
internal const val NAV_BODY_DP = 56
internal const val NAV_MARGIN_DP = 8
internal const val NAV_INNER_DP = 4
internal const val NAV_MAX_DP = 328
internal const val NAV_FADE_DP = 60

// Extend the scrollable layer beyond both edges. The matching padding
// cancels this extension at rest, including on gesture-navigation devices.
internal fun listOverscan(inset: Int, minimum: Int, reach: Int) = maxOf(minimum, reach - inset)

// The bottom fade is independent of the tint and sampled content of the lens.
internal fun bottomProtection(surface: Int) = intArrayOf(0, 96, 176, 232).map {
    ((it * (surface ushr 24) / 285) shl 24) or (surface and 0xffffff)
}.toIntArray()

internal const val TOOL_PILL_DP = 46
internal const val TITLE_SAMPLE = 5
internal const val TITLE_BLUR_DP = 7
internal const val TITLE_MASK_DP = 32
internal const val TITLE_TINT_DP = 56
internal const val TITLE_FALLBACK_DP = 48
internal const val TITLE_TRANSITION_MS = 420L

// The three top ramps end at the lower edge of the toolbar. Each uses
// eight samples of the same easing curve, with its own reach and opacity.
internal fun titleProtection(color: Int, peak: Int, ease: (Float) -> Float) = IntArray(8) { i ->
    val alpha = (peak * ease((7 - i) / 7f)).toInt()
    (alpha shl 24) or (color and 0xffffff)
}

internal fun titleCovered(firstContentY: Int, headerBottom: Int) = firstContentY < headerBottom

// Keep the reduced image aligned to the same list pixels through a scroll.
// Otherwise a glyph can change its brightness at every fractional sample.
internal fun titleSampleOffset(scrollY: Int) =
    TITLE_SAMPLE / 2 - Math.floorMod(scrollY + TITLE_SAMPLE / 2, TITLE_SAMPLE)

internal fun titleSampleRadius(density: Float): Float {
    val sigma = (.57735f * TITLE_BLUR_DP * density + .5f) / TITLE_SAMPLE
    return ((sigma - .5f) / .57735f).coerceAtLeast(.01f)
}

// Keep the number next to the icon when the remote menu shrinks to two
// tabs. In compact layouts, leave room for the adjacent tab's symbol.
internal fun tabBadgeOffset(tabWidth: Int, icon: Int, badge: Int): Float {
    val beside = (icon + badge) / 2f
    return minOf(beside, tabWidth - beside).coerceAtLeast(0f)
}

// Direction is based on the chosen tab, including a jump over a hidden tab.
internal const val TAB_PAGE_MS = 540L
internal const val DETAIL_MS = FCInteraction.pageMs.toLong()

internal fun tabTravel(previous: Int, next: Int, width: Int, rtl: Boolean): Int {
    if (previous < 0 || previous == next || width <= 0) return 0
    return if ((next > previous) != rtl) width else -width
}
