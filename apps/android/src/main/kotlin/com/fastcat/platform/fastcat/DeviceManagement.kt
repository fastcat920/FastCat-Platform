package com.fastcat.platform.fastcat

import android.content.Intent
import android.view.View
import android.widget.LinearLayout
import org.json.JSONObject

private fun JSONObject.deviceTitle(): String {
    val name = optString("name").trim()
    if (optString("platform").equals("ios", true) && (name.isEmpty() || name.equals("ios", true)))
        return tr("苹果移动设备")
    return name.ifEmpty { tr("未知设备") }
}

private fun JSONObject.platformName() =
    when (val id = optString("platform")) {
        "ios" -> "iOS"
        "tvos" -> "tvOS"
        "android" -> "Android"
        "macos" -> "macOS"
        "windows" -> "Windows"
        "linux" -> "Linux"
        else -> id.ifBlank { tr("未知") }
    }

private fun JSONObject.isRemovedDevice() =
    optString("state") == "removed" || optString("session_state") in listOf("expired", "signed_out")

private fun JSONObject.isOnlineDevice() =
    optString("state") == "online" || optString("vpn_state") == "online"

private fun JSONObject.lastContact() =
    optLong("last_online").takeIf { it > 0 } ?: optLong("last_seen")

private fun JSONObject.removalSource() =
    when (optString("removed_by")) {
        "idle" -> tr("自动移除")
        "expired" -> tr("登录过期")
        "logout" -> tr("退出登录")
        "member" -> tr("用户移除")
        "admin" -> tr("管理员移除")
        "account" -> tr("账号变更")
        else -> ""
    }

internal fun sortedRoster(records: List<JSONObject>): Pair<List<JSONObject>, List<JSONObject>> {
    val (removed, all) = records.partition { it.isRemovedDevice() }
    val active =
        all.sortedWith(
            compareByDescending<JSONObject> { it.optBoolean("current") }
                .thenByDescending { it.isOnlineDevice() }
                .thenByDescending { it.lastContact() }
                .thenBy { it.optString("id") }
        )
    return active to removed.sortedByDescending { it.optLong("removed_at") }
}

fun MainActivity.devices() {
    val scan =
        serviceControl("qr_code_scanner", tr("扫一扫登录设备")) {
            startActivityForResult(Intent(this, ScanActivity::class.java), 813)
        }
    serviceForm(tr("设备管理"), action = scan, refresh = { devices() }) {
        menuContent(this, "devices", refresh = true) { response ->
            val records = response.list()
            val (active, removed) = sortedRoster(records)
            val limit = account.optInt("devices")
            serviceCard(0) {
                row {
                    slot(
                        serviceIcon("devices_outlined", 24, serviceInk, 44).apply {
                            background = box(serviceInk and 0x00FFFFFF or 0x1A000000, 12)
                        },
                        dp(44),
                        dp(44),
                    )
                    gap(12)
                    slot(
                        stack().apply {
                            txt(serviceText("当前设备"), 16, bold = true)
                            txt(
                                tr(
                                    "活跃 {0} 台 · 限额 {1}",
                                    active.size,
                                    if (limit > 0) limit.toString() else tr("无限制"),
                                ),
                                12,
                                top = 4,
                            )
                            txt(tr("离线超过30天的设备会被自动移除"), 12, hint, 6)
                        },
                        0,
                        AUTO,
                        1f,
                    )
                }
            }
            if (records.isEmpty())
                serviceEmpty("devices_other_outlined", tr("暂无设备记录"), tr("登录过的设备会显示在这里，方便你随时移除。"))
            active.forEachIndexed { i, device -> deviceCard(this, device, if (i == 0) 16 else 10) }
            if (removed.isNotEmpty())
                serviceCard(if (active.isEmpty()) 8 else 18, 14) {
                    val toggle = row {
                        minimumHeight = dp(44)
                        slot(
                            stack().apply {
                                row {
                                    glyph("history_outlined", 20, hint)
                                    gap(8)
                                    slot(label(tr("历史设备"), 16, ink, true), AUTO)
                                    gap(8)
                                    slot(
                                        label(removed.size.toString(), 12, ink).apply {
                                            pad(8, 3)
                                            background =
                                                box(context.hint and 0xFFFFFF or 0x1F000000, 24)
                                        },
                                        AUTO,
                                    )
                                }
                                txt(tr("仅保留 90 天内的移除记录，超期设备将自动清理"), 12, hint, 4)
                            },
                            0,
                            AUTO,
                            1f,
                        )
                    }
                    val arrow = toggle.glyph("chevron_right", 24, hint)
                    val history = slot(stack().apply { visibility = View.GONE }, top = 12)
                    toggle.serviceTap(12) {
                        val expand = history.visibility != View.VISIBLE
                        if (expand && history.childCount == 0) {
                            history.menuRows(removed) { device ->
                                deviceCard(this, device, if (childCount == 0) 0 else 10)
                            }
                        }
                        history.visibility = if (expand) View.VISIBLE else View.GONE
                        arrow.rotation = if (expand) 90f else 0f
                        if (android.os.Build.VERSION.SDK_INT >= 30)
                            toggle.stateDescription = if (expand) tr("已展开") else tr("已收起")
                    }
                }
            if (records.any { it.optLong("located_at") > 0 })
                txt("IP by DB-IP", 12, hint, 12, center = true)
        }
    }
}

private fun LinearLayout.deviceChip(icon: String, value: String) {
    slot(
        context.stack(true).apply {
            background = context.box(context.hint and 0xFFFFFF or 0x17000000, 10)
            pad(10, 8)
            glyph(icon, 14, context.hint)
            gap(6)
            slot(context.label(value, 12), AUTO)
        },
        AUTO,
    )
}

private fun MainActivity.deviceCard(parent: LinearLayout, d: JSONObject, top: Int) {
    val current = d.optBoolean("current")
    val id = d.optString("id")
    val title = d.deviceTitle()
    val removed = d.isRemovedDevice()
    val expired =
        d.optString("session_state") == "expired" || d.optString("removed_by") == "expired"
    val (status, tint) =
        when {
            removed && expired -> tr("已过期") to serviceInk
            removed -> tr("已移除") to serviceError
            d.isOnlineDevice() -> tr("在线") to serviceSuccess
            else -> tr("离线占用") to serviceWarning
        }
    parent.serviceCard(top, 14) {
        row {
            slot(label(title, 16, ink, true), 0, AUTO, 1f)
            gap(8)
            servicePill(status, tint, 4)
            if (!removed) {
                gap(8)
                slot(
                    serviceIcon("delete_outline", 24, serviceError, 44).apply {
                        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
                        contentDescription = tr("移除 {0}", title)
                        serviceTap(22) {
                            val message =
                                if (current) tr("这台设备是当前登录设备，移除后会立即退出登录。")
                                else tr("移除 \"{0}\"?", title)
                            val page = modal
                            val session = alertSession
                            confirm(tr("移除设备"), message, tr("移除")) {
                                if (
                                    page !== modal ||
                                        page?.isShowing != true ||
                                        session != alertSession
                                )
                                    return@confirm
                                call("revoke", obj("id" to id)) {
                                    if (session == alertSession) {
                                        if (current) closeAccount()
                                        else
                                            refresh {
                                                if (page === modal && page.isShowing && !mandatory)
                                                    devices()
                                                success(tr("设备已移除"))
                                            }
                                    }
                                }
                            }
                        }
                        isEnabled = id.isNotEmpty()
                    },
                    dp(44),
                    dp(44),
                )
            }
        }
        val version = d.optString("version")
        val build = d.optLong("build")
        row(10) {
            deviceChip("phone_android_outlined", d.platformName())
            gap(8)
            deviceChip(
                "monitor_heart_outlined",
                if (version.isBlank()) tr("未知版本") else version + if (build > 0) " ($build)" else "",
            )
        }
        row(8) { deviceChip("schedule_outlined", tr("最后在线") + " " + serviceDate(d.lastContact())) }
        fun info(key: String, value: String) {
            if (value.isNotBlank()) txt("$key: $value", 12, hint, 4).setTextIsSelectable(true)
        }
        info(tr("设备标识"), id)
        info(tr("系统版本"), d.optString("os_version"))
        info(
            tr("归属地"),
            listOf(d.localized("location"), d.localized("isp"))
                .filter { it.isNotBlank() }
                .joinToString(" · "),
        )
        if (d.optLong("removed_at") > 0)
            info(serviceText("移除时间"), serviceDate(d.optLong("removed_at")))
        info(tr("移除来源"), d.removalSource())
        if (current) txt(serviceText("当前设备"), 12, serviceInk, 8, true)
    }
}

internal fun deviceCountText(count: Int, limit: Int) =
    "$count / " + if (limit == 0) tr("不限设备") else limit.toString()
