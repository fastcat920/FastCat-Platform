package com.fastcat.platform.fastcat

// Owned by one signed-in Activity on the main thread. Passive navigation
// never acquires the foreground action lock, even while a request is running.
internal class TabOverview {
    private var nextCheck = 0L
    private var pending = false

    fun begin(now: Long): Boolean {
        if (pending || now < nextCheck) return false
        pending = true
        return true
    }

    fun refreshed(now: Long) {
        nextCheck = now + 15_000L
    }

    fun finish(now: Long, accepted: Boolean) {
        pending = false
        if (accepted) refreshed(now)
        else nextCheck = maxOf(nextCheck, now + 3_000L)
    }
}
