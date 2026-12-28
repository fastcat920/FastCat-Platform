package com.fastcat.platform.fastcat

import android.content.Intent
import android.content.res.ColorStateList
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import java.text.DateFormat
import java.util.Date
import org.json.JSONObject

private fun JSONObject.deviceTitle() = optString("name").ifBlank { tr("未知设备") }

private fun JSONObject.deviceSoftware(): String {
    val platform = when (optString("platform")) {
        "ios" -> "iOS"
        "tvos" -> "tvOS"
        "android" -> "Android"
        "macos" -> "macOS"
        "windows" -> "Windows"
        "linux" -> "Linux"
        else -> tr("未知平台")
    }
    val version = optString("version")
    val build = optLong("build")
    if (version.isBlank()) return platform
    return "$platform · FastCat $version" + if (build > 0) " ($build)" else ""
}

fun MainActivity.devices() {
    call("devices") { response -> showDevices(response.list()) }
}

private fun MainActivity.showDevices(all: List<JSONObject>) {
    val limit = account.optInt("devices")
    val others = all.filterNot { it.optBoolean("current") }.sortedWith(
        compareByDescending<JSONObject> { it.optString("session_state") == "active" }
            .thenByDescending { it.optLong("last_seen") },
    )
    sheet(tr("设备管理")) {
        panel {
            row {
                slot(context.label(tr("设备名额"), 17, bold = true), 0, AUTO, 1f)
                val count = if (limit > 0) "${all.size} / $limit" else all.size.toString()
                slot(context.label(count, 17, accent, true), AUTO)
            }
            if (limit > 0) {
                slot(ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
                    max = limit
                    progress = all.size.coerceAtMost(limit)
                    progressTintList = ColorStateList.valueOf(accent)
                    contentDescription = tr("设备名额已用 {0} / {1}", all.size, limit)
                }, top = 10)
            }
            txt(tr("退出登录仍占用名额，移除设备后释放。"), 13, hint, 8)
            btn(tr("扫码登录")) {
                startActivityForResult(Intent(this@showDevices, ScanActivity::class.java), 813)
            }
        }
        all.firstOrNull { it.optBoolean("current") }?.let {
            txt(tr("本机"), 14, hint, 18, true)
            devicePanel(this, it)
        }
        if (others.isNotEmpty()) {
            txt(tr("其他设备"), 14, hint, 18, true)
            others.forEach { devicePanel(this, it) }
        }
        if (all.isEmpty()) txt(tr("暂无已登记设备"), 15, hint, 20, center = true)
    }
}

private fun MainActivity.devicePanel(parent: LinearLayout, device: JSONObject) {
    val local = device.optBoolean("current")
    val id = device.optString("id")
    val title = device.deviceTitle()
    val state = device.optString("session_state")
    val status = when (state) {
        "active" -> tr("登录有效")
        "expired" -> tr("登录已过期")
        "signed_out" -> tr("未登录")
        else -> if (local) tr("登录有效") else tr("已登记")
    }
    val seen = device.optLong("last_seen")
    val time = if (seen > 0) DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT)
        .format(Date(seen * 1000)) else tr("暂无记录")
    parent.panel {
        row {
            slot(ImageView(context).apply {
                setImageResource(when (device.optString("platform")) {
                    "android", "ios" -> R.drawable.device_phone
                    "tvos" -> R.drawable.device_tv
                    else -> R.drawable.device_monitor
                })
                setColorFilter(accent)
                background = context.box(tint, 12)
                pad(9)
            }, dp(42), dp(42))
            slot(context.stack().apply {
                txt(title, 17, bold = true)
                txt(device.deviceSoftware(), 14, hint, 4)
                setPaddingRelative(dp(12), 0, 0, 0)
            }, 0, AUTO, 1f)
        }
        txt(tr("最近活跃") + "  " + time, 14, hint, 12)
        row(top = 8) {
            slot(context.stack().apply {
                txt(status, 14, if (state == "active" || local) good else hint, bold = true)
                txt("#" + id.takeLast(8), 13, hint, 3)
            }, 0, AUTO, 1f)
            slot(context.action(tr("移除"), danger = true) {
                val prompt = if (local) tr("移除本机？") else tr("移除设备？")
                val detail = if (local) tr("移除本机后，将退出登录并断开连接。")
                    else tr("移除后，{0} 将退出登录并失去连接权限。", title + " · #" + id.takeLast(8))
                confirm(prompt, detail) {
                    call("revoke", obj("id" to id)) {
                        if (local) closeAccount()
                        else {
                            modal?.dismiss()
                            refresh { showDevices(snapshot.list("devices")) }
                        }
                    }
                }
            }.apply {
                isEnabled = id.isNotEmpty()
                contentDescription = tr("移除 {0}", title)
            }, AUTO)
        }
    }
}
