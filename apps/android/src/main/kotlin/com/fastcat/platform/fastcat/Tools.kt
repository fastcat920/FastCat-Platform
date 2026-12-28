package com.fastcat.platform.fastcat

import android.app.ActivityManager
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
import android.widget.*
import org.json.JSONArray
import org.json.JSONObject

private fun LinearLayout.toolToggle(name: String, on: Boolean) =
    slot(
        Switch(context).apply {
            text = name
            minHeight = context.dp(48)
            setTextColor(context.ink)
            isChecked = on
        }
    )

private fun MainActivity.change(args: JSONObject, next: (JSONObject) -> Unit) {
    work(
        { Core.call("toolChange", args) },
        error = { if (it == "invalid_input") notice(tr("请检查地址或重复规则")) else fail(it) },
        done = next,
    )
}

enum class ProfilePage { TOOLS, DOCUMENTS, PREFERENCES }

// These pages replace the account content. A background status refresh must
// never remove the editor or discard a partially typed address.
fun MainActivity.toolPage(
    title: String,
    parent: () -> Unit = { tools() },
    page: ProfilePage = ProfilePage.TOOLS,
    body: LinearLayout.() -> Unit,
) {
    if (!logged || tab != 3 || mandatory) return
    toolResume = null
    toolBack = parent
    profilePage = page
    host.removeAllViews()
    host.row {
        pad(16, 8)
        slot(action("‹ " + tr("返回")) { if (!busy) parent() }, AUTO)
        slot(label(title, 21, ink, true).apply { gravity = Gravity.CENTER }, 0, AUTO, 1f)
        slot(Space(context), dp(76), 1)
    }
    showPage(body)
}

private fun MainActivity.servicePage(title: String, page: ProfilePage, body: LinearLayout.() -> Unit) =
    toolPage(title, {
        toolBack = null
        toolResume = null
        render()
    }, page, body)

fun MainActivity.documents() {
    call("content") { data ->
        val guides = data.list().filter { it.optString("kind") == "guide" }
        servicePage(tr("文档"), ProfilePage.DOCUMENTS) {
            if (guides.isEmpty()) txt(tr("暂无记录"), 15, hint, 16)
            guides.groupBy { it.optString("category") }.forEach { (name, items) ->
                txt(name.ifBlank { tr("文档") }, 17, top = 16, bold = true)
                items.forEach { item ->
                    panel {
                        txt(item.optString("title"), 17, bold = true)
                        txt(item.optString("body"), 15, top = 8)
                        if (item.optLong("updated") > 0) txt(day(item.optLong("updated")), 14, hint, 8)
                    }
                }
            }
        }
    }
}

fun MainActivity.tools(): Unit =
    call("tools") { data ->
        val themes = listOf(tr("跟随系统"), tr("浅色"), tr("深色"))
        val prefs = getSharedPreferences("interface", Context.MODE_PRIVATE)
        val index = prefs.getInt("theme", 0).coerceIn(0, 2)
        val languages = linkedMapOf("system" to tr("跟随系统"), "zh" to "简体中文", "en" to "English")
        servicePage(tr("工具设置"), ProfilePage.TOOLS) {
            txt(tr("应用"), 17, bold = true)
            panel {
                menu(tr("语言"), languages.getValue(InterfaceLanguage.choice)) {
                    toolPage(tr("语言")) {
                        panel {
                            languages.forEach { (code, name) ->
                                menu(name, if (code == InterfaceLanguage.choice) "✓" else "") {
                                    InterfaceLanguage.select(this@tools, code)
                                    tools()
                                }
                            }
                        }
                    }
                }
                menu(tr("主题"), themes[index]) {
                    toolPage(tr("主题")) {
                        panel {
                            themes.forEachIndexed { i, name ->
                                menu(name, if (i == index) "✓" else "") {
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
                menu(tr("连接保护")) { protection() }
                val auto = toolToggle(tr("启动时自动连接"), data.optBoolean("auto"))
                auto.setOnClickListener {
                    val value = auto.isChecked
                    auto.isChecked = !value
                    change(obj("action" to "auto", "auto" to value)) {
                        auto.isChecked = it.optBoolean("auto")
                    }
                }
            }
            txt(tr("网络"), 17, top = 16, bold = true)
            panel {
                menu(
                    tr("DNS 设置"),
                    if (data.optString("dns").isBlank() || data.optBoolean("dnsDisabled")) tr("自动")
                    else tr("自定义"),
                ) {
                    dnsTools(data)
                }
                menu(tr("应用分流"), appScope().label()) { excludedApps() }
                menu(tr("自定义分流"), data.list("rules").size.toString()) { routing(data) }
                menu(tr("服务状态")) { statusReport() }
                menu(tr("网络连通性")) { networkOptions() }
                menu(tr("流媒体检测")) { mediaOptions() }
            }
            txt(tr("其他"), 17, top = 16, bold = true)
            panel {
                menu(tr("通知偏好"), MobileAlerts.description(context)) { preferences() }
                menu(
                    tr("关于"),
                    if (remote.has("update"))
                        tr("新版 {0}", remote.part("update").optString("version"))
                    else BuildConfig.VERSION_NAME,
                ) {
                    aboutTools()
                }
            }
        }
    }

private fun MainActivity.aboutTools() {
    toolPage(tr("关于")) {
        txt(
            "FastCat " + BuildConfig.VERSION_NAME + " (" + BuildConfig.VERSION_CODE + ")",
            22,
            bold = true,
        )
        panel {
            menu(tr("检查更新")) { checkUpdates(true) }
            val pre = toolToggle(tr("仅在非计费网络预下载更新"), ApkPrefetch.enabled(context))
            pre.setOnCheckedChangeListener { _, on ->
                ApkPrefetch.enable(context, on)
                if (on) checkUpdates(false)
            }
            txt(tr("安装前仍需你确认。"), 14, hint)
            menu(tr("运行日志")) { toolLog() }
        }
        panel {
            listOf(
                    tr("官网") to remote.optJSONArray("sites")?.optString(0),
                    tr("隐私政策") to remote.optString("privacy"),
                    tr("服务条款") to remote.optString("terms"),
                )
                .forEach { (title, url) -> if (!url.isNullOrBlank()) menu(title) { open(url) } }
        }
    }
}

private fun MainActivity.statusReport() = checkServices(null, true)

private fun MainActivity.mediaOptions(): Unit =
    call("mediaList") { v ->
        toolPage(tr("流媒体检测")) {
            txt(tr("仅检测服务可达性，不代表可播放。"))
            val names = v.optJSONArray("services") ?: JSONArray()
            if (names.length() == 0) {
                txt(tr("面板暂未配置检测目标"), 15, hint, 12)
                btn(tr("刷新")) { mediaOptions() }
            } else {
                if(v.list("recent").isNotEmpty()) {
                    panel {
                        txt(tr("上次检测（10 分钟内）"),16,bold=true)
                        v.list("recent").forEach { row ->
                            val status = if(row.optString("detail").isNotEmpty()) tr(row.optString("detail")) else if(row.optString("status")=="ok") tr("正常") else if(row.optInt("http")>0) "HTTP "+row.optString("http") else tr("检测失败")
                            pair(row.optString("service"),status+" "+row.optString("region"))
                        }
                    }
                }
                txt(tr("流媒体与 AI 服务"), 17, top = 16, bold = true)
                val saved = v.optJSONArray("selected") ?: JSONArray()
                val picked = (0 until saved.length()).map { saved.getString(it) }
                val options = (0 until names.length()).map {
                    if (it == 0) txt(tr("流媒体"),16,bold=true)
                    if (it == 10) txt(tr("AI 服务"),16,bold=true)
                    if (it == 16) txt(tr("面板检测项"),16,bold=true)
                    val name = names.getString(it)
                    toolToggle(name, picked.isEmpty() || name in picked)
                }
                btn(tr("全选")) { options.forEach { it.isChecked = true } }
                btn(tr("清空选择")) { options.forEach { it.isChecked = false } }
                btn(tr("开始检测"), true) {
                    val selected = options.filter { it.isChecked }.map { it.text.toString() }
                    if (selected.isNotEmpty()) checkServices(selected) else notice(tr("请选择检测项目"))
                }
            }
        }
    }

private fun MainActivity.networkOptions(domain: String = "www.google.com") {
    toolPage(tr("网络连通性")) {
        val name = field(tr("检测域名"), value=domain)
        txt(tr("本机请求使用系统路由，可能经过 VPN。测速最多使用 4 MiB 流量。"))
        btn(tr("开始检测"),true) {checkServices(null,domain=name.value)}
        btn(tr("下载测速")) {checkServices(null,domain=name.value,speed=true)}
    }
}

private fun MainActivity.linkType(): String {
    val cm=getSystemService(android.net.ConnectivityManager::class.java)
    val cap=cm.getNetworkCapabilities(cm.activeNetwork) ?: return ""
    return when {
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI) -> "Wi-Fi"
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_CELLULAR) -> "Mobile"
        cap.hasTransport(android.net.NetworkCapabilities.TRANSPORT_ETHERNET) -> "Ethernet"
        else -> ""
    }
}

private fun LinearLayout.diagnosticRow(r: JSONObject, media: Boolean) {
    val code = r.optInt("http")
    val status =
        when (r.optString("status")) {
            "ok" -> tr("正常")
            "warning" -> tr("需留意")
            "skipped" -> tr("已跳过")
            "timeout" -> tr("超时")
            "certificate" -> tr("证书错误")
            else -> if (code > 0) "HTTP $code" else tr("无法连接")
        }
    pair(
        if (media) r.optString("service") else tr(r.optString("service")),
        listOfNotNull(
                r.optString("detail").takeIf {it.isNotEmpty()}?.let{tr(it)} ?: status,
                r.optString("value").takeIf {it.isNotEmpty()},
                r.optString("region").takeIf { it.isNotBlank() },
                r.optLong("ms").takeIf { it > 0 }?.let { "$it ms" },
            )
            .joinToString(" · "),
    )
}

private fun MainActivity.checkServices(names: List<String>?, service: Boolean = false, domain:String="", speed:Boolean=false) {
    val media = names != null
    val parent: () -> Unit = { if (media) mediaOptions() else if(service) tools() else networkOptions(domain) }
    if (busy) return
    val stopped = java.util.concurrent.atomic.AtomicBoolean(false)
    toolPage(if (service) tr("服务状态") else if (media) tr("流媒体检测") else tr("网络连通性"), parent) {
        val progress = txt(tr("检测中"))
        val rows = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
        var last = -1
        fun poll() {
            if (stopped.get() || !progress.isAttachedToWindow) return
            val raw = Core.engine?.invoke("toolProgress", "{}")
            if (raw != null && raw.startsWith("{")) {
                val state = JSONObject(raw)
                progress.text = (if (speed) "KiB" else tr("检测中")) + "  " + state.optInt("Done") + "/" + state.optInt("Total")
                if (last != state.optInt("Done")) {
                    last = state.optInt("Done")
                    rows.removeAllViews()
                    state.list("Items").forEach { rows.diagnosticRow(it, media) }
                }
            }
            progress.postDelayed({ poll() }, 250)
        }
        progress.post { poll() }
        btn(tr("停止")) {
            stopped.set(true)
            Core.engine?.invoke("stopTool", "{}")
        }
        addView(rows)
    }
    work(
        {
            if (stopped.get()) obj()
            else
                Core.call(
                    if (service) "toolStatus" else if (media) "mediaCheck" else "lineCheck",
                    if (media) obj("services" to JSONArray(names),"remember" to true) else obj("connected" to connected, "full" to true,"domain" to domain,"speed" to speed,"interface" to linkType()),
                )
        },
        error = {
            parent()
            if (!stopped.get()) fail(it)
        },
    ) { report ->
        if (stopped.get()) {
            parent()
            return@work
        }
        toolPage(if (service) tr("服务状态") else if (media) tr("流媒体检测") else tr("网络连通性"), parent) {
            if (media) pair(tr("出口地区"), report.optString("exitRegion").ifEmpty { "—" })
            if (media) txt(tr("仅检测服务可达性，不代表可播放。"))
            if (report.list("items").isEmpty()) txt(if (media) tr("面板暂未配置检测目标") else tr("尚无可检测的线路"))
            var section = ""
            report.list("items").forEach { r ->
                if (r.optString("section") != section) {
                    section = r.optString("section")
                    if (section.isNotEmpty()) txt(tr(section),16,top=16,bold=true)
                }
                diagnosticRow(r, media)
            }
            txt(report.counts())
            if (features.optBoolean("support") && report.optString("report").isNotBlank()) {
                btn(tr("将报告填入客服对话")) { chatWithReport(report.optString("report")) }
                txt(tr("报告可在输入框中编辑，点击发送后客服才能收到。"), 14, hint)
            }
            btn(tr("复制报告")) { copy("FastCat", report.optString("report")) }
            if (service) {
                when {
                    report.optBoolean("planBlocked") && !remote.optBoolean("hide_store") -> btn(tr("查看套餐")) { tab = 1; render() }
                    report.optBoolean("devicesBlocked") -> btn(tr("设备管理")) { devices() }
                    report.optBoolean("choose") -> btn(tr("选择线路")) { tab = 0; render() }
                    report.optBoolean("repair") -> {
                        val reconnect = report.optString("repairAction") == "connect"
                        txt(if (reconnect) tr("刷新配置并重新连接 VPN，网络会短暂中断。") else tr("仅刷新配置并复检，保留当前连接。"))
                        btn(tr("一键修复并复检")) {
                            refresh {
                                val epoch = alertSession
                                if (!reconnect) {
                                    statusReport()
                                    return@refresh
                                }
                                if (connected) reconnectTools() else toggle()
                                fun recheck(attempt: Int) {
                                    if (epoch != alertSession || !isAttachedToWindow || isDestroyed || !logged) return
                                    if (attempt < 40 && (busy || !connected)) postDelayed({ recheck(attempt+1) }, 500)
                                    else if (!busy) statusReport()
                                }
                                postDelayed({recheck(0)}, 1000)
                            }
                        }
                    }
                }
            }
            btn(tr("重新检测")) { checkServices(names, service,domain,speed) }
        }
    }
}

private fun MainActivity.reconnectTools(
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

private fun MainActivity.dnsTools(data: JSONObject) {
    toolPage(tr("DNS 设置")) {
        val v6 = toolToggle(tr("允许 IPv6 流量"), !data.optBoolean("noIPv6"))
        val aaaa = toolToggle(tr("返回 IPv6 地址"), !data.optBoolean("noAAAA"))
        aaaa.isEnabled = v6.isChecked
        v6.setOnCheckedChangeListener { _, on -> aaaa.isEnabled = on }
        val enabled =
            toolToggle(
                tr("覆盖 DNS"),
                !data.optBoolean("dnsDisabled") && data.optString("dns").isNotBlank(),
            )
        txt(tr("关闭后由落地解析，保留已保存的地址。"), 14, hint)
        val fields = slot(stack())
        fields.txt(
            tr("每组最多 4 个地址，换行或逗号分隔。支持公网 IP、udp://、tcp://、tls://、https:// 和 quic://。"),
            14,
            hint,
            12,
        )
        fun address(title: String, key: String): EditText {
            fields.txt(title, 16, top = 12, bold = true)
            return fields.field(title, value = data.optString(key).replace(",", "\n")).apply {
                setSingleLine(false)
                minLines = 2
                maxLines = 6
            }
        }
        val main = address(tr("主 DNS"), "dns")
        val fallback = address(tr("备用 DNS"), "fallback")
        val seed = address(tr("引导 DNS（仅 IP）"), "bootstrap")
        fields.txt(tr("引导服务器用于解析加密 DNS 的域名。所有自定义查询均经过隧道。"), 14, hint, 8)
        fun setDNS(on: Boolean) {
            listOf(main, fallback, seed).forEach { it.isEnabled = on }
            fields.alpha = if (on) 1f else 0.65f
        }
        setDNS(enabled.isChecked)
        enabled.setOnCheckedChangeListener { _, on -> setDNS(on) }
        fun save(reconnect: Boolean) {
            if (enabled.isChecked && main.value.isBlank()) {
                notice(tr("请填写主 DNS"))
                return
            }
            val args = obj(
                    "action" to "dns",
                    "dns" to main.value,
                    "fallback" to fallback.value,
                    "bootstrap" to seed.value,
                    "dnsDisabled" to !enabled.isChecked,
                    "noIPv6" to !v6.isChecked,
                    "noAAAA" to !aaaa.isChecked,
                )
            call("checkResolvers", args) { result ->
                if (!result.optBoolean("ok")) {
                    val target = when (result.optString("field")) {
                        "bootstrap" -> seed
                        "fallback" -> fallback
                        else -> main
                    }
                    target.requestFocus()
                    target.error = "#" + result.optInt("index") + " " + tr(result.optString("reason"))
                } else change(args) {
                    if (reconnect) reconnectTools() else notice(if (connected) tr("已保存，对新连接生效") else tr("已保存，下次连接时生效"))
                }
            }
        }
        btn(tr("保存"), true) { save(false) }
        if (connected) btn(tr("应用并重连")) { save(true) }
        btn(tr("恢复默认")) {
            main.setText("")
            fallback.setText("")
            seed.setText("")
            enabled.isChecked = false
            v6.isChecked = true
            aaaa.isChecked = true
            notice(tr("保存后生效"))
        }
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
                    slot(action(tr("删除"), danger = true) { move("remove") }, 0, AUTO, 1f)
                }
            }
        }
    }
}

private fun MainActivity.toolLog(op: String = "toolLog") {
    call(op) { result ->
        toolPage(tr("运行日志"), { aboutTools() }) {
            txt(tr("仅保留最近 100 条应用记录供下次启动查看，退出账号后清除。不记录访问地址。"), 14, hint)
            var events = result.list("events")
            val titles =
                mapOf(
                    "speed" to tr("下载测速"),
                    "networkSync" to tr("刷新配置"),
                    "connect" to tr("连接"),
                    "disconnect" to tr("断开"),
                    "select" to tr("选择线路"),
                    "mediaCheck" to tr("流媒体检测"),
                    "lineCheck" to tr("网络连通性"),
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
                toolLog(if (paused) "toolLogResume" else "toolLogPause")
            }
            val errors = toolToggle(tr("仅看失败"), false)
            btn(tr("刷新")) { toolLog() }
            btn(tr("清空日志"), danger = true) { toolLog("toolLogClear") }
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
        txt(tr("如果系统支持，请在最近任务中锁定 FastCat，避免清理时中断连接。"), 14, hint, 8)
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
                    notice(tr("已保存，下次连接时生效"))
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

private fun JSONObject.counts() = listOf(tr("正常") to "passed", tr("需留意") to "warning", tr("失败") to "failed", tr("已跳过") to "skipped").joinToString(" · ") { (label,key) -> "$label "+optInt(key) }
