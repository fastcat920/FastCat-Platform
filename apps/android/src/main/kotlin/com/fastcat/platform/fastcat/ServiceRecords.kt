package com.fastcat.platform.fastcat

import android.view.Gravity
import android.widget.LinearLayout
import org.json.JSONObject

fun MainActivity.trafficHistory(force: Boolean = false) {
    toolPage(
        tr("流量明细"),
        { backToProfile() },
        ProfilePage.TRAFFIC,
        serviceStyle = true,
        refresh = { trafficHistory(true) },
    ) {
        menuContent(this, "traffic", refresh = force) { result ->
            val days = result.list("days").sortedByDescending { it.optString("day") }
            if (days.isEmpty()) {
                serviceEmpty("bar_chart_outlined", serviceText("暂无流量记录"))
                return@menuContent
            }
            fun append(from: Int) {
                val end = minOf(from + 10, days.size)
                menuRows(days.subList(from, end)) { day -> trafficCard(day) }
                if (end < days.size) onServiceEnd { append(end) }
                else txt(tr("仅显示近一个月的流量明细"), 12, hint, 12, center = true)
            }
            append(0)
        }
    }
}

private fun LinearLayout.trafficCard(day: JSONObject) {
    serviceCard(
        if (childCount == 0 && (parent as? LinearLayout)?.indexOfChild(this) == 0) 0 else 12,
        14,
    ) {
        row {
            glyph("calendar_today_outlined", 16)
            gap(6)
            slot(context.label(day.optString("day"), 14, context.serviceInk, true), AUTO)
        }
        val up = day.optLong("up").coerceAtLeast(0)
        val down = day.optLong("down").coerceAtLeast(0)
        val total = if (up > Long.MAX_VALUE - down) Long.MAX_VALUE else up + down
        val group = slot(ServiceColumns(context), top = 12)
        fun stat(icon: String, label: String, amount: Long, color: Int) {
            group.slot(
                context.stack().apply {
                    row {
                        gravity = Gravity.CENTER
                        glyph(icon, 14, color)
                        gap(4)
                        slot(context.label(label, 12, color), AUTO)
                    }
                    txt(serviceTraffic(amount), 14, top = 4, bold = true, center = true)
                }
            )
        }
        stat("upload_outlined", tr("上传"), up, context.tone("#007AFF", "#0A84FF"))
        stat("download_outlined", tr("下载"), down, context.serviceSuccess)
        stat("data_usage_outlined", tr("总计"), total, context.tone("#AF52DE", "#BF5AF2"))
    }
}

fun MainActivity.documents(force: Boolean = false) {
    toolPage(
        tr("使用文档"),
        { backToProfile() },
        ProfilePage.DOCUMENTS,
        serviceStyle = true,
        refresh = { documents(true) },
    ) {
        val args = obj("guideReader" to true, "english" to InterfaceLanguage.usesEnglish())
        menuContent(this, "content", args, refresh = force) { result ->
            val groups =
                result
                    .list()
                    .filter { it.optString("kind") == "guide" }
                    .groupBy { it.optString("category").ifBlank { tr("未分类") } }
            if (groups.isEmpty()) serviceEmpty("menu_book_outlined", serviceText("暂无文档"))
            for ((name, articles) in groups) {
                serviceSection(name, if (childCount == 0) 0 else 16)
                serviceCard(10) {
                    pad(16, 6)
                    menuRows(articles) { item ->
                        val updated = item.optLong("updated")
                        val stamp = if (updated > 0) tr("更新：{0}", serviceDate(updated)) else ""
                        if (childCount > 0) slot(android.widget.Space(context), 1, dp(4))
                        serviceItem("article_outlined", item.optString("title"), stamp) {
                            readGuide(item.optString("reader"))
                        }
                    }
                }
            }
        }
    }
}
