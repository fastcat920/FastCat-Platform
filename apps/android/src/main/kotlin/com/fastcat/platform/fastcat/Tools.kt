package com.fastcat.platform.fastcat

import android.app.ActivityManager
import android.util.Base64
import android.webkit.CookieManager
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import android.text.Editable
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.widget.*
import org.json.JSONArray
import org.json.JSONObject

private fun LinearLayout.toolToggle(name: String, on: Boolean, icon: Int = 0): Switch {
    val toggle = Switch(context).apply {
        text = name
        minHeight = context.dp(FCLayout.menu)
        setTextColor(context.ink)
        isChecked = on
    }
    if (icon == 0) slot(toggle)
    else settingsRow(icon) { slot(toggle, 0, AUTO, 1f) }
    return toggle
}

private fun MainActivity.change(args: JSONObject, next: (JSONObject) -> Unit) {
    work(
        { Core.call("toolChange", args) },
        error = { if (it == "invalid_input") notice(tr("请检查地址或重复规则")) else fail(it) },
        done = next,
    )
}

enum class ProfilePage { TOOLS, DOCUMENTS, TRAFFIC, ABOUT, PREFERENCES }

// These pages replace the account content. A background status refresh must
// never remove the editor or discard a partially typed address.
fun MainActivity.toolPage(
    title: String,
    parent: () -> Unit = { tools() },
    page: ProfilePage = ProfilePage.TOOLS,
    serviceStyle: Boolean = false,
    action: View? = null,
    refresh: (() -> Unit)? = null,
    footer: View? = null,
    body: LinearLayout.() -> Unit,
) {
    if (!logged || tab != 3 || mandatory) return
    (modal as? DetailDialog)?.finishPendingClose()
    toolResume = null
    val changed = title != toolTitle
    toolTitle = title
    val back = {
        returningToParent = true
        try { parent() } finally { returningToParent = false }
    }
    toolBack = back
    profilePage = page
    (host.getChildAt(0) as? RootBars)?.let { profileRoot = it }
    host = newPageHost()
    if (serviceStyle) host.setBackgroundColor(serviceBackground)
    host.memberHeader(title, action) { pages.back() }
    if (serviceStyle) host.serviceScroll(refresh, body) else showPage(build = body)
    if (footer != null) host.slot(footer)
    pages.display(host, back = returningToParent, motion = changed,
        under = if (returningToParent) rootHost else null)
}

internal fun MainActivity.backToProfile() {
    toolBack = null
    toolResume = null
    render()
}

private fun MainActivity.servicePage(title: String, page: ProfilePage, body: LinearLayout.() -> Unit) =
    toolPage(title, { backToProfile() }, page, body=body)

@Suppress("SetJavaScriptEnabled")
internal fun MainActivity.readGuide(page: String) {
    val dialog = DetailDialog(this, if (dark) android.R.style.Theme_DeviceDefault_NoActionBar
        else android.R.style.Theme_DeviceDefault_Light_NoActionBar)
    val reader = WebView(this)
    reader.settings.apply {
        allowFileAccess = false
        allowContentAccess = false
        domStorageEnabled = false
        javaScriptCanOpenWindowsAutomatically = false
        // The SDK emits a local shell with opaque, sandboxed srcdoc. No app bridge.
        javaScriptEnabled = true
    }
    CookieManager.getInstance().setAcceptThirdPartyCookies(reader, false)
    reader.webViewClient = object : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            val url = request.url
            if (url.scheme == "about") return false
            if (request.hasGesture() && url.scheme in listOf("https", "http") &&
                url.host != null && url.userInfo == null) {
                runCatching {
                    startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE))
                }.onFailure { notice(tr("没有可用的浏览器")) }
                return true
            }
            return request.isForMainFrame || url.scheme != "https"
        }
    }
    val column = stack()
    column.setBackgroundColor(serviceBackground)
    dialog.window?.let { column.insetForSystemBars(it) }
    column.memberHeader(tr("使用文档")) { dialog.cancel() }
    column.slot(reader, FILL, 0, 1f)
    dialog.setOnDismissListener {
        column.removeView(reader)
        reader.stopLoading()
        reader.destroy()
    }
    dialog.present(column)
    reader.loadData(Base64.encodeToString(page.toByteArray(), Base64.NO_WRAP), "text/html", "base64")
}

fun MainActivity.tools(): Unit =
    servicePage(tr("工具设置"), ProfilePage.TOOLS) {
        menuContent(this, "tools") { data ->
            val themes = listOf(tr("跟随系统"), tr("浅色"), tr("深色"))
            val prefs = getSharedPreferences("interface", Context.MODE_PRIVATE)
            val index = prefs.getInt("theme", 0).coerceIn(0, 2)
            val languages = linkedMapOf("system" to tr("跟随系统"), "zh" to "简体中文", "en" to "English")
            txt(tr("应用"), 17, bold = true)
            menuCard {
                menu(tr("语言"), languages.getValue(InterfaceLanguage.choice), R.drawable.ic_language) {
                    toolPage(tr("语言")) {
                        menuCard {
                            languages.forEach { (code, name) ->
                                menu(name, selected = code == InterfaceLanguage.choice) {
                                    InterfaceLanguage.select(this@tools, code)
                                    tools()
                                }
                            }
                        }
                    }
                }
                menu(tr("主题"), themes[index], R.drawable.ic_appearance) {
                    toolPage(tr("主题")) {
                        menuCard {
                            themes.forEachIndexed { i, name ->
                                menu(name, selected = i == index) {
                                    if (i == index) tools()
                                    else {
                                        prefs.edit().putInt("theme", i).apply()
                                        recreate()
                                    }
                                }
                            }
                        }
                    }
                }
                menu(tr("连接保护"), icon = R.drawable.ic_protection) { protection() }
                val auto = toolToggle(tr("启动时自动连接"), data.optBoolean("auto"), R.drawable.power)
                auto.setOnClickListener {
                    val value = auto.isChecked
                    auto.isChecked = !value
                    change(obj("action" to "auto", "auto" to value)) {
                        auto.isChecked = it.optBoolean("auto")
                    }
                }
            }
            txt(tr("网络"), 17, top = 16, bold = true)
            menuCard {
                menu(
                    tr("DNS"),
                    if (data.optString("dns").isBlank() || data.optBoolean("dnsDisabled")) tr("自动")
                    else tr("自定义"), R.drawable.ic_globe,
                ) {
                    dnsTools()
                }
                menu(tr("应用分流"), appScope().label(), R.drawable.ic_apps) { excludedApps() }
                menu(tr("自定义分流"), data.list("rules").size.toString(), R.drawable.ic_routes) { routing(data) }
                menu(tr("服务状态"), icon = R.drawable.ic_status) { serviceChecks(Diagnostic.STATUS) }
                menu(tr("网络诊断"), icon = R.drawable.ic_pulse) { serviceChecks(Diagnostic.NETWORK) }
                menu(tr("流媒体与 AI 检测"), icon = R.drawable.ic_media) { serviceChecks(Diagnostic.MEDIA) }
            }
            txt(tr("其他"), 17, top = 16, bold = true)
            menuCard {
                menu(tr("通知偏好"), MobileAlerts.description(context), R.drawable.ic_bell) { preferences() }
                menu(
                    tr("关于"),
                    if (remote.has("update"))
                        tr("新版 {0}", remote.part("update").optString("version"))
                    else BuildConfig.VERSION_NAME,
                    R.drawable.ic_about,
                ) {
                    aboutTools()
                }
            }
        }
    }

fun MainActivity.aboutTools(fromProfile: Boolean = false) {
    toolPage(tr("关于"), { if (fromProfile) backToProfile() else tools() },
        if (fromProfile) ProfilePage.ABOUT else ProfilePage.TOOLS) {
        row(top = 12) {
            gravity = android.view.Gravity.CENTER
            slot(android.widget.ImageView(context).apply { setImageResource(R.drawable.fastcat_logo) }, dp(68), dp(68))
        }
        txt(tr("快猫"), 22, top = 8, bold = true, center = true)
        txt("V" + BuildConfig.VERSION_NAME, 15, hint, 6, center = true)
        panel {
            menu(tr("检查更新"), icon = R.drawable.ic_update) { checkUpdates(true) }
            val pre = toolToggle(tr("预下载更新"), ApkPrefetch.enabled(context), R.drawable.ic_cloud)
            pre.setOnCheckedChangeListener { _, on ->
                ApkPrefetch.enable(context, on)
                if (on) checkUpdates(false)
            }
            txt(tr("仅在非计费网络下下载，安装前会请你确认。"), 14, hint)
            menu(tr("运行日志"), icon = R.drawable.ic_article) { toolLog(fromProfile = fromProfile) }
        }
        panel {
            listOf(
                    tr("隐私政策") to remote.optString("privacy"),
                    tr("服务条款") to remote.optString("terms"),
                )
                .forEach { (title, url) -> if (!url.isNullOrBlank()) menu(title) { open(url) } }
        }
    }
}

internal fun MainActivity.linkType(): String {
    val cm=getSystemService(android.net.ConnectivityManager::class.java)
    val cap=cm.getNetworkCapabilities(cm.activeNetwork) ?: return ""
    return when {
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI) -> "Wi-Fi"
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_CELLULAR) -> "Mobile"
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_ETHERNET) -> "Ethernet"
        else -> ""
    }
}

internal fun MainActivity.reconnectTools(
    pending: AppScope? = null,
    onApplied: (() -> Unit)? = null,
) {
    if (!connected || busy || switching) return
    val epoch = alertSession
    call("disconnect") {
        applyStatus(it)
        fun restart(attempt: Int) {
            if (
                isDestroyed ||
                    isFinishing ||
                    epoch != alertSession ||
                    !logged ||
                    connected ||
                    mandatory
            )
                return
            if (!Tunnel.running && !busy && foreground) {
                if (pending == null) toggle()
                else connectApps(pending) { ok ->
                    if (epoch == alertSession && logged) {
                        if (ok) onApplied?.invoke()
                        else {
                            notice(tr("重连失败，保留原排除设置"))
                            if (foreground && !isDestroyed && !isFinishing && !connected) {
                                fun restore(n: Int) {
                                    if (isDestroyed || isFinishing || epoch != alertSession || !logged || !foreground || connected || mandatory) return
                                    if (!Tunnel.running && !busy) toggle()
                                    else if (n < 30) Core.main.postDelayed({ restore(n + 1) }, 150)
                                }
                                restore(0)
                            }
                        }
                    }
                }
            }
            else if (attempt < 30 && foreground)
                Core.main.postDelayed({ restart(attempt + 1) }, 150)
            else notice(if (pending == null) tr("已保存，对新连接生效") else tr("重连失败，保留原排除设置"))
        }
        restart(0)
    }
}

private fun MainActivity.routing(data: JSONObject, editing: Int? = null) {
    toolPage(tr("自定义分流"), { if (editing != null) routing(data) else tools() }) {
        fun describeRules(prefs: JSONObject): String {
            val lib = prefs.optJSONObject("library") ?: return tr("内置规则")
            val revision = lib.optLong("revision")
            val status = when (lib.optString("state")) {
                "retry" -> tr("更新失败，稍后重试")
                "updating" -> tr("正在更新")
                else -> if (revision > 0) tr("已加载") else tr("内置规则")
            }
            val stamp = lib.optLong("updated")
            val date = if (stamp > 0) java.text.DateFormat.getDateTimeInstance().format(java.util.Date(stamp * 1000)) else ""
            return listOf(if (revision > 0) "V$revision" else "", status, date).filter { it.isNotEmpty() }.joinToString(" · ")
        }
        txt(tr("分流规则库"), 16, bold = true)
        val details = txt(describeRules(data), 14, hint)
        btn(tr("检查规则更新")) {
            work({ Core.call("ruleCheck") }, done = { details.text = describeRules(it) })
        }
        txt(tr(data.optString("rulesHint")), 14, hint, 12)
        val rows = data.list("rules")
        val old = editing?.let { rows[it] }
        val input = field(tr("域名、IP 或 CIDR"), value = old?.optString("host").orEmpty())
        val direct = toolToggle(tr("直连"), old?.optBoolean("direct") == true)
        btn(if (old == null) tr("添加规则") else tr("保存修改"), true) {
            val args =
                obj(
                    "action" to if (old == null) "add" else "edit",
                    "host" to input.value,
                    "direct" to direct.isChecked,
                )
            if (old != null) args.put("index", editing).put("previous", old.getString("host"))
            call("checkRule", args) { check ->
                if (check.optBoolean("ok")) change(args) { routing(it) }
                else {
                    input.requestFocus()
                    input.error = tr(check.optString("reason")) + if (check.optInt("index") > 0) " #" + check.optInt("index") else ""
                }
            }
        }
        if (editing != null) {
            btn(tr("取消编辑")) { routing(data) }
            return@toolPage
        }
        txt(tr("保存后对新连接生效，现有连接保持不变"), 14, hint, 10)
        if (connected) btn(tr("应用并重连")) { reconnectTools() }
        if (rows.isEmpty()) txt(tr("暂无自定义规则"), 15, hint, 16)
        rows.forEachIndexed { index, r ->
            val name = r.getString("host")
            fun move(cmd: String) {
                change(obj("action" to cmd, "index" to index, "host" to name)) { routing(it) }
            }
            panel {
                menu(name, if (r.optBoolean("direct")) tr("直连") else tr("代理")) {
                    routing(data, index)
                }
                row {
                    if (index > 0) slot(action(tr("上移")) { move("up") }, 0, AUTO, 1f)
                    if (index < rows.lastIndex) slot(action(tr("下移")) { move("down") }, 0, AUTO, 1f)
                    slot(action(tr("删除"), danger = true, size = ActionSize.Medium) { move("remove") }, 0, AUTO, 1f)
                }
            }
        }
    }
}

private fun MainActivity.toolLog(op: String = "toolLog", fromProfile: Boolean = false) {
    call(op) { result ->
        toolPage(tr("运行日志"), { aboutTools(fromProfile) }) {
            txt(tr("仅保留最近 100 条应用记录供下次启动查看，退出账号后清除。不记录访问地址。"), 14, hint)
            var events = result.list("events")
            val titles =
                mapOf(
                    "speed" to tr("下载测速"),
                    "networkSync" to tr("刷新配置"),
                    "connect" to tr("连接"),
                    "disconnect" to tr("断开"),
                    "select" to tr("选择线路"),
                    "mediaCheck" to tr("流媒体与 AI 检测"),
                    "lineCheck" to tr("网络诊断"),
                    "toolChange" to tr("工具设置"),
                    "health" to tr("连接"),
                    "network" to tr("服务状态"),
                    "toolStatus" to tr("服务状态"),
                    "remote" to tr("检查更新"),
                )
            val dropped = result.optInt("dropped")
            if (dropped > 0) txt(tr("已移除旧记录") + " · $dropped")
            val query = field(tr("搜索日志"))
            val paused = result.optBoolean("paused")
            btn(if (paused) tr("恢复记录") else tr("暂停记录")) {
                toolLog(if (paused) "toolLogResume" else "toolLogPause", fromProfile)
            }
            val errors = toolToggle(tr("仅看失败"), false)
            btn(tr("刷新")) { toolLog(fromProfile = fromProfile) }
            btn(tr("清空日志"), danger = true) { toolLog("toolLogClear", fromProfile) }
            val lines = slot(stack())
            fun matching() = events.asReversed()
                .filter { !errors.isChecked || !it.optBoolean("ok") }
                .map { e ->
                    val name = e.optString("action")
                    val count = e.optInt("count")
                    val status = e.optString("code").ifEmpty { tr("成功") }
                    e.optString("at") + " · " + (titles[name] ?: name) + " · " + status + if (count > 1) " × $count" else ""
                }.filter { it.contains(query.text.toString(), ignoreCase = true) }
            btn(tr("复制筛选结果")) { matching().takeIf { it.isNotEmpty() }?.let { copy("FastCat", it.joinToString("\n")) } }
            fun populate() {
                lines.removeAllViews()
                matching().forEach { lines.txt(it, 14) }
                if (lines.childCount == 0) lines.txt(tr("暂无记录"))
            }
            val epoch = alertSession
            var snapshot = result.toString()
            fun pollLogs() {
                if (!lines.isAttachedToWindow || !logged || epoch != alertSession || isDestroyed || paused) return
                if (!this@toolLog.foreground || busy) {
                    lines.postDelayed({ pollLogs() }, 2000)
                    return
                }
                Core.worker.execute {
                    val fresh = runCatching { Core.call("toolLog") }.getOrNull()
                    Core.main.post {
                        if (lines.isAttachedToWindow && logged && epoch == alertSession && !isDestroyed) {
                            if (fresh != null && snapshot != fresh.toString()) {
                                snapshot = fresh.toString()
                                events = fresh.list("events")
                                populate()
                            }
                            lines.postDelayed({ pollLogs() }, 2000)
                        }
                    }
                }
            }
            if (!paused) lines.postDelayed({ pollLogs() }, 2000)
            query.addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) { populate() }
            })
            errors.setOnCheckedChangeListener { _, _ -> populate() }
            populate()
        }
    }
}

private fun MainActivity.protection() {
    val sys = Uri.parse("package:" + packageName)
    toolPage(tr("连接保护")) {
        toolResume = { protection() }
        val free =
            getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(packageName)
        val notifications =
            getSystemService(NotificationManager::class.java).areNotificationsEnabled()
        fun openSetting(intent: Intent) {
            runCatching { startActivity(intent) }
                .onFailure {
                    runCatching {
                            startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, sys))
                        }
                        .onFailure { notice(tr("无法打开系统设置")) }
                }
        }
        panel {
            menu(tr("电池优化"), if (free) tr("已豁免") else tr("系统管理")) {
                openSetting(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            }
            if (Build.VERSION.SDK_INT >= 28) {
                val restricted =
                    getSystemService(ActivityManager::class.java).isBackgroundRestricted
                menu(tr("后台运行"), if (restricted) tr("受限制") else tr("已允许")) {
                    openSetting(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, sys))
                }
            }
            menu(tr("通知权限"), if (notifications) tr("已开启") else tr("已关闭")) {
                openSetting(
                    Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
                )
            }
            menu(tr("VPN 设置"), if (connected) tr("已连接") else tr("未连接")) {
                openSetting(Intent(Settings.ACTION_VPN_SETTINGS))
            }
        }
        txt(tr("后台频繁断开时，请检查电池限制和通知权限。"), 14, hint, 12)
        txt(
            when (Build.MANUFACTURER.lowercase()) {
                "xiaomi",
                "redmi",
                "poco" -> tr("请允许后台自启动，并将省电策略设为无限制。")
                "huawei",
                "honor" -> tr("请在启动管理中允许自启动、关联启动和后台活动。")
                "oppo", "realme", "oneplus" -> tr("在应用耗电管理中允许后台活动和自启动。")
                "vivo", "iqoo" -> tr("在后台耗电管理中允许高耗电，并在权限管理中允许自启动。")
                "samsung" -> tr("在电池的后台使用限制中，将应用加入从不休眠列表。")
                else -> tr("请检查系统的自启动权限，强行停止后需要重新打开应用。")
            },
            14,
            hint,
            8,
        )
        txt(tr("如果系统支持，请在最近任务中锁定快猫，避免清理时中断连接。"), 14, hint, 8)
        btn(tr("自启动管理")) {
            val component = when (Build.MANUFACTURER.lowercase()) {
                "xiaomi", "redmi", "poco" -> "com.miui.securitycenter/com.miui.permcenter.autostart.AutoStartManagementActivity"
                "huawei", "honor" -> "com.huawei.systemmanager/.startupmgr.ui.StartupNormalAppListActivity"
                "oppo", "realme", "oneplus" -> "com.coloros.safecenter/.permission.startup.StartupAppListActivity"
                "vivo", "iqoo" -> "com.vivo.permissionmanager/.activity.BgStartUpManagerActivity"
                else -> ""
            }
            val target = android.content.ComponentName.unflattenFromString(component)
            if (target != null) openSetting(Intent().setComponent(target))
            else openSetting(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, sys))
        }
        btn(tr("应用设置")) { openSetting(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, sys)) }
        btn(tr("刷新")) { protection() }
    }
}

private fun MainActivity.exclusionKey() =
    "excluded." + account.optString("id").ifEmpty { account.optString("email") }

data class AppScope(val ids: Set<String>, val only: Boolean) {
    fun label() = when {
        only -> tr("仅代理选中应用")
        ids.isEmpty() -> tr("全部应用")
        else -> tr("绕过选中应用")
    }
}
fun MainActivity.appScope(): AppScope {
    val prefs = getSharedPreferences("interface", Context.MODE_PRIVATE)
    val key = exclusionKey()
    return if (prefs.getBoolean("$key.enabled", true)) AppScope(prefs.getStringSet(key, emptySet()).orEmpty(), prefs.getBoolean("$key.only", false))
    else AppScope(emptySet(), false)
}

internal data class ToolApp(val id: String, val title: String, val system: Boolean, val visible: Boolean = true)
internal fun ToolApp.matches(query: String, chosen: Boolean, only: Boolean, systemApps: Boolean): Boolean =
    (!only || chosen) && (systemApps || !system || chosen) &&
        (id.contains(query, true) || title.contains(query, true))

private fun MainActivity.excludedApps() {
    val key = exclusionKey()
    val prefs = getSharedPreferences("interface", Context.MODE_PRIVATE)
    val epoch = alertSession
    var saved = prefs.getStringSet(key, emptySet()).orEmpty().toSet()
    val selected = saved.toMutableSet()
    var wasEnabled = prefs.getBoolean("$key.enabled", selected.isNotEmpty())
    var active = wasEnabled
    var wasOnly = prefs.getBoolean("$key.only", false)
    var include = wasOnly
    fun valid(): Boolean {
        if (active && include && selected.isEmpty()) {
            notice(tr("请至少选择一个应用"))
            return false
        }
        return true
    }
    lateinit var editor: () -> Unit
    fun commit(ids: Set<String>, on: Boolean) {
        if (epoch != alertSession || key != exclusionKey()) return
        saved = ids
        wasEnabled = on
        wasOnly = include
        prefs.edit().putBoolean("$key.only", include).putStringSet(key, ids).putBoolean("$key.enabled", on).apply()
    }
    fun back() {
        if (epoch != alertSession) return
        if (selected == saved && wasEnabled == active && wasOnly == include) { tools(); return }
        toolPage(tr("未保存的修改"), { editor() }) {
            txt(tr("应用分流将在下次连接时生效。"))
            btn(tr("保存并返回"), true) { if (valid()) { commit(selected.toSet(), active); tools() } }
            btn(tr("继续编辑")) { editor() }
            btn(tr("放弃修改"), danger = true) { tools() }
        }
    }
    val pm = packageManager
    editor = {
        toolPage(tr("应用分流"), ::back) {
            val modes = RadioGroup(context)
            listOf(tr("全部应用"), tr("仅代理选中应用"), tr("绕过选中应用")).forEachIndexed { i, name ->
                modes.addView(RadioButton(context).apply {
                    id = android.view.View.generateViewId()
                    text = name
                    setTextColor(context.ink)
                    minHeight = context.dp(48)
                    isChecked = if (i == 0) !active else active && include == (i == 1)
                    setOnCheckedChangeListener { _, checked ->
                        if (checked) { active = i != 0; include = i == 1 }
                    }
                })
            }
            slot(modes)
            txt(tr("长按应用复制包名"), 14, hint)
            val search = field(tr("搜索应用或包名"))
            val only = toolToggle(tr("仅看已选"), false)
            val system = toolToggle(tr("系统应用"), false)
            val count = txt(tr("正在加载…"), 14, hint, 6)
            fun save(apply: Boolean) {
                if (epoch != alertSession || key != exclusionKey()) return
                if (!valid()) return
                val ids = selected.toSet()
                val on = active
                if (apply && connected) {
                    reconnectTools(AppScope(if (on) ids else emptySet(), on && include)) { commit(ids, on) }
                } else {
                    commit(ids, on)
                    success(tr("已保存，下次连接时生效"))
                }
            }
            btn(tr("保存"), true) { save(false) }
            if (connected) btn(tr("应用并重连")) { save(true) }
            val initial = selected.toSet()
            val icons = android.util.LruCache<String, android.graphics.drawable.Drawable>(64)
            btn(tr("清空选择")) { selected.clear(); active = false; editor() }
            val list = slot(stack())
            Core.worker.execute {
                val result = runCatching {
                    val apps =
                        pm.queryIntentActivities(
                                Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER),
                                0,
                            )
                            .filter { it.activityInfo.packageName != packageName }
                            .associate {
                                val id = it.activityInfo.packageName
                                id to
                                    ToolApp(
                                        id,
                                        it.loadLabel(pm).toString(),
                                        (it.activityInfo.applicationInfo.flags and
                                            ApplicationInfo.FLAG_SYSTEM) != 0,
                                    )
                            }
                    (apps.keys + initial)
                        .map { apps[it] ?: ToolApp(it, it, false, false) }
                        .sortedWith(compareBy<ToolApp> { it.id !in initial }.thenBy { it.title.lowercase() })
                }
                Core.main.post ready@{
                    if (!list.isAttachedToWindow || isDestroyed || epoch != alertSession) return@ready
                    val apps =
                        result.getOrElse {
                            count.text = tr("加载失败")
                            list.btn(tr("重试")) { editor() }
                            return@ready
                        }
                    fun updateCount() {
                        count.text = tr("已选 {0} / 100", selected.size)
                    }
                    fun populate() {
                        list.removeAllViews()
                        updateCount()
                        val q = search.value
                        apps
                            .filter { it.matches(q, it.id in selected, only.isChecked, system.isChecked) }
                            .forEach { app ->
                                val title = if (app.visible) app.title else tr("未找到应用")
                                val box = list.toolToggle(title + "\n" + app.id, app.id in selected)
                                box.setOnLongClickListener { copy("FastCat", app.id); true }
                                if (app.visible) {
                                    fun showIcon(icon: android.graphics.drawable.Drawable) {
                                        icon.setBounds(0, 0, dp(32), dp(32))
                                        box.compoundDrawablePadding = dp(10)
                                        box.setCompoundDrawablesRelative(icon, null, null, null)
                                    }
                                    val cached = icons.get(app.id)
                                    if (cached != null) showIcon(cached)
                                    else box.post {
                                        if (box.isAttachedToWindow) iconWorker.execute {
                                                val icon = runCatching { pm.getApplicationIcon(app.id) }.getOrNull()
                                            if (icon != null) Core.main.post {
                                                if (box.isAttachedToWindow && epoch == alertSession) {
                                                    icons.put(app.id, icon)
                                                    showIcon(icon)
                                                }
                                            }
                                        }
                                    }
                                }
                                box.setOnClickListener {
                                    if (!box.isChecked) selected.remove(app.id)
                                    else if (selected.size >= 100) {
                                        box.isChecked = false
                                        notice(tr("最多选择 100 个应用"))
                                    } else {
                                        selected.add(app.id)
                                        if (!active) modes.check(modes.getChildAt(2).id)
                                    }
                                    if (only.isChecked) populate() else updateCount()
                                }
                            }
                        if (list.childCount == 0) list.txt(tr("没有符合条件的应用"))
                    }
                    search.addTextChangedListener(
                        object : TextWatcher {
                            override fun beforeTextChanged(
                                s: CharSequence?,
                                start: Int,
                                count: Int,
                                after: Int,
                            ) {}

                            override fun onTextChanged(
                                s: CharSequence?,
                                start: Int,
                                before: Int,
                                count: Int,
                            ) {}

                            override fun afterTextChanged(s: Editable?) {
                                populate()
                            }
                        }
                    )
                    only.setOnCheckedChangeListener { _, _ -> populate() }
                    system.setOnCheckedChangeListener { _, _ -> populate() }
                    populate()
                }
            }
        }
    }
    editor()
}

private val iconWorker = java.util.concurrent.Executors.newSingleThreadExecutor()
