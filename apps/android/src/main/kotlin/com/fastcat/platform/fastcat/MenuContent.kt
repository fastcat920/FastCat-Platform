package com.fastcat.platform.fastcat

import android.os.SystemClock
import android.view.View
import android.widget.LinearLayout
import android.widget.ProgressBar
import org.json.JSONObject

// Create the destination and its Back action synchronously. Only the body
// belongs to this request. A reply must never open a window or change tabs.
internal fun MainActivity.menuContent(
    column: LinearLayout,
    op: String,
    args: JSONObject = obj(),
    refresh: Boolean = false,
    show: LinearLayout.(JSONObject) -> Unit,
) {
    val session = alertSession
    val scope = this.state.optString("unreadScope")
    val body = column.slot(stack())
    val cached = menuCache.get(op, SystemClock.elapsedRealtime())
    if (cached != null) {
        body.show(cached)
        if (!refresh) return
    }
    val state = column.slot(stack())
    fun current() = session == alertSession && logged && !mandatory &&
        !isFinishing && !isDestroyed && column.isAttachedToWindow && state.parent === column
    fun fetch() {
        state.removeAllViews()
        state.row(16) {
            gravity = android.view.Gravity.CENTER
            slot(ProgressBar(context, null, android.R.attr.progressBarStyleSmall), dp(22), dp(22))
            slot(label(tr("加载中"), 14, hint).apply {
                pad(8, 0)
                accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
            }, AUTO)
        }
        state.post {
            if (!current()) return@post
            MenuReads.load(state, scope, op, args) complete@{ result, cacheable, revoked ->
                if (session != alertSession || scope != this.state.optString("unreadScope")) return@complete
                if (revoked && logged && !isDestroyed && !isFinishing) {
                    closeAccount()
                    notice(failText("unauthorized"))
                    return@complete
                }
                if (!current()) return@complete
                val data = result.getOrNull()
                if (data == null) {
                    state.removeAllViews()
                    state.btn(tr("同步失败，点此重试")) { fetch() }
                    return@complete
                }
                column.removeView(state)
                if (cacheable) menuCache.remember(op, data, SystemClock.elapsedRealtime())
                body.removeAllViews()
                body.show(data)
            }
        }
    }
    fetch()
}
