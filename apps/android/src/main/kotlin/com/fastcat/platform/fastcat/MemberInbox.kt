package com.fastcat.platform.fastcat

import android.app.Dialog
import android.content.res.ColorStateList
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.widget.*
import androidx.core.view.ViewCompat
import androidx.swiperefreshlayout.widget.SwipeRefreshLayout
import org.json.JSONArray
import org.json.JSONObject

internal fun MainActivity.updateReadCounts(items: List<JSONObject>) {
    alertUnread = (alertUnread - items.size).coerceAtLeast(0)
    messageUnread = messageUnread?.let { total ->
        (total - items.count { it.optString("destination") != "announcement" }).coerceIn(0, alertUnread)
    }
    cacheCounts()
}

internal class MemberInbox(private val owner: MainActivity) {
    private val session = owner.alertSession
    private val pager = MemberPager(owner, circular = false, gap = owner.dp(12))
    private val pages = InboxTab.entries.map { Page(it) }
    private lateinit var tabs: RadioGroup
    private lateinit var dialog: Dialog
    private val active get() = pages[pager.selectedPage]
    private var saving = false
    private val onSync: () -> Unit = {
        badges()
        pages.forEach { it.changed() }
    }

    private fun visible() = owner.logged && owner.alertSession == session &&
        !owner.isDestroyed && !owner.isFinishing && owner.modal === dialog && dialog.isShowing

    fun show(initial: InboxTab) {
        (pager.parent as? android.view.ViewGroup)?.removeView(pager)
        dialog = owner.memberPage(tr("消息中心"), onDismiss = {
            if (visible()) return@memberPage
            if (owner.inboxSync === onSync) owner.inboxSync = null
            if (owner.logged && !owner.isFinishing && !owner.isDestroyed && owner.alertSession == session) owner.render()
        }) {
            tabs = segmentBar(tr("消息中心"), listOf(tr("全部"), tr("消息"), tr("公告")), initial.ordinal) {
                pager.select(it)
            }
            for (i in 0 until tabs.childCount) (tabs.getChildAt(i) as RadioButton).apply {
                maxLines = 1
                setAutoSizeTextTypeUniformWithConfiguration(10, 14, 1, android.util.TypedValue.COMPLEX_UNIT_SP)
                ellipsize = android.text.TextUtils.TruncateAt.END
            }
            slot(context.stack().apply { pad(16, 0); slot(tabs) })
            if (pager.childCount == 0) pages.forEach { pager.addView(it.refresh, FrameLayout.LayoutParams(FILL, FILL)) }
            slot(pager, FILL, 0, 1f)
        }
        badges()
        owner.inboxSync = onSync
        // An invisible ScrollView resumes its unfinished fling when shown.
        // Stop it at the offset the reader saw when the page switch began.
        pager.onPageLeaving = { index -> pages[index].scroll.fling(0) }
        pager.onSelected = { index ->
            tabs.check(tabs.getChildAt(index).id)
            active.display()
        }
        pager.select(initial.ordinal, animate = false)
        owner.syncAlerts()
    }

    private fun badges() {
        fun label(index: Int, name: String, count: Int?) {
            val suffix = when {
                count == null || count <= 0 -> ""
                count > 99 -> " 99+"
                else -> " $count"
            }
            val tab = tabs.getChildAt(index) as RadioButton
            tab.text = name + suffix
        }
        label(0, tr("全部"), owner.alertUnread)
        label(1, tr("消息"), owner.messageUnread)
        label(2, tr("公告"), owner.messageUnread?.let { owner.alertUnread - it })
        // English titles differ greatly in length. Keep each count beside its
        // title and let the longest label take more of the segmented control.
        val buttons = (0 until tabs.childCount).map { tabs.getChildAt(it) as RadioButton }
        val widths = buttons.map { it.paint.measureText(it.text.toString()) }
        val fit = owner.dp(minOf(owner.resources.configuration.screenWidthDp, 620) - 38) / 3
        val equal = widths.all { it + owner.dp(16) <= fit }
        for ((i, button) in buttons.withIndex()) {
            val params = button.layoutParams as RadioGroup.LayoutParams
            params.weight = if (equal) 1f else widths[i] + owner.dp(24)
            button.layoutParams = params
        }
    }

    private fun mark(rows: List<JSONObject>) {
        if (saving || !visible()) return
        val unread = rows.filter { it.optLong("read") == 0L }.distinctBy { it.optLong("id") }
        if (unread.isEmpty()) return
        saving = true
        val ids = unread.map { it.getLong("id") }
        Core.worker.execute {
            val confirmed = mutableSetOf<Long>()
            val result = runCatching {
                // Each receipt accepts at most one 50-item page.
                ids.chunked(50).forEach { batch ->
                    Core.call("noticeReceipt", obj("ids" to JSONArray(batch), "read" to true))
                    confirmed.addAll(batch)
                }
            }
            Core.main.post {
                if (!owner.logged || session != owner.alertSession || owner.isDestroyed) return@post
                saving = false
                val read = unread.filter { it.optLong("id") in confirmed }
                owner.updateReadCounts(read)
                if (visible()) {
                    badges()
                    pages.forEach { it.read(confirmed) }
                    if (result.isFailure) owner.notice(tr("已读状态同步失败"))
                } else if (owner.modal == null) owner.render()
                owner.syncAlerts()
            }
        }
    }

    private inner class Page(private val tab: InboxTab) {
        private val articles = tab == InboxTab.ANNOUNCEMENTS
        private val messagesOnly = tab == InboxTab.MESSAGES
        private val container = owner.stack().apply { pad(16, 4); gravity = Gravity.TOP }
        val scroll = ScrollView(owner).apply {
            memberEdges()
            addView(container)
            isFillViewport = true
        }
        private var items = emptyList<JSONObject>()
        private var loading = false
        private var loaded = false
        private var pending = false
        private var failed = false
        private var unseenOnly = false
        private var before = 0L
        private var retryAppend = false

        // Each tab owns its scroll position and spinner. MemberPager still
        // intercepts horizontal gestures before this vertical child.
        val refresh = SwipeRefreshLayout(owner).apply {
            addView(scroll, FILL, FILL)
            setColorSchemeColors(owner.accent)
            setProgressBackgroundColorSchemeColor(owner.card)
            setOnChildScrollUpCallback { _, _ -> loading || saving || scroll.canScrollVertically(-1) }
            setOnRefreshListener { if (!refreshPage()) isRefreshing = false }
            ViewCompat.addAccessibilityAction(scroll, tr("刷新消息")) { _, _ -> refreshPage() }
        }

        private fun refreshPage(): Boolean {
            if (loading || saving || this !== active || !visible()) return false
            refresh.isRefreshing = true
            load()
            return true
        }

        fun changed() {
            if (!loaded && !loading) return
            pending = true
            if (this === active && !loading && !saving && scroll.scrollY == 0) load()
            else if (!loading) draw()
        }

        fun display() {
            if (!loading && (!loaded || pending && scroll.scrollY == 0)) load()
        }

        fun readArticle(article: JSONObject) {
            val id = article.optString("id")
            val now = System.currentTimeMillis() / 1000
            val matching = items.filter {
                if (articles) it.previewKey() == article.previewKey()
                else it.optString("destination") == "announcement" && it.optString("resource") == id
            }
            if (matching.isEmpty()) return
            matching.forEach { it.put("read", now) }
            draw()
        }

        fun read(ids: Set<Long>) {
            if (articles || !loaded) return
            for (item in items) if (item.optLong("id") in ids) item.put("read", System.currentTimeMillis() / 1000)
            draw()
        }

        fun load(append: Boolean = false) {
            if (loading || saving || !visible()) return
            val cursor = if (append) before else 0L
            loading = true
            if (!append) pending = false
            failed = false
            draw()
            Core.worker.execute {
                val response = runCatching {
                    if (articles) Core.call("noticeAnnouncements")
                    else Core.call("noticePage", obj("before" to cursor, "messagesOnly" to messagesOnly))
                }
                Core.main.post {
                    loading = false
                    if (!visible()) {
                        refresh.isRefreshing = false
                        pending = true
                        return@post
                    }
                    refresh.isRefreshing = false
                    response.onSuccess { page ->
                        val raw = page.list()
                        val rows = if (articles) raw else raw.filter {
                            val target = it.optString("destination")
                            target != "support" && (!messagesOnly || target != "announcement")
                        }
                        items = if (append) (items + rows).distinctBy { it.optString("id") } else rows
                        if (!append) scroll.scrollTo(0, 0)
                        loaded = true
                        before = if (!articles && raw.size == 50) raw.last().optLong("id") else 0L
                        if (!articles) {
                            owner.applyUnread(page)
                            badges()
                            val ids = rows.filter { it.optLong("received") == 0L }.map { it.optLong("id") }
                            if (ids.isNotEmpty()) Core.worker.execute {
                                runCatching { Core.call("noticeReceipt", obj("ids" to JSONArray(ids), "read" to false)) }
                            }
                        }
                    }.onFailure {
                        failed = true
                        retryAppend = append
                    }
                    draw()
                    if (pending && !failed && this === active && scroll.scrollY == 0) display()
                }
            }
        }

        private fun draw(): Unit = with(container) {
            removeAllViews()
            val unread = items.filter { it.optLong("read") == 0L }
            if (!articles) {
                if (!owner.unifiedRewards && owner.snapshot.part("marketing").list().isNotEmpty()) {
                    panel {
                        menu(tr("旧版权益消息"), owner.snapshot.part("marketing").optInt("unread").toString()) {
                            owner.marketingInbox()
                        }
                    }
                }
                val toggle = context.action(if (unseenOnly) tr("全部消息") else tr("未读消息"), size = ActionSize.Small) {
                    unseenOnly = !unseenOnly
                    scroll.scrollTo(0, 0)
                    draw()
                }
                val read = if (unread.isEmpty()) null else context.action(tr("本页标为已读"), size = ActionSize.Small) {
                    mark(unread)
                }.apply { isEnabled = !loading && !saving }
                actionPair(toggle, read)
            }
            if (failed) btn(tr("重试")) { load(retryAppend) }
            else if (pending && !loading) txt(tr("有新消息，下拉刷新"), 14, context.hint, 12, center = true)
            val rows = if (unseenOnly) unread else items
            if (rows.isEmpty() && !loading && !failed) {
                val empty = when {
                    articles -> tr("暂无公告")
                    unseenOnly -> tr("无未读消息")
                    else -> tr("暂无消息")
                }
                txt(empty, 15, context.hint, 40, center = true)
            }
            rows.forEach { addCard(it) }
            if (loading && !refresh.isRefreshing)
                slot(ProgressBar(context, null, android.R.attr.progressBarStyleSmall), FILL, context.dp(28), top = 16)
            else if (!loading && !failed && before > 0L) btn(tr("加载更早消息")) { load(append = true) }
            slot(Space(context), h = context.dp(20))
            Unit
        }

        private fun addCard(item: JSONObject) {
            val announcement = articles || item.optString("destination") == "announcement"
            val title = item.localized("title")
            val body = item.localized("body")
            val unread = item.optLong("read") == 0L
            val date = day(item.optLong(if (articles) "starts" else "created"))
            container.panel(10) {
                pad(16, 14)
                background = RippleDrawable(ColorStateList.valueOf(0x154566AE), context.panelBackground(), null)
                row {
                    val icon = FrameLayout(context)
                    icon.addView(ImageView(context).apply {
                        setImageResource(if (announcement) R.drawable.ic_bulletin else R.drawable.ic_mail)
                        setColorFilter(if (unread) context.accent else context.hint)
                        pad(6)
                        background = context.box(if (unread) context.tint else context.surface, 16)
                        contentDescription = if (unread) tr("未读") else tr("已读")
                    }, FrameLayout.LayoutParams(context.dp(30), context.dp(30)))
                    if (unread) icon.addView(context.unreadDot(), FrameLayout.LayoutParams(context.dp(8), context.dp(8), Gravity.TOP or Gravity.END))
                    slot(icon, AUTO)
                    slot(Space(context), context.dp(10), 1)
                    slot(context.stack().apply {
                        txt(title, 16, context.ink, bold = unread || articles)
                        txt(if (articles) heading(item) + " · " + date else date, 12, context.hint, 2)
                    }, 0, AUTO, 1f)
                    if (articles || item.optString("destination").isNotBlank())
                        slot(context.label("›", 22, context.hint), AUTO)
                }
                if (!articles && body.isNotBlank()) txt(body, 14, context.hint, 9)
                isFocusable = true
                setOnClickListener {
                    if (!loading && !saving) {
                        val articleID = if (articles) item.optString("id") else item.optString("resource")
                        if (announcement && articleID.isNotBlank()) {
                            scroll.fling(0)
                            owner.openAnnouncement(articleID, parent = { show(tab) }) { article ->
                                pages.forEach { it.readArticle(article) }
                            }
                        } else if (item.optString("destination").isBlank()) mark(listOf(item))
                        else owner.readMessages(listOf(item), item.optString("destination"))
                    }
                }
                if (!articles) setOnLongClickListener { view ->
                    PopupMenu(context, view).apply {
                        if (unread) menu.add(tr("标为已读")).setOnMenuItemClickListener { mark(listOf(item)); true }
                        menu.add(tr("复制")).setOnMenuItemClickListener {
                            owner.copy(title, body.ifBlank { title })
                            true
                        }
                        show()
                    }
                    true
                }
            }
        }
    }
}
