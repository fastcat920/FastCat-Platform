package com.fastcat.platform.fastcat

import android.widget.LinearLayout
import org.json.JSONObject

private fun heading(article: JSONObject): String =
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
        val banner = context.label(heading(item) + " · " + item.optString("title"), 14, color, true).apply {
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

fun MainActivity.announcements() {
    call("noticeAnnouncements") { result ->
        sheet(tr("消息中心")) {
            inboxTabs(this, InboxTab.ANNOUNCEMENTS)
            val items = result.list()
            if (items.isEmpty()) txt(tr("暂无公告"), 15, hint, 16)
            items.forEach { item ->
                val dot = if (item.optLong("read") == 0L) "● " else ""
                panel {
                    txt(heading(item) + " · " + day(item.optLong("starts")), 14, hint)
                    menu(dot + item.optString("title")) { openAnnouncement(item.getString("id")) }
                }
            }
        }
    }
}

fun MainActivity.openAnnouncement(id: String) {
    call("noticeArticle", obj("id" to id)) { result ->
        val item = result.list().singleOrNull()
        if (item == null) {
            modal?.dismiss()
            notice(tr("公告已下架或不可见"))
            syncAlerts()
            return@call
        }
        sheet(heading(item), onDismiss = { if (logged && !isDestroyed && !isFinishing) render() }) {
            txt(item.getString("title"), 21, ink, 12, bold = true)
            txt(day(item.getLong("starts")), 14, hint, 6)
            txt(item.getString("body"), 16, ink, 18)
            btn(tr("全部公告")) { announcements() }
            btn(tr("返回消息中心")) { accountMessages() }
        }
        if (item.optLong("opened") == 0L) {
            val epoch = alertSession
            Core.worker.execute {
                val success = runCatching { acknowledgeArticle(item) }.isSuccess
                Core.main.post {
                    if (logged && epoch == alertSession && !isDestroyed) {
                        if (!success && item.optLong("read") == 0L) notice(tr("已读状态同步失败"))
                        syncAlerts()
                    }
                }
            }
        }
    }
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
        id.isEmpty() || current()?.optString("id") != id || current()?.optLong("round") != item.optLong("round") || alertClaim == key) return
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
                    txt(item.optString("title"), 18, ink, 14, bold = true)
                    btn(tr("查看公告"), true) { openAnnouncement(id) }
                    btn(tr("稍后查看")) { modal?.dismiss() }
                }
            }
        }
    }
}
