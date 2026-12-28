package com.fastcat.platform.fastcat

import android.content.res.ColorStateList
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import org.json.JSONObject

private fun JSONObject.groupLabel() = optString("name").ifBlank { tr("分组优选") }

private fun MainActivity.choiceName(): String {
    val savedName = state.optString("preferred_name")
    if (group.isNotEmpty()) {
        val label = network.list("groups").firstOrNull { it.optString("id") == group }?.groupLabel()
        val name = label ?: savedName.takeUnless { it.isBlank() || it == group }
        return if (name == null) tr("分组优选") else name + " · " + tr(FCBrand.group)
    }
    if (selected.isEmpty()) return tr(FCBrand.auto)
    val label = network.list("lines").firstOrNull { it.optString("id") == selected }
        ?.optString("name") ?: savedName
    return listOf(tr(FCBrand.fixed), label).filter(String::isNotEmpty).joinToString(" · ")
}

private fun MainActivity.groupProblem(): String =
    if (network.list("groups").any { it.optString("id") == group && it.optBoolean("manual_only") })
        tr("选中的分组已关闭自动优选，请手动选择节点。")
    else tr("该分组暂无可用线路")

fun MainActivity.routeCard(body: LinearLayout) {
    body.panel {
        val current = state.optString("name").takeIf { connected && it.isNotBlank() }
        menu(tr(FCBrand.routes), current ?: choiceName()) { chooseLine() }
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

// Results are keyed by logical line, never by display order or by entrance.
// Update only the trailing labels so scrolling and input focus stay intact.
private class LineLatency(private val owner: MainActivity) {
    private val labels = mutableMapOf<TextView, List<String>>()
    private var retry: Button? = null
    private var generation = 0
    private var run = 0
    private var snapshot = obj()
    private var measuring = true

    fun bind(top: LinearLayout) {
        close()
        snapshot = obj()
        measuring = true
        retry = top.slot(owner.action(tr("重新检测")) { start(true) }, 0, AUTO, 1f)
    }

    fun begin() = start(false)

    fun attach(parent: LinearLayout, ids: List<String>, ink: Int) {
        val label = parent.slot(owner.label("", 14, ink).apply {
            gravity = Gravity.END
            setPaddingRelative(owner.dp(6), 0, 0, 0)
            fontFeatureSettings = "tnum"
            minWidth = paddingStart + listOf("5000 ms", tr("超时"), tr("无法连接"), tr("检测失败"))
                .maxOf { kotlin.math.ceil(paint.measureText(it)).toInt() }
        }, AUTO)
        labels[label] = ids
        update(label, ids)
    }

    private fun update(label: TextView, ids: List<String>) {
        val results = ids.mapNotNull(snapshot::optJSONObject)
        val millis = results.filter { it.optString("status") == "ok" }
            .map { it.optInt("ms") }.filter { it > 0 }.minOrNull()
        val value = when {
            millis != null -> if (owner.features.optString("latency") == "icon") "⚡" else "$millis ms"
            results.size < ids.size -> if (measuring) "…" else tr("检测失败")
            results.any { it.optString("status") == "timeout" } -> tr("超时")
            else -> tr("无法连接")
        }
        if (label.text != value) label.text = value
        label.contentDescription = if (millis != null) tr("延迟 {0} 毫秒", millis)
            else if (value == "…") tr("检测中") else value
    }

    private fun show(results: JSONObject, running: Boolean) {
        snapshot = results
        measuring = running
        retry?.apply {
            isEnabled = !running
            text = if (running) tr("检测中") else tr("重新检测")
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

    private fun start(force: Boolean) {
        val issued = ++generation
        val version = owner.network.optString("version")
        show(obj(), true)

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
                        show(obj(), false)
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
                    show(data.part("lines"), running)
                    if (running) Core.main.postDelayed({
                        request("latencyState", obj("run" to id))
                    }, 250L)
                }
            }
        }
        request("latencyStart", obj("version" to version, "force" to force))
    }
}

// Each logical node is listed once. Secondary memberships only affect
// automatic candidates, never the rows for an individual server.
private fun JSONObject.ids(key: String): List<String> =
    optJSONArray(key)?.let { a -> List(a.length()) { a.getString(it) } }.orEmpty()

private class RouteDirectory(private val owner: MainActivity, private val body: LinearLayout) {
    private val latency = LineLatency(owner)
    private val expanded = mutableMapOf<String, Boolean>()

    fun close() = latency.close()

    fun populate() {
        body.removeAllViews()
        val network = owner.network
        val lines = network.list("lines")
        val byID = lines.associateBy { it.getString("id") }
        val sections = network.list("sections")
        if (owner.connected) body.txt(tr("已连接 · ") + owner.state.optString("name"), 14, owner.good, 6)
        if (lines.isEmpty()) {
            latency.close()
            body.txt(failText(network.optString("unavailable").ifBlank { "no_line" }), 14, owner.hint, 12)
            return
        }
        if (network.optBoolean("manual_only")) {
            if (owner.group.isEmpty()) body.txt(failText("manual_only"), 14, owner.hint, 12)
        } else {
            val auto = owner.selected.isEmpty() && owner.group.isEmpty()
            body.btn(tr(FCBrand.auto) + if (auto) "  ✓" else "", primary = auto) {
                owner.chooseRoute("", "")
            }
        }
        if (owner.group.isNotEmpty() && sections.none {
            it.optString("id") == owner.group && it.ids("lines").isNotEmpty()
        }) {
            body.txt(owner.groupProblem(), 14, owner.hint, 10)
        }
        val top = body.row(10) {}
        latency.bind(top)
        val directory = body.slot(owner.stack())
        val current = owner.selected.ifEmpty { owner.state.optString("line").takeIf { owner.connected }.orEmpty() }
        val focus = sections.firstOrNull {
            if (owner.group.isNotEmpty()) it.optString("id") == owner.group
            else current.isNotEmpty() && current in it.ids("primary")
        } ?: sections.firstOrNull()
        if (sections.isEmpty()) {
            lines.forEach { node(directory, it) }
        } else {
            for (g in sections) {
                val primary = g.ids("primary").mapNotNull(byID::get)
                if (g.optString("id").isEmpty()) {
                    if (sections.size > 1) directory.txt(tr("其他节点"), 15, owner.hint, 16, true)
                    primary.forEach { node(directory, it) }
                } else {
                    section(directory, g, primary, g === focus)
                }
            }
        }
        latency.begin()
    }

    private fun section(parent: LinearLayout, group: JSONObject, lines: List<JSONObject>, initial: Boolean) {
        val id = group.getString("id")
        val choices = group.ids("lines")
        val selected = owner.group == id && choices.isNotEmpty()
        val name = listOf(group.optString("icon"), group.groupLabel()).filter(String::isNotBlank).joinToString("  ")
        val count = (choices + group.ids("primary")).distinct().size
        val header = parent.row(12) {
            minimumHeight = owner.dp(54)
            isFocusable = true
            pad(4, 6)
            slot(owner.stack().apply {
                txt(name + "  ·  " + count + if (selected) "  ✓" else "", 16, if (selected) owner.accent else owner.ink, bold = true)
                val subtitle = listOf(
                    if (choices.isEmpty()) tr("仅手动选择") else "",
                    group.optString("description"),
                ).filter(String::isNotBlank).joinToString(" · ")
                if (subtitle.isNotEmpty()) txt(subtitle, 13, owner.hint, 3)
            }, 0, AUTO, 1f)
            if (choices.isNotEmpty()) latency.attach(this, choices, owner.hint)
        }
        val arrow = header.slot(owner.label("", 16, owner.hint), AUTO)
        val children = parent.slot(owner.stack())
        fun toggle(open: Boolean) {
            expanded[id] = open
            arrow.text = if (open) "  ▾" else "  ▸"
            arrow.contentDescription = if (open) tr("收起分组") else tr("展开分组")
            children.visibility = if (open) View.VISIBLE else View.GONE
            if (open && children.childCount == 0) {
                if (choices.isNotEmpty()) {
                    children.btn(tr(FCBrand.group) + if (selected) "  ✓" else "", primary = selected, top = 4) {
                        owner.chooseRoute("", id)
                    }
                }
                lines.forEach { node(children, it) }
            }
        }
        header.setOnClickListener { toggle(expanded[id] != true) }
        toggle(expanded[id] ?: initial)
    }

    private fun node(parent: LinearLayout, line: JSONObject) {
        val id = line.getString("id")
        val name = line.getString("name")
        val selected = owner.group.isEmpty() && owner.selected == id
        val current = owner.connected && owner.state.optString("line") == id
        val ink = if (selected) owner.tone("#FFFFFF", "#13265B") else owner.ink
        parent.row(6) {
            val choice = owner.stack(true).apply {
                minimumHeight = owner.dp(52)
                pad(10, 8)
                isSelected = selected
                isFocusable = true
                background = RippleDrawable(
                    ColorStateList.valueOf(0x20294DC3),
                    owner.box(if (selected) owner.accent else owner.surface, 13), null,
                )
                setOnClickListener { owner.chooseRoute(id, "") }
                slot(owner.stack().apply {
                    txt(if (selected) "✓  $name" else name, 15, ink, bold = true)
                    val detail = listOf(line.optString("rate"), if (current) tr("当前连接") else "")
                        .filter(String::isNotEmpty).joinToString("  ·  ")
                    if (detail.isNotEmpty()) txt(detail, 12,
                        if (selected) ink else if (current) owner.good else owner.hint, 2)
                }, 0, AUTO, 1f)
                latency.attach(this, listOf(id), ink)
            }
            slot(choice, 0, AUTO, 1f)
        }
    }
}

fun MainActivity.chooseLine() {
    var directory: RouteDirectory? = null
    sheet(tr("选择线路"), onDismiss = { directory?.close() }, expanded = true) {
        val list = RouteDirectory(this@chooseLine, this)
        directory = list
        rebuildLines = list::populate
        list.populate()
    }
}
