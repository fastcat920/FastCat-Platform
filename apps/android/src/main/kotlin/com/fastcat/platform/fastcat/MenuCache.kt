package com.fastcat.platform.fastcat

// Activity-local, read-only display data. Never serve an old order, device
// action, editable preference or payment quote from this cache.
internal class MenuCache<T> {
    private class Entry<T>(val at: Long, val data: T)
    private val entries = mutableMapOf<String, Entry<T>>()

    fun remember(op: String, data: T, now: Long) {
        if (op == "traffic" || op == "content") entries[op] = Entry(now, data)
    }

    fun get(op: String, now: Long): T? {
        val entry = entries[op] ?: return null
        if (now - entry.at in 0L until 30_000L) return entry.data
        entries.remove(op)
        return null
    }

    fun clear() = entries.clear()
}
