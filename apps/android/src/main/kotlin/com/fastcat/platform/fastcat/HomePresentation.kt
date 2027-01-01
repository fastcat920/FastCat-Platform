package com.fastcat.platform.fastcat

internal const val PANEL_RADIUS_DP = 26

internal const val HOME_HEADING = 15
internal const val HOME_DETAIL = 13

internal data class QuotaDisplay(val left: Long, val usedPermille: Int)

internal fun quotaDisplay(quota: Long, used: Long): QuotaDisplay {
    val total = quota.coerceAtLeast(0L)
    val billed = used.coerceIn(0L, total)
    return QuotaDisplay(total - billed, if (total == 0L) 0 else (1000.0 * billed / total).toInt())
}

internal enum class OverviewState { Loading, Ready, Failed }

internal fun resolveOverviewState(hasAccount: Boolean, failed: Boolean) = when {
    hasAccount -> OverviewState.Ready
    failed -> OverviewState.Failed
    else -> OverviewState.Loading
}

internal enum class ConnectionDisplay { Switching, Recovering, Connected, Offline }

internal fun connectionDisplay(connected: Boolean, switching: Boolean, recovering: Boolean) = when {
    switching -> ConnectionDisplay.Switching
    recovering -> ConnectionDisplay.Recovering
    connected -> ConnectionDisplay.Connected
    else -> ConnectionDisplay.Offline
}

internal fun tabUnread(index: Int, inbox: Int, chat: Int) = if (index == 0) inbox + chat else 0

// Center the power disk unless that would push the node card below the menu.
// The information card can still grow and the whole dashboard can scroll.
internal fun homeTopSpace(viewport: Int, center: Int, disk: Int, below: Int) =
    minOf(center - disk / 2, viewport - below).coerceAtLeast(0)

// The slot above the disk is reserved for either card. Network data never
// participates in choosing a size, including the icon and the halo.
internal fun homeDiameter(height: Int, fontScale: Float): Int = when {
    height < 650 && fontScale <= 1.15f -> 102
    height < 740 || fontScale > 1.15f -> 114
    else -> 128
}

// Allow the plan summary to wrap before it arrives, even if the visible
// placeholder or bulletin is compact. Extra space belongs to the scroll view.
internal fun homeInfoReserve(height: Int, fontScale: Float): Int {
    val top = if (height < 700) 4 else 16
    return top + kotlin.math.ceil(FCLayout.info * maxOf(1f, fontScale)).toInt() + 10
}

// One position drives the pages and indicator during dragging, settling and cancellation.
internal fun pageProgress(offset: Float, stride: Int): Float =
    if (stride <= 0) 0f else (kotlin.math.abs(offset) / stride).coerceAtMost(1f)

internal fun edgeOpacity(sample: Float, strength: Float): Int =
    (sample.coerceIn(0f, 1f) * strength.coerceIn(0f, 1f) * 255f + 0.5f).toInt()

internal fun clientFontScale(scale: Float) = minOf(scale, FCLayout.textPercent / 100f)

internal data class CardGrid(val columns: Int, val width: Int, val inset: Int)

internal fun planGrid(space: Int, items: Int, minimum: Int, maximum: Int, gap: Int): CardGrid {
    val width = space.coerceAtLeast(0)
    val columns = minOf(items, (width + gap) / (minimum + gap)).coerceAtLeast(1)
    val gutters = gap * (columns - 1)
    val size = minOf(maximum, (width - gutters) / columns)
    return CardGrid(columns, size, (width - gutters - size * columns) / 2)
}
