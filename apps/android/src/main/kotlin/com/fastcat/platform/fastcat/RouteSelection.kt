package com.fastcat.platform.fastcat

import android.content.res.ColorStateList
import android.graphics.Rect
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.widget.*
import android.text.Editable
import android.text.TextWatcher
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import org.json.JSONArray
import org.json.JSONObject

private fun JSONObject.groupLabel() = optString("name").ifBlank { tr("线路分组") }

private fun MainActivity.choiceName(): String {
    val savedName = state.optString("preferred_name")
    if (group.isNotEmpty()) {
        val label = network.list("groups").firstOrNull { it.optString("id") == group }?.groupLabel()
        val name = label ?: savedName.takeUnless { it.isBlank() || it == group }
        return listOfNotNull(tr(FCBrand.group), name).joinToString(" · ")
    }
    if (selected.isEmpty()) return tr(FCBrand.auto)
    val label = network.list("lines").firstOrNull { it.optString("id") == selected }
        ?.optString("name")?.takeIf { it.isNotBlank() } ?: savedName.takeUnless { it == selected }.orEmpty()
    return listOf(tr(FCBrand.fixed), label).filter(String::isNotEmpty).joinToString(" · ")
}

private fun MainActivity.hasActiveRoute() =
    connectionDisplay(connected, switching, state.optBoolean("recovering")) == ConnectionDisplay.Connected

private fun MainActivity.groupProblem(): String =
    if (network.list("groups").any { it.optString("id") == group && it.optBoolean("manual_only") })
        tr("选中的分组已关闭自动优选，请手动选择节点。")
    else tr("该分组暂无可用线路")

fun MainActivity.routeCard(body: LinearLayout) {
    body.panel(top = 0) {
        background = box(card, 24)
        val current = state.optString("name").takeIf { hasActiveRoute() && it.isNotBlank() }
        pad(16, 4)
        row {
            minimumHeight = dp(FCLayout.node - 8)
            background = RippleDrawable(ColorStateList.valueOf(0x164566AE), null, context.box(android.graphics.Color.WHITE, 18))
            slot(android.widget.ImageView(context).apply {
                background = context.box(context.tint, 18)
                setImageResource(R.drawable.ic_globe)
                setColorFilter(context.accent)
                scaleType = android.widget.ImageView.ScaleType.CENTER
            }, dp(36), dp(36))
            slot(android.widget.Space(context), dp(12), 1)
            slot(stack().apply {
                txt(tr("节点选择"), 12, hint)
                val value = current ?: if (overviewState == OverviewState.Ready && network.list("lines").isEmpty())
                    tr("暂无可用节点") else choiceName()
                txt(value, 15, accent, 1, bold = true)
            }, 0, AUTO, 1f)
            val id = if (hasActiveRoute()) state.optString("line") else selected
            if (id.isNotEmpty() && homeSampleVersion == network.optString("version")) {
                homeSamples.optJSONObject(id)?.let { result ->
                    val delay = result.optInt("ms").takeIf { result.optString("status") == "ok" && it > 0 }
                    val text = if (delay != null) delayText(delay) else if (result.optString("status") == "timeout")
                        tr("超时") else tr("无法连接")
                    slot(label(text, 12, delayColor(delay), true).apply {
                        pad(7, 5)
                        maxWidth = context.dp(96)
                        background = context.box(context.surface, 20)
                        if (delay != null) contentDescription = tr("延迟 {0} 毫秒", delay)
                    }, AUTO)
                }
            }
            slot(label("  ›", 22, hint), AUTO)
            isFocusable = true
            isEnabled = !connecting && overviewState == OverviewState.Ready
            setOnClickListener { chooseLine() }
        }
        // Saved preferences do not imply an empty or unavailable directory.
        if (overviewState != OverviewState.Ready) return@panel
        val unavailable = network.optString("unavailable")
        when {
            unavailable.isNotEmpty() -> {
                txt(failText(unavailable), 14, hint, 10)
                if (unavailable == "no_authorized_line") {
                    btn(tr("刷新账户")) { refresh() }
                    if (features.optBoolean("support")) btn(tr("在线客服")) { chat() }
                }
            }
            group.isEmpty() && selected.isEmpty() && network.optBoolean("manual_only") ->
                txt(failText("manual_only"), 14, hint, 10)
            group.isNotEmpty() && network.list("sections").none {
                it.optString("id") == group && it.ids("lines").isNotEmpty()
            } -> {
                txt(groupProblem(), 14, hint, 10)
                if (!connected && !network.optBoolean("manual_only")) btn(tr(FCBrand.auto)) { chooseRoute("", "", connect = true) }
            }
            selected.isNotEmpty() && network.list("lines").none { it.optString("id") == selected } ->
                txt(tr("线路暂时不可用，请稍后刷新。"), 14, hint, 10)
        }
    }
}

fun MainActivity.routeError(code: String) {
    if (connected) {
        notice(tr("切换未完成，仍连接至") + state.optString("name"))
        return
    }
    if (group.isEmpty() || code in setOf("unauthorized", "no_access", "no_authorized_line",
            "no_plan", "expired", "quota_exhausted", "device_limit", "permission_denied",
            "configuration", "config_expired", "update_required", "temporarily_unavailable")) {
        fail(code)
        return
    }
    sheet(choiceName() + " · " + tr("连接失败")) {
        txt(if (code == "group_empty") groupProblem() else failText(code), 15, hint, 8)
        if (code != "group_unreachable") txt(tr("未切换到其他地区。"), 14, hint, 6)
        btn(tr("重试当前分组"), true) {
            modal?.dismiss()
            toggle()
        }
        if (!network.optBoolean("manual_only")) btn(tr(FCBrand.auto)) { chooseRoute("", "", connect = true) }
        else btn(tr("选择线路")) { chooseLine() }
    }
}

// The engine validates the fresh grants before replacing a live transport.
// A failed replacement may already have stopped it. Read the saved choice
// and actual connection together, never infer either from the tapped row.
private fun MainActivity.chooseRoute(line: String, groupID: String, connect: Boolean = false) {
    if (busy) return
    modal?.dismiss()
    if (selected == line && group == groupID && !connect) return
    val wasConnected = connected
    if (wasConnected) {
        switching = true
        render()
    }
    work({
        try {
            Core.call("select", obj("line" to line, "group" to groupID))
        } catch (e: Failure) {
            Core.call("status").put("failure", e.code)
        }
    }, error = {
        switching = false
        render()
        fail(it)
    }) { next ->
        switching = false
        applyStatus(next)
        render()
        when {
            next.has("failure") -> routeError(next.getString("failure"))
            connect && !connected -> toggle()
            else -> refresh()
        }
    }
}

private fun MainActivity.delayText(ms: Int) = if (features.optString("latency") == "icon") "⚡" else "$ms ms"

private fun MainActivity.delayColor(ms: Int?) = when {
    ms == null -> bad
    ms >= 500 -> tone("#964701", "#FFB65F")
    else -> tone("#076B3B", "#57D7A0")
}

// Results are keyed by logical line, never by display order or by entrance.
// Update only the trailing labels so scrolling and input focus stay intact.
private class LineLatency(private val owner: MainActivity) {
    private val labels = mutableMapOf<TextView, List<String>>()
    private var generation = 0
    private var run = 0
    private var snapshot = obj()
    private var measuring = false
    val refresh = owner.roundAction(tr("重新检测"), R.drawable.ic_refresh, floating = true) { if (!measuring) start(true) }
    private val progress = ProgressBar(owner, null, android.R.attr.progressBarStyleSmall).apply {
        visibility = View.GONE
        contentDescription = tr("检测中")
    }
    val control = FrameLayout(owner).apply {
        addView(refresh, FrameLayout.LayoutParams(FILL, FILL))
        addView(progress, FrameLayout.LayoutParams(owner.dp(24), owner.dp(24), Gravity.CENTER))
    }

    fun clearLabels() = labels.clear()

    fun begin(enabled: Boolean) {
        generation++
        cancel(run)
        run = 0
        if (enabled) start(false) else {
            show(obj(), false)
            refresh.isEnabled = false
        }
    }

    fun retest(ids: List<String>) {
        if (!measuring && ids.isNotEmpty()) start(true, ids)
    }

    fun attach(parent: LinearLayout, ids: List<String>) {
        if (ids.isEmpty()) return
        val label = parent.slot(owner.label("", 14, owner.hint, true).apply {
            setPaddingRelative(owner.dp(4), 0, 0, 0)
            minHeight = owner.dp(FCLayout.touch)
            gravity = Gravity.END or Gravity.CENTER_VERTICAL
            setOnClickListener { retest(ids) }
            fontFeatureSettings = "tnum"
            val width = (kotlin.math.ceil(paint.measureText("5000 ms")).toInt() + paddingStart)
                .coerceIn(owner.dp(58), owner.dp(84))
            minWidth = width
            maxWidth = width + owner.dp(6)
        }, AUTO)
        labels[label] = ids
        update(label, ids)
    }

    private fun update(label: TextView, ids: List<String>) {
        val results = ids.mapNotNull(snapshot::optJSONObject)
        val millis = results.filter { it.optString("status") == "ok" }
            .map { it.optInt("ms") }.filter { it > 0 }.minOrNull()
        val value = when {
            millis != null -> owner.delayText(millis)
            results.size < ids.size -> if (measuring) "…" else tr("检测失败")
            results.any { it.optString("status") == "timeout" } -> tr("超时")
            else -> tr("无法连接")
        }
        if (label.text != value) label.text = value
        val description = if (millis != null) tr("延迟 {0} 毫秒", millis)
            else if (value == "…") tr("检测中") else value
        // Own the hit area even while measuring, so a second tap never
        // propagates to the parent row and switches the active route.
        label.setTextColor(if (value == "…") owner.hint else owner.delayColor(millis))
        label.isEnabled = !measuring
        label.contentDescription = description + " · " + tr("重新检测")
    }

    private fun show(results: JSONObject, running: Boolean) {
        snapshot = results
        measuring = running
        refresh.visibility = if (running) View.INVISIBLE else View.VISIBLE
        progress.visibility = if (running) View.VISIBLE else View.GONE
        refresh.isEnabled = !running
        if (!running || results.length() > 0) {
            owner.homeSampleVersion = owner.network.optString("version")
            owner.homeSamples = results
        }
        labels.forEach { (label, ids) -> update(label, ids) }
    }

    private fun cancel(id: Int) {
        if (id != 0) Core.worker.execute { runCatching { Core.call("latencyCancel", obj("run" to id)) } }
    }

    fun close() {
        generation++
        labels.clear()
        cancel(run)
        run = 0
    }

    private fun start(force: Boolean, targets: List<String> = emptyList()) {
        val issued = ++generation
        val version = owner.network.optString("version")
        val retained = obj()
        if (targets.isNotEmpty()) {
            val checking = targets.toSet()
            snapshot.keys().forEach { id ->
                if (id !in checking) retained.put(id, snapshot.optJSONObject(id))
            }
        }
        show(retained, true)

        // Only local progress reads use the serial worker after startup. The
        // handshakes run in the core and do not put the activity into busy mode.
        fun request(op: String, args: JSONObject) {
            if (issued != generation) return
            Core.worker.execute {
                val reply = runCatching { Core.call(op, args) }
                Core.main.post {
                    val data = reply.getOrNull()
                    val id = data?.optInt("run") ?: 0
                    if (issued != generation || owner.isDestroyed || owner.isFinishing ||
                        !owner.logged || owner.network.optString("version") != version) {
                        cancel(id)
                        return@post
                    }
                    if (data == null) {
                        show(retained, false)
                        if ((reply.exceptionOrNull() as? Failure)?.code == "unauthorized")
                            owner.fail("unauthorized")
                        return@post
                    }
                    if (data.has("network")) {
                        // Rebind the new list to this run without cancelling its handshakes.
                        run = 0
                        owner.applyLines(data.part("network"))
                        return@post
                    }
                    val running = data.optBoolean("running")
                    run = if (running) id else 0
                    val results = data.part("lines")
                    retained.keys().forEach { key ->
                        if (!results.has(key)) results.put(key, retained.optJSONObject(key))
                    }
                    show(results, running)
                    if (running) Core.main.postDelayed({
                        request("latencyState", obj("run" to id))
                    }, 250L)
                }
            }
        }
        val args = obj("version" to version, "force" to force)
        if (targets.isNotEmpty()) args.put("targets", JSONArray(targets.distinct()))
        request("latencyStart", args)
    }
}

// Each logical node is listed once. Secondary memberships only affect
// automatic candidates, never the rows for an individual server.
private fun JSONObject.ids(key: String): List<String> =
    optJSONArray(key)?.let { a -> List(a.length()) { a.getString(it) } }.orEmpty()


private class RouteDirectory(private val owner: MainActivity) {
    private val latency = LineLatency(owner)
    private val expanded = mutableMapOf<String, Boolean>()
    private val searchExpanded = mutableMapOf<String, Boolean>()
    private val body = owner.stack().apply { gravity = Gravity.TOP; pad(16, 8) }
    private val scroll = ScrollView(owner).apply { memberEdges(); addView(body) }
    private var located = false
    private var query = ""
    private val countries by lazy {
        val rules = owner.assets.open("RouteCountries.json").bufferedReader().use { JSONArray(it.readText()) }
        List(rules.length()) {
            val rule = rules.getJSONObject(it)
            RouteCountry(rule.getString("flag"), rule.ids("phrases"), rule.ids("codes"))
        }
    }

    fun open() {
        owner.memberPage(tr("选择线路"), action = latency.control, onDismiss = {
            latency.close()
            if (owner.logged && !owner.isDestroyed && !owner.isFinishing && owner.modal == null && !owner.busy)
                owner.render()
        }) {
            val search = EditText(context).apply {
                hint = tr("搜索")
                setTextColor(context.ink)
                setHintTextColor(context.hint)
                textSize = 16f
                isSingleLine = true
                background = null
                pad(0, 8)
                imeOptions = EditorInfo.IME_ACTION_SEARCH
                setOnEditorActionListener { _, _, _ ->
                    context.getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(windowToken, 0)
                    clearFocus()
                    true
                }
            }
            val clear = ImageButton(context).apply {
                contentDescription = tr("清除搜索")
                visibility = View.GONE
                background = null
                setImageResource(R.drawable.ic_close)
                setColorFilter(context.hint)
                pad(16)
                scaleType = ImageView.ScaleType.FIT_CENTER
                setOnClickListener { search.text.clear() }
            }
            slot(context.stack().apply {
                pad(16, 4)
                row {
                    minimumHeight = context.dp(FCLayout.touch)
                    background = context.box(context.card, 26)
                    setPaddingRelative(context.dp(14), 0, context.dp(6), 0)
                    slot(ImageView(context).apply {
                        setImageResource(R.drawable.ic_search)
                        setColorFilter(context.hint)
                    }, context.dp(20), context.dp(20))
                    slot(Space(context), context.dp(8), 1)
                    slot(search, 0, AUTO, 1f)
                    slot(clear, context.dp(48), context.dp(48))
                }
            })
            slot(scroll, FILL, 0, 1f)
            search.addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) {
                    clear.visibility = if (s.isNullOrEmpty()) View.GONE else View.VISIBLE
                    val next = s.toString().trim()
                    if (query == next) return
                    query = next
                    searchExpanded.clear()
                    scroll.scrollTo(0, 0)
                    draw()
                }
            })
        }
        owner.rebuildLines = ::populate
        populate()
    }

    // Reveal a fixed selection just once, never after a search or a retest.
    private fun reveal(view: View) {
        if (located || query.isNotEmpty()) return
        view.post {
            if (located || !view.isShown || view.height <= 0 || query.isNotEmpty()) return@post
            located = true
            view.requestRectangleOnScreen(Rect(0, 0, view.width, view.height), true)
        }
    }

    private fun populate() {
        draw()
        latency.begin(owner.network.list("lines").isNotEmpty())
    }

    // The group disclosure button owns the last hit target. Standalone rows
    // leave the same space so the delay column stays put during a search.
    private var delayInset = 14

    private fun routeName(text: String, selected: Boolean) = owner.label(text, 16, owner.ink).apply {
        if (selected) setTypeface(android.graphics.Typeface.DEFAULT_BOLD)
    }

    private fun draw() {
        latency.clearLabels()
        body.removeAllViews()
        val network = owner.network
        val lines = network.list("lines")
        val byID = lines.associateBy { it.getString("id") }
        val sections = network.list("sections")
        delayInset = if (sections.any { it.optString("id").isNotEmpty() }) FCLayout.touch else 14
        body.txt(tr("选择方式") + " · " + owner.choiceName(), 14, owner.ink, 5, true)
        val actual = owner.state.optString("name")
        if (owner.hasActiveRoute() && actual.isNotBlank())
            body.txt(tr("实际连接") + " · " + actual, 14, owner.good, 4)
        if (lines.isEmpty()) {
            body.txt(failText(network.optString("unavailable").ifBlank { "no_line" }), 14, owner.hint, 20)
            body.btn(tr("刷新账户")) { owner.refresh() }
            return
        }
        if (query.isEmpty()) {
            if (network.optBoolean("manual_only")) {
                if (owner.group.isEmpty()) body.txt(failText("manual_only"), 14, owner.hint, 12)
            } else {
                val excluded = sections.filter { it.optBoolean("manual_only") }
                    .flatMap { it.ids("primary") }.toSet()
                val current = if (owner.hasActiveRoute()) owner.state.optString("line") else owner.selected
                val candidates = autoTargets(byID.keys.toList(), excluded, current)
                card {
                    row {
                        setPaddingRelative(context.dp(14), context.dp(4), context.dp(delayInset), context.dp(4))
                        minimumHeight = context.dp(FCLayout.menu)
                        val selected = owner.selected.isEmpty() && owner.group.isEmpty()
                        choiceIndicator(selected)
                        symbol(R.drawable.ic_bolt)
                        slot(routeName(tr(FCBrand.auto), selected), 0, AUTO, 1f)
                        latency.attach(this, candidates)
                        select { owner.chooseRoute("", "") }
                    }
                }
            }
            if (owner.group.isNotEmpty() && sections.none {
                it.optString("id") == owner.group && it.ids("lines").isNotEmpty()
            }) body.txt(owner.groupProblem(), 14, owner.hint, 10)
        }
        var matched = false
        fun matches(line: JSONObject) = line.optString("name").contains(query, ignoreCase = true)
        val listed = mutableSetOf<String>()
        for (section in sections) {
            if (section.optString("id").isEmpty()) continue
            val primary = section.ids("primary").filter(listed::add).mapNotNull(byID::get)
            val groupMatch = section.groupLabel().contains(query, ignoreCase = true)
            val visible = if (groupMatch) primary else primary.filter(::matches)
            if (!groupMatch && visible.isEmpty()) continue
            matched = true
            section(section, visible)
        }
        val other = lines.filter { it.optString("id") !in listed && matches(it) }
        if (other.isNotEmpty()) {
            matched = true
            card {
                if (sections.any { it.optString("id").isNotEmpty() }) {
                    txt(tr("其他节点"), 16, context.ink, bold = true).pad(14, 12)
                }
                other.forEach { node(this, it) }
            }
        }
        if (!matched) body.txt(tr("没有匹配的内容"), 15, owner.hint, 28, center = true)
    }

    private fun card(content: LinearLayout.() -> Unit) = body.panel(10) { pad(0); content() }

    private fun LinearLayout.symbol(resource: Int) {
        slot(ImageView(context).apply {
            setImageResource(resource)
            setColorFilter(context.accent)
        }, context.dp(22), context.dp(22))
        slot(Space(context), context.dp(9), 1)
    }

    private fun LinearLayout.select(action: () -> Unit) {
        isFocusable = true
        background = RippleDrawable(ColorStateList.valueOf(0x204566AE), null, context.box(android.graphics.Color.WHITE, 18))
        setOnClickListener { action() }
    }

    private fun section(group: JSONObject, lines: List<JSONObject>) {
        val id = group.getString("id")
        val choices = group.ids("lines")
        val selected = owner.group == id && choices.isNotEmpty()
        val name = listOf(group.optString("icon"), group.groupLabel()).filter(String::isNotBlank).joinToString(" ")
        val count = (choices + group.ids("primary")).distinct().size
        val expansion = if (query.isEmpty()) expanded else searchExpanded
        val initial = query.isNotEmpty() || owner.group.isEmpty() && owner.selected in group.ids("primary")
        card {
            val arrow = ImageButton(context).apply {
                setImageResource(R.drawable.ic_arrow)
                setColorFilter(context.hint)
                background = null
                pad(14)
                scaleType = ImageView.ScaleType.FIT_CENTER
                if (lines.isEmpty()) visibility = View.GONE
            }
            val header = row {
                minimumHeight = context.dp(FCLayout.menu)
                setPaddingRelative(context.dp(14), context.dp(4), if (lines.isEmpty()) context.dp(delayInset) else 0, context.dp(4))
                if (choices.isNotEmpty()) choiceIndicator(selected)
                symbol(R.drawable.ic_folder)
                slot(context.stack().apply {
                    // Wrap short titles with their count. Only the title shrinks
                    // when the available width is less than the pair needs.
                    slot(context.stack(true).apply {
                        val badge = context.label(count.toString(), 12, android.graphics.Color.WHITE, true).apply {
                            gravity = Gravity.CENTER
                            minWidth = context.dp(22)
                            background = context.box(android.graphics.Color.parseColor(FCBrand.brand), 12)
                            pad(4, 1)
                        }
                        slot(routeName(name, selected), AUTO, AUTO, 1f)
                        slot(Space(context), context.dp(6), 1)
                        slot(badge, AUTO)
                    }, AUTO)
                    val subtitle = listOf(
                        if (choices.isEmpty()) tr("仅手动选择") else "", group.optString("description"),
                    ).filter(String::isNotBlank).joinToString(" · ")
                    if (subtitle.isNotBlank()) txt(subtitle, 12, context.hint, 2)
                }, 0, AUTO, 1f)
                latency.attach(this, choices)
                slot(arrow, context.dp(FCLayout.touch), context.dp(FCLayout.touch))
            }
            val children = slot(context.stack())
            fun toggle(open: Boolean) {
                expansion[id] = open
                arrow.rotation = if (open) 90f else 0f
                arrow.contentDescription = if (open) tr("收起分组") else tr("展开分组")
                children.visibility = if (open) View.VISIBLE else View.GONE
                if (open && children.childCount == 0) {
                    lines.forEach { node(children, it, grouped = true) }
                }
            }
            arrow.setOnClickListener { toggle(expansion[id] != true) }
            if (choices.isNotEmpty()) header.select { owner.chooseRoute("", id) }
            else if (lines.isNotEmpty()) header.select { toggle(expansion[id] != true) }
            toggle(expansion[id] ?: initial)
            if (selected) reveal(header)
        }
    }

    private fun node(parent: LinearLayout, line: JSONObject, grouped: Boolean = false) {
        val id = line.getString("id")
        val name = line.getString("name")
        val selected = owner.group.isEmpty() && owner.selected == id
        val current = owner.hasActiveRoute() && owner.state.optString("line") == id
        val flag = routeFlag(name, countries)
        if (grouped || parent.childCount > 0) parent.separator(46)
        val choice = parent.row {
            minimumHeight = owner.dp(FCLayout.detail)
            setPaddingRelative(owner.dp(14), owner.dp(6), owner.dp(delayInset), owner.dp(6))
            choiceIndicator(selected)
            slot(owner.label(flag, 20).apply { importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO }, AUTO)
            slot(Space(context), owner.dp(9), 1)
            slot(owner.stack().apply {
                slot(routeName(name.replace(flag, "").trim().ifEmpty { name }, selected))
                val status = when { current -> tr("已连接"); selected -> tr("已选择"); else -> "" }
                val protocol = owner.network.optString("protocol").ifBlank { "FCP/1" }
                val detail = if (status.isEmpty()) protocol else "$protocol · $status"
                txt(detail, 12, if (current) owner.good else owner.hint, 2)
            }, 0, AUTO, 1f)
            latency.attach(this, listOf(id))
            select { owner.chooseRoute(id, "") }
            setOnLongClickListener { anchor ->
                PopupMenu(context, anchor).apply {
                    menu.add(tr("复制")).setOnMenuItemClickListener { owner.copy(tr("节点选择"), name); true }
                    menu.add(tr("重新检测")).setOnMenuItemClickListener { latency.retest(listOf(id)); true }
                    show()
                }
                true
            }
        }
        if (selected) reveal(choice)
    }
}

fun MainActivity.chooseLine() = RouteDirectory(this).open()
