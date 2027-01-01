package com.fastcat.platform.fastcat

import android.view.Gravity
import android.view.View
import android.view.ViewTreeObserver
import androidx.core.view.OneShotPreDrawListener
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.Space
import android.widget.TextView
import org.json.JSONObject

internal fun heading(article: JSONObject): String =
    when (article.optString("level")) {
        "urgent" -> tr("紧急公告")
        "important" -> tr("重要公告")
        "maintenance" -> tr("节点维护")
        "marketing" -> tr("优惠活动")
        else -> tr("普通公告")
    }

fun MainActivity.announcementBanner(parent: LinearLayout, store: Boolean = false) {
    val item = (if (store) storeAnnouncement else announcement) ?: return
    if (item.optLong("ends") in 1..(System.currentTimeMillis() / 1000)) return
    val id = item.getString("id")
    val strip = parent.row(top = 10) {
        background = context.box(context.tint, 14)
        val color = if (item.optString("level") == "urgent") context.bad else context.accent
        val banner = context.label(heading(item) + " · " + item.localized("title"), 14, color, true).apply {
            setSingleLine(true)
            ellipsize = android.text.TextUtils.TruncateAt.END
            gravity = android.view.Gravity.CENTER_VERTICAL
            pad(12, 0)
            setOnClickListener { openAnnouncement(id) }
        }
        slot(banner, 0, context.dp(48), 1f)
        slot(context.action("×") {
            call("noticeArticleRead", obj("id" to id, "round" to item.optLong("round"),
                "revision" to item.optLong("revision"), "dismiss" to true)) {
                val current = if (store) storeAnnouncement else announcement
                if (current?.optString("id") == id && current.optLong("round") == item.optLong("round")) {
                    if (store) storeAnnouncement = null else announcement = null
                    render()
                }
                syncAlerts()
            }
        }.apply {
            contentDescription = tr("收起公告")
            textSize = 18f
            background = null
            pad(0)
        }, context.dp(48), context.dp(48))
    }
    strip.post { if (strip.isShown) viewAnnouncement(item, store) }
}

fun MainActivity.announcements() = accountMessages(InboxTab.ANNOUNCEMENTS)

internal val homeLevels = setOf("normal", "important", "maintenance", "urgent")

internal fun homeFeed(banners: List<JSONObject>, articles: List<JSONObject>, now: Long): List<JSONObject> =
    (banners + articles.filter { it.optBoolean("dismissed") && it.optString("level") in homeLevels })
        .filter { it.homeEligible(now) }
        .distinctBy { it.optString("id") }
        .sortedWith(compareByDescending<JSONObject> { it.optBoolean("pinned") }
            .thenByDescending { it.optLong("seen") == 0L && it.optLong("read") == 0L }
            .thenByDescending { when (it.optString("level")) { "urgent" -> 2; "important" -> 1; else -> 0 } }
            .thenByDescending { it.optLong("starts") }.thenByDescending { it.optLong("number") })
        .take(5)

// A draw, a focus callback and a resume can all report the same opening.
// Only a foreground, still-visible detail can claim its automatic receipt.
internal class ArticleOpening(private val expires: Long) {
    private var sent = false
    fun claim(visible: Boolean, now: Long): Boolean {
        if (sent || !visible || (expires > 0 && expires <= now)) return false
        sent = true
        return true
    }
}

fun MainActivity.openAnnouncement(
    id: String, parent: (() -> Unit)? = null, onRead: (JSONObject) -> Unit = {},
) {
    if (id.isBlank() || !logged || mandatory || isFinishing || isDestroyed) return
    val session = alertSession
    val article = stack().apply { pad(16) }
    val dialog = memberPage(tr("公告"), parentPage = parent, onDismiss = {
        if (logged && session == alertSession && modal == null && !isDestroyed && !isFinishing) render()
    }) {
        slot(android.widget.ScrollView(context).apply { memberEdges(); addView(article) }, FILL, 0, 1f)
    }
    fun current() = logged && session == alertSession && !isDestroyed && !isFinishing &&
        modal === dialog && dialog.isShowing && (dialog as? DetailDialog)?.leaving != true && !mandatory

    fun acknowledge(item: JSONObject, status: LinearLayout) {
        if (!current() || item.optLong("ends") in 1..(System.currentTimeMillis() / 1000)) return
        status.removeAllViews()
        Core.worker.execute {
            val result = runCatching { acknowledgeArticle(item) }
            Core.main.post {
                if (!logged || session != alertSession || isDestroyed || isFinishing) return@post
                if (result.isSuccess) {
                    val time = System.currentTimeMillis() / 1000
                    (homeNews + listOfNotNull(announcement)).filter { it.previewKey() == item.previewKey() }
                        .forEach { it.put("seen", time) }
                    if (storeAnnouncement?.previewKey() == item.previewKey()) storeAnnouncement = null
                    previewWriter.schedule()
                    onRead(item)
                } else if (current() && item.optLong("read") == 0L) {
                    status.txt(tr("已读状态同步失败"), 14, hint, 12)
                    status.btn(tr("重试")) { acknowledge(item, status) }
                }
                syncAlerts()
            }
        }
    }

    fun load() {
        if (!current()) return
        article.removeAllViews()
        article.txt(tr("加载中"), 15, hint, 24, center = true)
        Core.worker.execute {
            val result = runCatching { Core.call("noticeArticle", obj("id" to id)) }
            Core.main.post {
                if (!current()) return@post
                article.removeAllViews()
                if (result.isFailure) {
                    val code = (result.exceptionOrNull() as? Failure)?.code ?: "unavailable"
                    if (code == "unauthorized") { fail(code); return@post }
                    article.txt(failText(code), 15, hint, 20)
                    article.btn(tr("重试")) { load() }
                    return@post
                }
                val item = result.getOrThrow().list().singleOrNull()
                val ends = item?.optLong("ends") ?: 0L
                if (item == null || item.optString("id") != id ||
                    ends > 0 && ends <= System.currentTimeMillis() / 1000) {
                    article.txt(tr("公告已下架或不可见"), 15, hint, 24, center = true)
                    syncAlerts()
                    return@post
                }
                val status = stack()
                article.panel(0) {
                    txt(item.localized("title"), 21, ink, bold = true)
                    txt(heading(item) + " · " + day(item.optLong("starts")), 13, hint, 6)
                    val key = if (InterfaceLanguage.usesEnglish() && item.has("runs_en")) "runs_en" else "runs"
                    if (item.has(key)) formattedText(item.list(key), article = true)
                    else txt(item.localized("body"), 16, ink, 18).apply { setTextIsSelectable(true) }
                    slot(status)
                }
                if (parent == null) article.btn(tr("全部公告")) { announcements() }
                // An abandoned or backgrounded window must never confirm an unread article.
                // Wait for the formatted body to draw, including on resume.
                if (item.optLong("opened") == 0L || item.optLong("read") == 0L) {
                    OneShotPreDrawListener.add(article) {
                        val observer = article.viewTreeObserver
                        val opening = ArticleOpening(ends)
                        lateinit var focus: ViewTreeObserver.OnWindowFocusChangeListener
                        fun confirm() {
                            val visible = current() && foreground && article.isShown && article.hasWindowFocus()
                            if (!opening.claim(visible, System.currentTimeMillis() / 1000)) return
                            if (observer.isAlive) observer.removeOnWindowFocusChangeListener(focus)
                            acknowledge(item, status)
                        }
                        focus = ViewTreeObserver.OnWindowFocusChangeListener { hasFocus ->
                            if (hasFocus) article.postOnAnimation { confirm() }
                        }
                        observer.addOnWindowFocusChangeListener(focus)
                        article.postOnAnimation { confirm() }
                    }
                }
            }
        }
    }
    load()
}

fun acknowledgeArticle(item: JSONObject) {
    Core.call("noticeArticleRead", obj("id" to item.getString("id"),
        "round" to item.getLong("round"), "revision" to item.getLong("revision"), "read" to true))
}

fun MainActivity.viewAnnouncement(item: JSONObject, store: Boolean = false) {
    val activeTab = if (store) 1 else 0
    fun current() = if (store) storeAnnouncement else announcement
    val id = item.optString("id")
    val key = id + "/" + item.optLong("round")
    if (testing || !logged || !foreground || busy || modal != null || tab != activeTab ||
        id.isEmpty() || (current()?.optString("id") != id && (store || homeNews.none { it.optString("id") == id })) || alertClaim == key) return
    val session = alertSession
    alertClaim = key
    Core.worker.execute {
        val response = runCatching {
            Core.call("noticeArticleView", obj("id" to id, "round" to item.optLong("round"),
                "revision" to item.optLong("revision")))
        }.getOrNull()
        Core.main.post {
            if (isDestroyed || isFinishing || !logged || session != alertSession || alertClaim != key) return@post
            if (response == null || response.optLong("retry") > 0) {
                val delay = response?.let { it.optLong("retry") * 1000 - System.currentTimeMillis() } ?: 30000L
                Core.main.postDelayed({
                    if (!isDestroyed && session == alertSession && alertClaim == key) {
                        alertClaim = ""
                        current()?.let { viewAnnouncement(it, store) }
                    }
                }, delay.coerceIn(1000L, 90000L))
                return@post
            }
            if (!store && item.optString("level") == "urgent" && response.optBoolean("prompt") && modal == null && !busy && foreground && tab == 0 &&
                announcement?.optString("id") == id) {
                sheet(tr("紧急公告")) {
                    txt(item.localized("title"), 18, ink, 14, bold = true)
                    btn(tr("查看公告"), true) { openAnnouncement(id) }
                    btn(tr("稍后查看")) { modal?.dismiss() }
                }
            }
        }
    }
}

// The pager only requests adjacent previews. Reading the detail is the only
// operation that sends a read receipt.
internal fun JSONObject.previewKey() = optString("id") + "/" + optLong("revision") + "/" + optLong("round") + if (InterfaceLanguage.usesEnglish()) "/en" else "/zh"

private fun MainActivity.preview(item: JSONObject, label: TextView) {
    val id = item.optString("id")
    val key = item.previewKey()
    homePreviews.get(key)?.let { label.text = it; return }
    val session = alertSession
    val pending = previewWaiters.getOrPut(key) { mutableListOf() }
    pending.add(java.lang.ref.WeakReference(label))
    if (pending.size > 1) return
    Core.worker.execute {
        val article = runCatching { Core.call("noticeArticle", obj("id" to id)).list().singleOrNull() }.getOrNull()
        val body = article?.takeIf { it.previewKey() == key }
            ?.localized("body")?.trim()?.replace(Regex("\\s+"), " ")?.take(300).orEmpty()
        Core.main.post {
            if (isDestroyed || isFinishing || session != alertSession || !logged) return@post
            if (body.isNotBlank()) {
                homePreviews.put(key, body)
                previewWriter.schedule()
            }
            previewWaiters.remove(key)?.forEach { it.get()?.text = body.ifBlank { tr("查看公告") } }
        }
    }
}

private class BulletinDots(context: android.content.Context, val count: Int, initial: Int) : View(context) {
    private val paint = android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG)
    private val widths = FloatArray(count) { if (it == initial) 1f else 0f }
    fun position(from: Int, to: Int, progress: Float) {
        widths.fill(0f)
        widths[from] = if (to in widths.indices) 1f - progress else 1f
        if (to in widths.indices) widths[to] = progress
        invalidate()
    }

    override fun onDraw(canvas: android.graphics.Canvas) {
        val dot = context.dp(6).toFloat()
        var x = (width - (count * 2 + 1) * dot) / 2
        val y = (height - dot) / 2
        for (ratio in widths) {
            paint.color = android.graphics.Color.argb((72 + 183 * ratio).toInt(),
                android.graphics.Color.red(context.accent), android.graphics.Color.green(context.accent),
                android.graphics.Color.blue(context.accent))
            val end = x + dot * (1 + 2 * ratio)
            canvas.drawRoundRect(x, y, end, y + dot, dot / 2, dot / 2, paint)
            x = end + dot
        }
    }
}

internal fun JSONObject.homeEligible(now: Long) = optString("id").isNotEmpty() &&
    optLong("ends") !in 1..now && (optBoolean("pinned") || optLong("seen") == 0L && optLong("read") == 0L)

internal fun MainActivity.currentBulletins(now: Long) =
    homeNews.filter { it.homeEligible(now) }.ifEmpty {
        listOfNotNull(announcement?.takeIf { it.homeEligible(now) })
    }.take(5)

internal fun MainActivity.homeInformation(stage: HomeStage) {
    val now = System.currentTimeMillis() / 1000
    val plan = snapshot.optJSONObject("account") ?: homePreview?.plan
    val cached = homePreview != null
    val cards = if (plan == null || overviewState == OverviewState.Failed ||
        connected || switching || state.optBoolean("recovering") || plan.optLong("expires") - now <= 3 * 86400 ||
        plan.optLong("used") >= plan.optLong("quota")) emptyList()
        else homePreview?.cards?.filter { it.homeEligible(now) } ?: currentBulletins(now)
    val info = if (cards.isEmpty()) HomeInformation.Plan(
        overviewState, plan, remote.optBoolean("hide_store"), java.time.LocalDate.now(),
        daysRemaining(plan?.optLong("expires") ?: 0L, now), (plan?.optLong("reset_at") ?: 0L) > now,
    )
        else HomeInformation.News(cached, cards, cards.map { it.optLong("seen") == 0L && it.optLong("read") == 0L })
    if (stage.information == info) return
    stage.information = info
    val parent = stage.upperCard
    parent.removeAllViews()
    if (overviewState == OverviewState.Failed || plan == null) {
        overviewPlaceholder(parent)
        return
    }
    if (cards.isEmpty()) {
        membership(parent, showActions = false)
        return
    }
    val compact = resources.configuration.screenHeightDp < 700
    val height = if (compact) 102 else FCLayout.info
    val accessibility = getSystemService(android.view.accessibility.AccessibilityManager::class.java)
    homeIndex = homeIndex.coerceIn(cards.indices)
    val deck = MemberPager(this, circular = true, gap = dp(16))
    val dots = if (cards.size > 1) BulletinDots(this, cards.size, homeIndex) else null
    val labels = cards.map { item ->
        val color = if (item.optString("level") == "urgent") bad else accent
        val page = stack().apply {
            isFocusable = !cached
            if (!cached) setOnClickListener { openAnnouncement(item.getString("id")) }
            row {
                minimumHeight = dp(30)
                val symbol = FrameLayout(context)
                symbol.addView(ImageView(context).apply {
                    setImageResource(R.drawable.ic_bulletin)
                    setColorFilter(color)
                    background = context.box(context.tint, 12)
                    pad(4)
                    contentDescription = heading(item)
                }, FrameLayout.LayoutParams(dp(24), dp(24)))
                if (item.optLong("seen") == 0L && item.optLong("read") == 0L) symbol.addView(context.unreadDot(), FrameLayout.LayoutParams(dp(8), dp(8), Gravity.END or Gravity.TOP))
                slot(symbol, AUTO)
                slot(Space(context), dp(8), 1)
                slot(context.label(item.localized("title"), HOME_HEADING, ink, true).apply {
                    maxLines = 2
                    ellipsize = android.text.TextUtils.TruncateAt.END
                }, 0, AUTO, 1f)
                slot(context.label(if (item.optLong("starts") > 0 && resources.configuration.fontScale < 1.2f)
                    "  " + day(item.optLong("starts")) + "  ›" else "›", 12, hint, true).apply {
                    minWidth = dp(48)
                    minHeight = dp(32)
                    gravity = Gravity.END or Gravity.CENTER_VERTICAL
                    contentDescription = tr("全部公告")
                    if (!cached) setOnClickListener { announcements() }
                }, AUTO)
            }
        }
        val summary = if (cached) item.optString("snippet") else homePreviews.get(item.previewKey()).orEmpty()
        val label = page.txt(summary.ifBlank { tr("加载中") }, HOME_DETAIL, hint, 4).apply {
            minLines = if (compact) 1 else 2
            // Bound the excerpt, not the system font or the full article.
            maxLines = if (compact) 2 else 3
            ellipsize = android.text.TextUtils.TruncateAt.END
            setLineSpacing(dp(3).toFloat(), 1f)
        }
        deck.addView(page, FrameLayout.LayoutParams(FILL, AUTO, Gravity.CENTER_VERTICAL))
        label
    }
    parent.panel(top = if (compact) 4 else 16) {
        pad(16, if (compact) 6 else 10)
        deck.minimumHeight = dp(height - (if (compact) 12 else 20) - if (dots == null) 0 else 12)
        slot(deck)
        if (dots != null) slot(dots, FILL, dp(6), top = 6)
    }
    fun active() = foreground && logged && modal == null && !busy && tab == 0 && deck.isShown
    var touching = false
    val rotate = object : Runnable {
        override fun run() {
            if (!deck.isAttachedToWindow || touching) return
            if (active()) {
                val time = System.currentTimeMillis() / 1000
                if (cards.any { !it.homeEligible(time) } || account.optLong("expires") - time <= 3 * 86400) {
                    render()
                    return
                }
                if (cards.size > 1 && accessibility?.isTouchExplorationEnabled != true &&
                    android.animation.ValueAnimator.areAnimatorsEnabled()) deck.next()
            }
            deck.postDelayed(this, 3000L)
        }
    }
    fun schedule() {
        deck.removeCallbacks(rotate)
        if (!touching) deck.postDelayed(rotate, 3000L)
    }
    deck.onInteraction = { touching = it; schedule() }
    if (dots != null) deck.onPosition = dots::position
    deck.onSelected = { index ->
        homeIndex = index
        deck.contentDescription = if (cards.size > 1) "${index + 1}/${cards.size}" else null
        if (!cached) deck.post {
            if (deck.isShown && logged && !testing && index == homeIndex) {
                if (announcement?.optString("level") != "urgent") viewAnnouncement(cards[index])
                listOf(index, (index + 1) % cards.size, (index + cards.size - 1) % cards.size)
                    .distinct().forEach { preview(cards[it], labels[it]) }
            }
        }
    }
    deck.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
        private var resuming = false
        override fun onViewAttachedToWindow(view: View) {
            if (resuming) deck.select(deck.selectedPage, animate = false)
            schedule()
        }
        override fun onViewDetachedFromWindow(view: View) {
            touching = false
            resuming = true
            deck.removeCallbacks(rotate)
        }
    })
    deck.select(homeIndex, animate = false)
}
