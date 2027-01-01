package com.fastcat.platform.fastcat

import android.widget.LinearLayout

// A complex order can cost more than a simple history row. Bound both time
// and count, but always advance at least once even on a very slow device.
internal fun <T> Iterator<T>.appendMenuBatch(now: () -> Long, add: (T) -> Unit): Boolean {
    val start = now()
    var count = 0
    while (hasNext()) {
        add(next())
        if (++count >= 6 || now() - start >= 2_000_000L) break
    }
    return hasNext()
}

// Only list bodies are split. Headers and actions keep their original order.
// Each callback belongs to this exact body, so Back, a search or a retry
// invalidates the work without timers or touching the next destination.
internal fun <T> LinearLayout.menuRows(items: List<T>, row: LinearLayout.(T) -> Unit) {
    if (items.isEmpty()) return
    val rows = slot(context.stack())
    val pending = items.iterator()
    fun append() {
        if (pending.appendMenuBatch(System::nanoTime) { rows.row(it) }) {
            rows.postOnAnimation { if (rows.isAttachedToWindow) append() }
        }
    }
    append()
}
