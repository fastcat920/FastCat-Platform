package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.widget.*
import org.json.JSONObject

internal enum class ResolverGroup(val key: String) {
    MAIN("dns"),
    PROXY("proxyDNS"),
    SEED("bootstrap"),
    FALLBACK("fallback");

    val title: String
        get() =
            when (this) {
                MAIN -> tr("域名服务器")
                PROXY -> tr("代理域名服务器")
                SEED -> tr("默认域名服务器")
                FALLBACK -> "Fallback"
            }

    val hint: String
        get() =
            when (this) {
                MAIN -> tr("用于解析域名")
                PROXY -> tr("用于解析代理节点的域名")
                SEED -> tr("用于解析DNS服务器")
                FALLBACK -> tr("一般情况下使用境外DNS")
            }
}

internal class ResolverDraft(initial: JSONObject) {
    var value = initial
    var saved = JSONObject(initial.toString())
    val changed: Boolean
        get() =
            (ResolverGroup.entries.map { it.key } +
                    listOf("dnsDisabled", "noIPv6", "noAAAA", "dnsMode"))
                .any { value.opt(it) != saved.opt(it) }

    val enabled: Boolean
        get() = !value.optBoolean("dnsDisabled")

    fun addresses(group: ResolverGroup) =
        value.optString(group.key).split(",").filter { it.isNotBlank() }

    fun summary(group: ResolverGroup): String {
        val lines = addresses(group)
        if (lines.isEmpty()) return group.hint
        return lines.first() + if (lines.size == 1) "" else "  (+${lines.size-1})"
    }

    fun applyRequest() = JSONObject(value.toString()).put("action", "dns")

    fun testRequest(group: ResolverGroup, entries: String) =
        obj("dns" to "1.1.1.1", "dnsMode" to "fake-ip", "noIPv6" to value.optBoolean("noIPv6"))
            .put(group.key, entries)
}

internal fun MainActivity.dnsTools() {
    val footer =
        stack().apply {
            visibility = View.GONE
            pad(16, 10)
        }
    val reset =
        label(tr("重置"), 16, serviceInk).apply {
            gravity = Gravity.CENTER
            minimumWidth = dp(44)
            isEnabled = false
        }
    toolPage(tr("DNS"), serviceStyle = true, action = reset, footer = footer) {
        menuContent(this, "dnsPreferences") { prefs ->
            val owner = this@dnsTools
            val body = this
            val session = alertSession
            val draft = ResolverDraft(prefs)
            val apply = footer.btn(tr("设置待生效 · 立即应用"), true, top = 0) {}
            val message = txt("", 14, bad).apply { visibility = View.GONE }
            val form = slot(stack())
            fun active() =
                body.isAttachedToWindow && session == alertSession && !mandatory && logged
            fun update() {
                message.visibility = View.GONE
                footer.visibility = if (draft.changed) View.VISIBLE else View.GONE
            }
            fun show() {
                update()
                form.removeAllViews()
                form.serviceSection(tr("选项"), 0)
                val restricted = mutableListOf<View>()
                fun updateAccess() {
                    update()
                    for (v in restricted) {
                        v.isEnabled = draft.enabled
                        v.alpha = if (v.isEnabled) 1f else .48f
                    }
                }
                form.serviceCard(10) {
                    fun option(
                        name: String,
                        help: String,
                        icon: String,
                        key: String,
                    ): Pair<LinearLayout, Switch> {
                        if (childCount > 0)
                            slot(
                                View(context).apply { setBackgroundColor(line) },
                                FILL,
                                1,
                                top = 10,
                            )
                        val control =
                            Switch(context).apply {
                                isChecked = !draft.value.optBoolean(key)
                                contentDescription = "$name. $help"
                                setOnCheckedChangeListener { _, checked ->
                                    draft.value.put(key, !checked)
                                    if (key == "dnsDisabled") updateAccess() else update()
                                }
                            }
                        val row =
                            row(if (childCount == 0) 0 else 10) {
                                minimumHeight = dp(44)
                                glyph(icon, 24, ink)
                                gap(16)
                                slot(
                                    stack().apply {
                                        txt(name, 16)
                                        txt(help, 12, context.hint, 4)
                                    },
                                    0,
                                    AUTO,
                                    1f,
                                )
                                gap(8)
                                slot(control, AUTO)
                                serviceTap(12) { control.toggle() }
                            }
                        return row to control
                    }
                    option(
                        tr("IPv6 流量"),
                        tr("允许 VPN/TUN 接收并转发 IPv6 流量"),
                        "public_outlined",
                        "noIPv6",
                    )
                    option(tr("覆写DNS"), tr("开启后将覆盖配置中的DNS选项"), "layers_outlined", "dnsDisabled")
                    val (ipv6, control) =
                        option(
                            "DNS IPv6",
                            tr("允许 DNS 返回 IPv6（AAAA）解析结果"),
                            "language_outlined",
                            "noAAAA",
                        )
                    restricted.add(ipv6)
                    restricted.add(control)
                    val modeRow =
                        row(10) {
                            minimumHeight = dp(44)
                            glyph("route_outlined", 24, ink)
                            gap(16)
                            slot(label(tr("DNS模式"), 16), 0, AUTO, 1f)
                            val mode =
                                slot(label(draft.value.optString("dnsMode"), 16, serviceInk), AUTO)
                            glyph("chevron_right", 22, serviceChevron)
                            serviceTap(14) {
                                val items = arrayOf("fake-ip", "redir-host")
                                AlertDialog.Builder(owner)
                                    .setTitle(tr("DNS模式"))
                                    .setSingleChoiceItems(
                                        items,
                                        items.indexOf(mode.text.toString()),
                                    ) { dialog, i ->
                                        mode.text = items[i]
                                        draft.value.put("dnsMode", items[i])
                                        update()
                                        dialog.dismiss()
                                    }
                                    .setNegativeButton(tr("取消"), null)
                                    .show()
                            }
                        }
                    restricted.add(modeRow)
                }
                form.serviceSection(tr("服务器"))
                form.serviceCard(10) {
                    pad(16, 6)
                    for (group in ResolverGroup.entries) {
                        if (childCount > 0)
                            slot(View(context).apply { setBackgroundColor(line) }, FILL, 1)
                        restricted.add(
                            serviceItem(
                                "storage_outlined",
                                group.title,
                                draft.summary(group),
                                ink,
                            ) {
                                if (draft.enabled) editResolver(group, draft) { show() }
                            }
                        )
                    }
                }
                updateAccess()
            }
            fun commit() {
                if (!active() || busy || switching || connecting || !draft.changed) return
                val request = draft.applyRequest()
                val wasLive = connected
                work({
                    val check = Core.call("checkResolvers", request)
                    if (check.optBoolean("ok")) {
                        Core.call("toolChange", request)
                    }
                    check
                }) { check ->
                    if (session != alertSession) return@work
                    if (!check.optBoolean("ok")) {
                        val title =
                            ResolverGroup.entries.find { it.key == check.optString("field") }?.title
                                ?: "DNS"
                        val issue =
                            title +
                                " · " +
                                tr("第 {0} 行地址无效。", check.optInt("index")) +
                                " " +
                                tr(check.optString("reason"))
                        message.text = issue
                        message.visibility = View.VISIBLE
                        notice(issue)
                    } else {
                        draft.saved = request
                        update()
                        if (wasLive && connected) reconnectTools()
                        else success(serviceText("已保存，下次连接时生效"))
                    }
                }
            }
            apply.setOnClickListener {
                if (connected)
                    confirm(tr("应用 DNS 设置？"), tr("将应用新的 DNS 设置，网络可能短暂中断。"), tr("立即应用")) { commit() }
                else commit()
            }
            reset.serviceTap(16) {
                confirm(tr("恢复默认 DNS 设置？"), "", tr("重置")) {
                    if (active())
                        call("dnsPreferences", obj("defaults" to true)) { defaults ->
                            if (active()) {
                                draft.value = defaults
                                show()
                            }
                        }
                }
            }
            reset.isEnabled = true
            show()
        }
    }
}

private fun MainActivity.editResolver(
    group: ResolverGroup,
    draft: ResolverDraft,
    onSaved: () -> Unit,
) {
    val session = alertSession
    memberPage(group.title, serviceStyle = true) { dialog ->
        serviceScroll {
            txt(tr("每行一个地址"), 14, hint)
            val editor =
                slot(
                    EditText(context).apply {
                        inputType =
                            InputType.TYPE_CLASS_TEXT or
                                InputType.TYPE_TEXT_VARIATION_URI or
                                InputType.TYPE_TEXT_FLAG_MULTI_LINE or
                                InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
                        setSingleLine(false)
                        setTextColor(ink)
                        textSize = 16f
                        minHeight = dp(150)
                        contentDescription = group.title
                        setText(draft.addresses(group).joinToString("\n"))
                        gravity = Gravity.TOP or Gravity.START
                        background = box(serviceSurface, 14, serviceBorder)
                        setOnFocusChangeListener { v, focused ->
                            v.background =
                                box(serviceSurface, 14, if (focused) serviceInk else serviceBorder)
                        }
                        pad(12)
                    },
                    top = 12,
                )
            val error = txt("", 14, bad, 12).apply { visibility = View.GONE }
            btn(tr("保存"), true) {
                val lines =
                    editor.text.toString().lines().map { it.trim() }.filter { it.isNotBlank() }
                val invalid = lines.indexOfFirst { it.contains(',') }
                if (invalid >= 0) {
                    error.text = tr("第 {0} 行地址无效。", invalid + 1)
                    error.visibility = View.VISIBLE
                    return@btn
                }
                val value = lines.joinToString(",")
                call("checkResolvers", draft.testRequest(group, value)) { result ->
                    if (session != alertSession || !dialog.isShowing || dialog !== modal)
                        return@call
                    if (!result.optBoolean("ok")) {
                        error.text =
                            tr("第 {0} 行地址无效。", result.optInt("index")) +
                                " " +
                                tr(result.optString("reason"))
                        error.visibility = View.VISIBLE
                    } else {
                        draft.value.put(group.key, value)
                        dialog.dismiss()
                        onSaved()
                    }
                }
            }
        }
    }
}
