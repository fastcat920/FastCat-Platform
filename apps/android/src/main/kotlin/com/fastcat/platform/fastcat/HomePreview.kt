package com.fastcat.platform.fastcat

import org.json.JSONArray
import org.json.JSONObject

// A display-only projection. Never put it in snapshot or use it for VPN,
// checkout, unread totals, announcement tracking or automatic navigation.
internal data class HomePreview(val plan: JSONObject, val cards: List<JSONObject>)

private const val PLAN_TTL = 24 * 60 * 60L
private const val NEWS_TTL = 15 * 60L

internal fun previewCurrent(scope: String, stored: String, at: Long, now: Long, news: Boolean): Boolean =
    scope.isNotBlank() && scope == stored && at in 1..now && now - at < (if (news) NEWS_TTL else PLAN_TTL)

private fun JSONObject.planPreview() = obj(
    "plan_name_en" to optString("plan_name_en").take(160),
    "plan_name" to optString("plan_name").take(160),
    "expires" to optLong("expires"), "reset_at" to optLong("reset_at"),
    "quota" to optLong("quota"), "used" to optLong("used"),
)

private fun JSONObject.bulletinPreview(snippet: String) = obj(
    "id" to optString("id").take(128), "title" to optString("title").take(256),
    "title_en" to optString("title_en").take(256),
    "level" to optString("level").take(24), "starts" to optLong("starts"), "ends" to optLong("ends"),
    "revision" to optLong("revision"), "round" to optLong("round"),
    "pinned" to optBoolean("pinned"), "seen" to optLong("seen"), "read" to optLong("read"),
    "snippet" to snippet.take(300),
)

internal fun decodeHomePreview(raw: String, scope: String, now: Long): HomePreview? {
    if (raw.isEmpty()) return null
    val value = runCatching { JSONObject(raw) }.getOrNull() ?: return null
    val stored = value.optString("scope")
    if (!previewCurrent(scope, stored, value.optLong("at"), now, false)) return null
    val plan = value.optJSONObject("plan")?.takeIf { it.has("expires") } ?: return null
    val news = if (value.optBoolean("english") == InterfaceLanguage.usesEnglish() &&
        previewCurrent(scope, stored, value.optLong("newsAt"), now, true)) {
        value.list("cards").filter { it.homeEligible(now) && it.optLong("starts") <= now }.take(5)
    } else emptyList()
    return HomePreview(plan, news)
}

// Coalesce the overview, notice sync and adjacent preview callbacks. Build
// a small immutable string on the UI thread, use the vault only on Core.worker.
internal class HomePreviewWriter(private val owner: MainActivity) {
    private var planAt = 0L
    private var newsAt = 0L
    private val save = Runnable {
        with(owner) {
            val scope = state.optString("unreadScope")
            if (!logged || scope.isBlank() || overviewState != OverviewState.Ready ||
                planAt == 0L || isDestroyed || isFinishing) return@Runnable
            // Don't overwrite an existing bulletin preview with an empty feed
            // in the interval between account and notice responses.
            if (newsAt == 0L && homePreview?.cards?.isNotEmpty() == true) return@Runnable
            val plan = account.planPreview()
            if (plan.optString("plan_name").isBlank()) {
                val product = snapshot.list("store").firstOrNull { it.optString("plan") == account.optString("plan") }
                if (product != null) {
                    plan.put("plan_name", product.optString("name").take(160))
                    plan.put("plan_name_en", product.optString("name_en").take(160))
                }
            }
            val news = JSONArray()
            if (newsAt > 0) {
                val now = System.currentTimeMillis() / 1000
                currentBulletins(now).forEach { item ->
                    news.put(item.bulletinPreview(homePreviews.get(item.previewKey()).orEmpty()))
                }
            }
            val raw = obj("scope" to scope, "at" to planAt, "plan" to plan,
                "english" to InterfaceLanguage.usesEnglish(), "newsAt" to newsAt, "cards" to news).toString()
            Core.worker.execute { Core.saveHomePreview(raw) }
        }
    }

    fun planReceived() {
        planAt = System.currentTimeMillis() / 1000
        schedule()
    }

    fun newsReceived() {
        newsAt = System.currentTimeMillis() / 1000
        schedule()
    }

    fun schedule() {
        if (Core.lab || planAt == 0L) return
        Core.main.removeCallbacks(save)
        Core.main.postDelayed(save, 250L)
    }

    fun clear() {
        Core.main.removeCallbacks(save)
        planAt = 0L
        newsAt = 0L
    }
}
