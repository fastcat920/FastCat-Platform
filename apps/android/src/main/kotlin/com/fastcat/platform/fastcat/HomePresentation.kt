package com.fastcat.platform.fastcat

internal data class QuotaDisplay(val left: Long, val progress: Int)

internal fun quotaDisplay(quota: Long, used: Long): QuotaDisplay {
    val total = quota.coerceAtLeast(0L)
    val left = total - used.coerceIn(0L, total)
    return QuotaDisplay(left, if (total == 0L) 0 else (1000.0 * left / total).toInt())
}

internal enum class ConnectionDisplay { Switching, Recovering, Connected, Offline }

internal fun connectionDisplay(connected: Boolean, switching: Boolean, recovering: Boolean) = when {
    switching -> ConnectionDisplay.Switching
    recovering -> ConnectionDisplay.Recovering
    connected -> ConnectionDisplay.Connected
    else -> ConnectionDisplay.Offline
}

internal data class TabCounts(val store: Int = 0, val invite: Int = 0, val profile: Int = 0) {
    fun forTab(index: Int, inbox: Int, chat: Int) = when (index) {
        0 -> (inbox - store - invite - profile).coerceAtLeast(0)
        1 -> store
        2 -> invite
        3 -> profile + chat
        else -> 0
    }
}
