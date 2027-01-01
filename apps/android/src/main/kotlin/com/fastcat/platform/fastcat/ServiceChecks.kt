package com.fastcat.platform.fastcat

import android.content.Context
import android.content.res.ColorStateList
import android.text.Editable
import android.text.InputType
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.widget.*
import java.util.concurrent.atomic.AtomicBoolean
import org.json.JSONArray
import org.json.JSONObject

internal enum class Diagnostic(val operation: String, val icon: String) {
    STATUS("toolStatus", "health_and_safety_outlined"),
    NETWORK("lineCheck", "network_check_outlined"),
    MEDIA("mediaCheck", "live_tv_outlined");

    val title: String
        get() =
            when (this) {
                STATUS -> tr("服务状态")
                NETWORK -> tr("网络诊断")
                MEDIA -> tr("流媒体与 AI 检测")
            }

    val note: String
        get() =
            when (this) {
                STATUS -> tr("仅检测当前使用的业务接口和网关接口。")
                NETWORK -> tr("本机项目使用系统路由，可能受 VPN 影响；节点项目经当前代理检测。")
                MEDIA -> tr("通过当前节点检测服务可访问性；可访问不代表会员内容已解锁。")
            }
}

internal enum class ProbeTone {
    OK,
    WARN,
    FAIL,
    SKIP;

    val label: String
        get() =
            when (this) {
                OK -> serviceText("正常")
                WARN -> tr("需留意")
                FAIL -> tr("失败")
                SKIP -> tr("已跳过")
            }

    fun color(c: Context) =
        when (this) {
            OK -> c.serviceSuccess
            WARN -> c.serviceWarning
            FAIL -> c.serviceError
            SKIP -> c.hint
        }

    companion object {
        fun forStatus(code: String) =
            when (code) {
                "ok" -> OK
                "warning",
                "restricted",
                "verification",
                "uncertain",
                "originalsOnly" -> WARN
                "skipped" -> SKIP
                else -> FAIL
            }
    }
}

internal fun diagnosticDomain(text: String): Boolean =
    text.length <= 253 &&
        '.' in text &&
        text.any { it in 'a'..'z' || it in 'A'..'Z' } &&
        text.split('.').all { part ->
            part.length in 1..63 &&
                part.first() != '-' &&
                part.last() != '-' &&
                part.all { it in 'a'..'z' || it in 'A'..'Z' || it in '0'..'9' || it == '-' }
        }

private fun JSONArray?.names() =
    if (this == null) emptyList() else List(length()) { optString(it) }.filter { it.isNotBlank() }

internal fun MainActivity.serviceChecks(page: Diagnostic) = CheckPage(this, page).open()

private class CheckPage(private val owner: MainActivity, private val page: Diagnostic) {
    private val media = page == Diagnostic.MEDIA
    private val status = page == Diagnostic.STATUS
    private val session = owner.alertSession
    private var domain = "www.google.com"
    private var services = listOf<String>()
    private var selected = setOf<String>()
    private var custom = false
    private var stopped = false
    private var pending = false
    private var preparing = true
    private var failed = false
    private var repairing = false
    private var version = 0
    private var route = ""
    private var currentNode = ""
    private var operation: AtomicBoolean? = null
    private var report = obj()
    private var partial = obj()
    private lateinit var root: LinearLayout
    private lateinit var copy: View
    private lateinit var phase: TextView
    private lateinit var hint: TextView
    private lateinit var node: TextView
    private lateinit var failure: TextView
    private lateinit var summary: LinearLayout
    private lateinit var results: LinearLayout
    private lateinit var repair: LinearLayout
    private lateinit var start: Button
    private lateinit var date: TextView
    private var selector: RadioGroup? = null
    private var field: EditText? = null

    fun open() =
        with(owner) {
            copy =
                serviceControl("copy", tr("复制报告")) {
                    report
                        .optString("report")
                        .takeIf { it.isNotBlank() }
                        ?.let { owner.copy("FastCat", it) }
                }
            toolPage(page.title, serviceStyle = true, action = copy) {
                root = this
                serviceCard(0) {
                    row {
                        glyph(page.icon, 28)
                        gap(8)
                        slot(
                            stack().apply {
                                txt(if (media) serviceText("流媒体与 AI 服务") else page.title, 16)
                                phase = txt("", 12, context.hint, 4)
                            },
                            0,
                            AUTO,
                            1f,
                        )
                    }
                    if (media) {
                        selector =
                            segmentBar(page.title, listOf(tr("完整"), tr("自定义")), 0) { index ->
                                    resetSelection()
                                    if (index == 1) chooseServices()
                                    else if (custom) saveSelection(false, emptySet())
                                }
                                .also { slot(it, top = 12) }
                    }
                    this@CheckPage.hint = txt(tr("请先连接 VPN，再开始检测。"), 14, context.hint, 12)
                    if (page == Diagnostic.NETWORK) {
                        field =
                            slot(
                                EditText(context).apply {
                                    inputType =
                                        InputType.TYPE_CLASS_TEXT or
                                            InputType.TYPE_TEXT_VARIATION_URI or
                                            InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
                                    setSingleLine(true)
                                    setText(domain)
                                    contentDescription = tr("检测域名")
                                    hint = tr("检测域名")
                                    minHeight = dp(44)
                                    setTextColor(ink)
                                    textSize = 16f
                                    background = box(android.graphics.Color.TRANSPARENT, 14, line)
                                    pad(10, 6)
                                    addTextChangedListener(
                                        object : TextWatcher {
                                            override fun beforeTextChanged(
                                                s: CharSequence?,
                                                start: Int,
                                                count: Int,
                                                after: Int,
                                            ) = Unit

                                            override fun onTextChanged(
                                                s: CharSequence?,
                                                start: Int,
                                                before: Int,
                                                count: Int,
                                            ) = Unit

                                            override fun afterTextChanged(s: Editable?) {
                                                domain = s.toString()
                                                clear()
                                                render()
                                            }
                                        }
                                    )
                                },
                                top = 12,
                            )
                    }
                    failure = txt(tr("请输入有效域名，不包含协议或路径。"), 12, serviceError, 6)
                    node = txt("", 14, top = 12)
                    txt(page.note, 12, context.hint, 12)
                    summary = slot(stack())
                    start =
                        btn(serviceText("开始检测"), true) {
                            if (pending) stop()
                            else if (media && services.isEmpty()) prepare() else runCheck()
                        }
                    repair = slot(stack())
                    if (page == Diagnostic.NETWORK)
                        txt(tr("诊断会通过当前节点进行下载测速，最多持续 10 秒，可能消耗最多 100 MB 流量。"), 12, context.hint, 12)
                    date = txt("", 12, context.hint, 12)
                }
                results = slot(stack())
                val observer: () -> Unit = {
                    if (isHere() && !repairing && route != routeKey() && !(pending && status))
                        prepare()
                }
                checkRouteChanged = observer
                addOnAttachStateChangeListener(
                    object : View.OnAttachStateChangeListener {
                        override fun onViewAttachedToWindow(v: View) = Unit

                        override fun onViewDetachedFromWindow(v: View) {
                            if (checkRouteChanged === observer) checkRouteChanged = null
                            cancel()
                        }
                    }
                )
                render()
                post { if (isHere()) prepare() }
            }
        }

    private fun isHere() =
        root.isAttachedToWindow &&
            owner.host === screenHost() &&
            session == owner.alertSession &&
            owner.logged &&
            !owner.mandatory &&
            !owner.isFinishing &&
            !owner.isDestroyed

    private fun screenHost(): View? {
        var ancestor = root.parent
        while (ancestor != null) {
            if (ancestor === owner.host) return owner.host
            ancestor = ancestor.parent
        }
        return null
    }

    private fun actual() = if (owner.connected) owner.state.optString("line") else ""

    private fun routeKey() =
        listOf(
                owner.connected,
                actual(),
                owner.selected,
                owner.group,
                owner.snapshot.part("network").optString("version"),
            )
            .joinToString("|")

    private fun arguments() =
        obj("connected" to owner.connected, "actual" to actual(), "page" to page.operation).apply {
            if (page == Diagnostic.NETWORK) put("domain", domain)
        }

    private fun clear() {
        report = obj()
        partial = obj()
        stopped = false
        failed = false
        currentNode = ""
    }

    private fun setOptions(data: JSONObject) {
        services = data.optJSONArray("services").names()
        selected = data.optJSONArray("selected").names().intersect(services.toSet())
        custom = data.optBoolean("custom") && selected.isNotEmpty()
        if (selected.isEmpty()) selected = services.toSet()
        resetSelection()
    }

    private fun resetSelection() {
        selector?.let { it.check(it.getChildAt(if (custom) 1 else 0).id) }
    }

    private fun prepare() {
        cancel()
        clear()
        route = routeKey()
        val request = arguments()
        val ticket = version
        pending = false
        preparing = true
        render()
        MenuReads.load(
            root,
            owner.state.optString("unreadScope"),
            if (media) "mediaList" else "diagnosticHistory",
            request,
        ) { result, _, revoked ->
            if (!isHere() || ticket != version) return@load
            if (revoked) {
                owner.closeAccount()
                return@load
            }
            preparing = false
            result.fold(
                { data ->
                    if (media) setOptions(data)
                    if (request.optString("domain") == arguments().optString("domain")) {
                        report = if (media) data.part("snapshot") else data
                        if (report.list().isNotEmpty() && owner.connected)
                            currentNode = owner.state.optString("name")
                    }
                },
                { failed = true },
            )
            render()
        }
    }

    private fun saveSelection(enabled: Boolean, draft: Set<String>) {
        if (preparing || pending || !isHere() || owner.busy || enabled && draft.isEmpty()) return
        preparing = true
        val ticket = version
        render()
        val args =
            obj("custom" to enabled, "services" to JSONArray(services.filter { it in draft }))
        owner.work(
            { Core.call("mediaChoice", args) },
            error = { error ->
                if (isHere() && ticket == version) {
                    preparing = false
                    render()
                    owner.fail(error)
                }
            },
        ) { data ->
            if (isHere() && ticket == version) {
                preparing = false
                setOptions(data)
                clear()
                render()
            }
        }
    }

    private fun chooseServices() =
        with(owner) {
            if (preparing || pending || services.isEmpty()) return@with
            val draft = this@CheckPage.selected.toMutableSet()
            val save =
                label(serviceText("确定"), 16, serviceInk, true).apply {
                    gravity = Gravity.CENTER
                    minimumWidth = dp(44)
                }
            memberPage(tr("选择检测项目"), action = save, serviceStyle = true) { dialog ->
                save.serviceTap(14) {
                    if (draft.isNotEmpty() && !busy) {
                        dialog.dismiss()
                        saveSelection(true, draft)
                    }
                }
                serviceScroll {
                    val all =
                        CheckBox(context).apply {
                            text = tr("全选")
                            minHeight = dp(44)
                            setTextColor(ink)
                            textSize = 16f
                            buttonTintList = ColorStateList.valueOf(serviceInk)
                        }
                    serviceCard(0, 10) { slot(all) }
                    val options = mutableMapOf<String, CheckBox>()
                    fun update() {
                        all.isChecked = draft.size == services.size
                        options.forEach { (name, control) -> control.isChecked = name in draft }
                        save.isEnabled = draft.isNotEmpty()
                        save.alpha = if (save.isEnabled) 1f else .45f
                    }
                    all.setOnClickListener {
                        if (all.isChecked) draft.addAll(services) else draft.clear()
                        update()
                    }
                    listOf(
                            tr("流媒体") to services.take(10),
                            tr("AI 服务") to services.drop(10).take(6),
                            tr("面板检测项") to services.drop(16),
                        )
                        .forEach { (section, names) ->
                            if (names.isEmpty()) return@forEach
                            serviceSection(section)
                            serviceCard(10, 10) {
                                for (name in names) {
                                    options[name] =
                                        slot(
                                            CheckBox(context).apply {
                                                text = name
                                                textSize = 16f
                                                minHeight = dp(44)
                                                setTextColor(ink)
                                                buttonTintList = ColorStateList.valueOf(serviceInk)
                                                setOnClickListener {
                                                    if (isChecked) draft.add(name)
                                                    else draft.remove(name)
                                                    update()
                                                }
                                            }
                                        )
                                }
                            }
                        }
                    update()
                }
            }
            Unit
        }

    private fun cancel() {
        version++
        if (operation?.getAndSet(true) == false) Core.engine?.invoke("stopTool", "{}")
        operation = null
    }

    private fun stop() {
        cancel()
        pending = false
        stopped = true
        report = obj("items" to (partial.optJSONArray("Items") ?: JSONArray()))
        render()
    }

    private fun runCheck() {
        if (!isHere() || preparing || pending || repairing || !status && !owner.connected) return
        if (page == Diagnostic.NETWORK && !diagnosticDomain(domain)) return
        clear()
        val ticket = ++version
        pending = true
        route = routeKey()
        if (owner.connected) currentNode = owner.state.optString("name")
        val args =
            arguments().apply {
                if (media) put("services", JSONArray(services.filter { !custom || it in selected }))
                if (page == Diagnostic.NETWORK)
                    put("full", true)
                        .put("interface", owner.linkType())
                        .put("includeDownload", true)
                if (status) put("recovering", owner.state.optBoolean("recovering"))
            }
        render()
        val cancelled = AtomicBoolean(false)
        operation = cancelled
        val engine = Core.engine
        // Diagnostics use the normal SDK worker, but Back and Stop remain
        // available. A dismissed page cannot apply the next run's results.
        Core.worker.execute {
            if (cancelled.get() || engine !== Core.engine) return@execute
            val result = runCatching { Core.call(page.operation, args) }
            Core.main.post {
                if (owner.alertSession != session || engine !== Core.engine) return@post
                val code = (result.exceptionOrNull() as? Failure)?.code
                if (code == "unauthorized") {
                    if (!owner.isDestroyed) owner.fail(code)
                    return@post
                }
                if (ticket != version || !isHere()) return@post
                operation = null
                pending = false
                if (route != routeKey()) {
                    prepare()
                    return@post
                }
                report = result.getOrNull() ?: obj()
                failed = result.isFailure
                render()
            }
        }
        var last = ""
        fun poll() {
            if (!isHere() || ticket != version || !pending) return
            val raw = engine?.invoke("toolProgress", "{}")
            if (!raw.isNullOrBlank() && raw.startsWith("{") && raw != last) {
                last = raw
                partial = JSONObject(raw)
                render()
            }
            root.postDelayed({ poll() }, 200)
        }
        root.postDelayed({ poll() }, 180)
    }

    private fun repairService() =
        with(owner) {
            if (busy || repairing || !isHere()) return@with
            val reconnect = report.optString("repairAction") == "connect"
            fun runRepair() {
                if (busy || !isHere()) return
                val ticket = version
                repairing = true
                render()
                var waiting = true
                fun recheck(step: Int) {
                    if (!isHere() || ticket != version || !repairing) return
                    if (step < 60 && (busy || waiting || reconnect && !connected)) {
                        root.postDelayed({ recheck(step + 1) }, 500)
                    } else {
                        repairing = false
                        if (busy || waiting) {
                            failed = true
                            render()
                        } else runCheck()
                    }
                }
                refresh {
                    if (!isHere() || ticket != version) return@refresh
                    waiting = false
                    if (reconnect) {
                        if (connected) reconnectTools() else toggle()
                    }
                }
                root.postDelayed({ recheck(0) }, 900)
            }
            if (reconnect)
                confirm(tr("一键修复"), tr("修复将重新建立 VPN 连接，网络可能短暂中断。"), tr("继续")) { runRepair() }
            else runRepair()
        }

    private fun render() {
        val rows = if (pending) partial.list("Items") else report.list()
        val invalid = page == Diagnostic.NETWORK && !diagnosticDomain(domain)
        phase.text =
            when {
                pending -> serviceText("正在检测")
                stopped -> serviceText("检测已停止")
                failed -> tr("检测失败")
                preparing && media -> tr("正在加载…")
                rows.isEmpty() -> serviceText("尚未检测")
                else -> tr("最近一次结果")
            }
        selector?.let { bar ->
            for (i in 0 until bar.childCount) bar.getChildAt(i).isEnabled =
                !pending && !preparing && services.isNotEmpty()
        }
        field?.isEnabled = !pending
        failure.visibility = if (invalid) View.VISIBLE else View.GONE
        hint.visibility = if (!status && !owner.connected) View.VISIBLE else View.GONE
        copy.isEnabled = !pending && !repairing && report.optString("report").isNotBlank()
        copy.alpha = if (copy.isEnabled) 1f else .35f
        node.visibility = if (currentNode.isNotEmpty()) View.VISIBLE else View.GONE
        node.text = tr("当前节点：{0}", currentNode)
        start.text =
            when {
                pending -> tr("停止检测")
                rows.isEmpty() && !stopped -> serviceText("开始检测")
                else -> serviceText("重新检测")
            }
        start.isEnabled =
            !repairing && !preparing && (pending || status || owner.connected && !invalid)
        val at = report.optLong("checkedAt")
        date.visibility = if (at > 0) View.VISIBLE else View.GONE
        date.text = tr("检测时间：{0}", serviceDate(at))
        summary.removeAllViews()
        if (rows.isNotEmpty() || pending)
            summary.checkStats(
                rows,
                maxOf(rows.size, if (pending || stopped) partial.optInt("Total") else 0),
            )
        repair.removeAllViews()
        if (status && !pending) {
            if (repairing || report.optBoolean("repair")) {
                repair
                    .btn(if (repairing) tr("正在修复…") else tr("一键修复"), true) { repairService() }
                    .isEnabled = !repairing && !owner.connecting
            }
            if (report.optBoolean("planBlocked") && !owner.remote.optBoolean("hide_store"))
                repair.btn(tr("查看套餐")) {
                    owner.tab = 1
                    owner.render()
                }
            if (report.optBoolean("devicesBlocked")) repair.btn(tr("设备管理")) { owner.devices() }
            if (report.optBoolean("choose")) repair.btn(tr("选择线路")) { owner.chooseLine() }
        }
        results.removeAllViews()
        var section: String? = null
        var group: LinearLayout? = null
        for (item in rows) {
            val next = item.optString("section")
            if (next != section) {
                section = next
                results.serviceSection(if (next.isEmpty()) tr("检测结果") else tr(next))
                group = results.serviceCard(10) {}
            }
            group?.checkItem(item, media)
        }
    }
}

private fun LinearLayout.checkStats(rows: List<JSONObject>, total: Int) {
    slot(
        ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = maxOf(total, 1)
            progress = rows.size
            progressTintList = ColorStateList.valueOf(context.serviceInk)
            contentDescription = serviceText("检测进度")
        },
        top = 12,
    )
    txt(rows.size.toString() + " / " + total, 12, top = 6)
    val tones = rows.map { ProbeTone.forStatus(it.optString("status")) }
    row(12) {
        for (tone in listOf(ProbeTone.OK, ProbeTone.WARN, ProbeTone.FAIL)) {
            val color = tone.color(context)
            if (childCount > 0) gap(12)
            slot(
                context.stack().apply {
                    background = context.box(color and 0xFFFFFF or 0x14000000, 10)
                    pad(8)
                    txt(
                        tones.count { it == tone }.toString(),
                        18,
                        color,
                        bold = true,
                        center = true,
                    )
                    txt(tone.label, 12, top = 4, center = true)
                },
                0,
                AUTO,
                1f,
            )
        }
    }
}

private fun LinearLayout.checkItem(item: JSONObject, media: Boolean) {
    val code = item.optString("status")
    val tone = ProbeTone.forStatus(code)
    val download = item.optString("stage") == "download"
    val status =
        when {
            code == "ok" && download -> item.optString("value")
            code == "timeout" -> serviceText("超时")
            code == "certificate" -> tr("证书错误")
            else -> tone.label
        }
    val title = item.optString("service")
    val note = tr(item.optString("detail"))
    val detail =
        buildList {
                add(item.optString("region"))
                if (note != status) add(note)
                if (!download) {
                    add(item.optString("value"))
                    if (item.optLong("ms") > 0) add(item.optLong("ms").toString() + " ms")
                }
                if (note.isEmpty() && item.optInt("http") > 0 && tone != ProbeTone.OK)
                    add("HTTP " + item.optInt("http"))
            }
            .filter { it.isNotBlank() }
            .joinToString(" · ")
    if (childCount > 0) slot(View(context).apply { setBackgroundColor(context.line) }, FILL, 1)
    row {
        gravity = Gravity.TOP
        pad(0, 9)
        if (media) {
            glyph(
                if (item.optString("section") == "AI 服务") "layers_outlined" else "live_tv_outlined",
                22,
            )
            gap(12)
        }
        slot(
            context.stack().apply {
                txt(if (media) title else tr(title), 16)
                if (detail.isNotEmpty()) txt(detail, 12, context.hint, 6).setTextIsSelectable(true)
            },
            0,
            AUTO,
            1f,
        )
        gap(12)
        val mark =
            when (tone) {
                ProbeTone.OK -> "✓"
                ProbeTone.WARN -> "⚠"
                ProbeTone.FAIL -> "⊗"
                ProbeTone.SKIP -> "⊖"
            }
        slot(
            context.label("$mark  $status", 12, tone.color(context)).apply {
                maxWidth = context.dp(if (item.optString("region").isEmpty()) 132 else 120)
                gravity = Gravity.END
                contentDescription = status
            },
            AUTO,
        )
    }
}
