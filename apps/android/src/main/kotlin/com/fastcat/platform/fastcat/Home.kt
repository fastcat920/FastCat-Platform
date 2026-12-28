package com.fastcat.platform.fastcat

import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.widget.*

private fun Button.withUnread(count: Int, tab: Boolean = false): android.view.View {
    if (count <= 0) return this
    val button = this
    contentDescription = "$text, " + tr("{0} 条未读", count)
    val bubble = context.label(if (count > 99) "99+" else count.toString(), 11, Color.WHITE, true).apply {
        importantForAccessibility = android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO
        gravity = Gravity.CENTER
        minWidth = context.dp(18)
        minHeight = context.dp(18)
        includeFontPadding = false
        pad(4, 1)
        background = context.box(Color.rgb(204, 31, 54), 30)
    }
    if (!tab) setPaddingRelative(paddingStart, paddingTop, context.dp(16) +
        bubble.paint.measureText(bubble.text.toString()).toInt().coerceAtLeast(context.dp(10)) + context.dp(8), paddingBottom)
    return FrameLayout(context).apply {
        addView(button, FrameLayout.LayoutParams(if (tab) FILL else AUTO, AUTO))
        addView(bubble, FrameLayout.LayoutParams(AUTO, AUTO, Gravity.END or if (tab) Gravity.TOP else Gravity.CENTER_VERTICAL).apply {
            marginEnd = context.dp(if (tab) 2 else 8)
        })
    }
}

fun MainActivity.render() = render("", "")

private fun MainActivity.render(emailDraft: String, passwordDraft: String) {
    if (toolBack != null && logged && !mandatory && tab == 3) return
    toolBack = null
    toolResume = null
    host.removeAllViews()
    if (mandatory) {
        showPage {
            val update = remote.part("update")
            txt(if (update.part("prompt").optString("title").isBlank()) tr("请更新 FastCat") else update.releaseTitle(),
                24, bold = true, top = 38)
            txt(remote.part("update").optString("notes"), 15, hint, 12)
            btn(if (ApkPrefetch.downloaded(update.optLong("build"))) tr("安装更新") else tr("下载更新"), true) { startDownload() }
            btn(tr("重新检查")) { checkUpdates(true) }
            if (connected) btn(tr("断开连接")) { toggle() }
            if (logged) btn(tr("退出登录")) { logout() }
        }
        return
    }
    if (!logged) {
        showPage {
            gravity = Gravity.CENTER
            slot(
                ImageView(context).apply { setImageResource(R.drawable.fastcat_logo) },
                dp(60),
                dp(60),
                top = 20,
            )
            txt("FastCat", 28, bold = true, top = 14, center = true)
            if (Core.lab) txt(tr("本地演练"), 14, hint, 4, center = true)
            val email = field(tr("邮箱"), MAIL, emailDraft)
            val password = field(tr("密码"), PASS, passwordDraft)
            btn(tr("登录"), true, top = 20) { signIn(email.value, password.text.toString(), null) }
            row(10) {
                if (features.optBoolean("registration")) {
                    slot(
                        action(tr("注册账号")) {
                            sheet(tr("注册账号")) {
                                val user = field(tr("邮箱"), MAIL, email.value)
                                val secret = field(tr("密码，至少 10 个字符"), PASS)
                                val invite = field(if (remote.optBoolean("invite_required")) tr("邀请码") else tr("邀请码（选填）"))
                                val code = if (remote.optBoolean("verify_email")) {
                                    val input = field(tr("六位验证码"), android.text.InputType.TYPE_CLASS_NUMBER)
                                    btn(tr("发送验证码")) {
                                        call("registerCode", obj("email" to user.value)) {
                                            Toast.makeText(this@render, tr("验证码已发送"), Toast.LENGTH_SHORT).show()
                                        }
                                    }
                                    input
                                } else null
                                btn(tr("注册并登录"), true) {
                                    signIn(user.value, secret.text.toString(), invite.value, code?.value.orEmpty())
                                }
                            }
                        },
                        0,
                        AUTO,
                        1f,
                    )
                    slot(Space(context), dp(10), 1)
                }
                slot(action(tr("忘记密码")) { verifyIdentity(true, email.value) }, 0, AUTO, 1f)
            }
            links(this) { render(email.text.toString(), password.text.toString()) }
        }
        return
    }
    fun hidden(i: Int) = (i == 1 && remote.optBoolean("hide_store")) || (i == 2 && remote.optBoolean("hide_invite"))
    if (hidden(tab)) tab = 0
    val tabs = listOf(tr(FCBrand.home), tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account))
    val icons =
        listOf(
            R.drawable.nav_home,
            R.drawable.nav_bag,
            R.drawable.nav_invite,
            R.drawable.nav_profile,
        )
    host.row {
        pad(20, 10)
        slot(label(if (tab == 0) "FastCat" else tabs[tab], 25, ink, true), 0, AUTO, 1f)
        when {
            tab == 0 -> slot(action(tr(FCBrand.inbox)) { accountMessages() }.withUnread(inboxUnread), AUTO)
            tab == 1 -> {
                val count = snapshot.list("coupons").count { it.optString("state") == "available" && !it.optBoolean("blocked") }
                slot(action(tr("优惠券") + if (count > 0) " · $count" else "") { coupons() }, AUTO)
            }
            tab == 3 && features.optBoolean("support") -> slot(action(tr(FCBrand.support)) { chat() }.withUnread(unread), AUTO)
        }
    }
    showPage {
        if (!snapshot.has("account")) {
            txt(if (busy) tr("正在获取账户…") else tr("账户信息"), 18, top = 20, bold = true)
            btn(tr("重新获取")) { refresh() }
            btn(tr("退出登录")) { logout() }
        } else
            when (tab) {
                0 -> {
                    announcementBanner(this)
                    membership(this, showActions = false)
                    val display = connectionDisplay(connected, switching, state.optBoolean("recovering"))
                    val color = if (display == ConnectionDisplay.Connected) good else accent
                    val captionVisible = display == ConnectionDisplay.Connected || display == ConnectionDisplay.Offline
                    val diameter = if (resources.configuration.fontScale > 1.15f) 162 else 142
                    val ring =
                        FrameLayout(context).apply {
                            background = box(if (connected && !switching) (color and 0xffffff) or 0x18000000 else tint, 100, (color and 0xffffff) or 0x38000000)
                            val power =
                                ImageButton(context).apply {
                                    setImageResource(R.drawable.power)
                                    scaleType = ImageView.ScaleType.CENTER
                                    setOnClickListener { toggle() }
                                    contentDescription = if (connected) tr("断开连接") else tr("点击连接")
                                    setPadding(0, 0, 0, if (captionVisible) context.dp(30) else 0)
                                    imageTintList =
                                        ColorStateList.valueOf(if (dark) surface else Color.WHITE)
                                    background =
                                        RippleDrawable(
                                            ColorStateList.valueOf(0x33FFFFFF),
                                            box(color, diameter / 2),
                                            null,
                                        )
                                }
                            addView(
                                power,
                                FrameLayout.LayoutParams(dp(diameter), dp(diameter), Gravity.CENTER),
                            )
                            if (captionVisible) {
                                val caption = if (display == ConnectionDisplay.Connected) {
                                    Chronometer(context).apply {
                                        base = connectionBase
                                        setOnChronometerTickListener {
                                            val seconds = (android.os.SystemClock.elapsedRealtime() - it.base) / 1000
                                            it.text = "%02d:%02d:%02d".format(seconds / 3600, seconds / 60 % 60, seconds % 60)
                                        }
                                        start()
                                    }
                                } else {
                                    TextView(context).apply { text = tr("点击连接") }
                                }
                                caption.apply {
                                    gravity = Gravity.CENTER
                                    setTextColor(if (dark) surface else Color.WHITE)
                                    typeface = android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL)
                                    maxLines = 1
                                    setAutoSizeTextTypeUniformWithConfiguration(11, 16, 1, android.util.TypedValue.COMPLEX_UNIT_SP)
                                }
                                addView(caption, FrameLayout.LayoutParams(dp(diameter - 32), dp(32), Gravity.CENTER).apply {
                                    topMargin = dp(30)
                                })
                            }
                        }
                    slot(ring, dp(diameter + 36), dp(diameter + 36), top = 20).apply {
                        (layoutParams as LinearLayout.LayoutParams).gravity = Gravity.CENTER_HORIZONTAL
                    }
                    txt(
                        when (display) {
                            ConnectionDisplay.Switching -> tr("正在切换线路…")
                            ConnectionDisplay.Recovering -> tr("正在恢复连接")
                            ConnectionDisplay.Connected -> tr(FCBrand.connected)
                            ConnectionDisplay.Offline -> tr(FCBrand.offline)
                        },
                        21,
                        top = 14,
                        bold = true,
                        center = true,
                    )
                    if (Core.lab) txt(tr("本地演练 · 仅访问测试服务"), 13, hint, 5, center = true)
                    val mode = state.optString("route_mode", "rule")
                    panel {
                        pad(6)
                        val segments = RadioGroup(context).apply {
                            orientation = RadioGroup.HORIZONTAL
                            background = context.box(context.surface, 12)
                            pad(3)
                        }
                        for ((id, title) in listOf("rule" to tr("规则模式"), "global" to tr("全局模式"))) {
                            val segment = RadioButton(context).apply {
                                setId(android.view.View.generateViewId())
                                buttonDrawable = null
                                gravity = Gravity.CENTER
                                text = title
                                pad(0)
                                isChecked = mode == id
                                isEnabled = !switching
                                setTextColor(if (isChecked) context.accent else context.ink)
                                background = context.box(if (isChecked) context.card else Color.TRANSPARENT, 10)
                                setOnClickListener {
                                    if (mode == id) return@setOnClickListener
                                    if (busy || switching) {
                                        render()
                                        return@setOnClickListener
                                    }
                                    for (i in 0 until segments.childCount) segments.getChildAt(i).isEnabled = false
                                    work(
                                        { Core.call("toolChange", obj("action" to "mode", "mode" to id)) },
                                        error = { render(); fail(it) },
                                    ) {
                                        state.put("route_mode", it.getString("mode"))
                                        render()
                                    }
                                }
                            }
                            segments.addView(segment, RadioGroup.LayoutParams(0, context.dp(48), 1f))
                        }
                        slot(segments)
                    }
                    routeCard(this)
                    featuredOffer(this)
                }
                1 -> {
                    announcementBanner(this, true)
                    store(this)
                }
                2 -> invites(this)
                3 -> {
                    panel {
                        row {
                                profilePicture(account.optString("avatar"), 52)
                                slot(
                                    context.label(account.optString("email"), 16, ink, true).apply {
                                        pad(14, 0)
                                    },
                                    0,
                                    AUTO,
                                    1f,
                                )
                            }
                            .apply {
                                pad(0, 10)
                                slot(context.label("  ›", 20, hint), AUTO)
                                contentDescription = tr("账号信息") + " " + account.optString("email")
                                setOnClickListener { accountDetails() }
                            }
                    }
                    membership(this)
                    txt(tr("我的服务"), 14, hint, 20)
                    panel {
                        menu(
                            tr("设备管理"),
                            "${snapshot.list("devices").size} / ${account.optInt("devices")}",
                        ) {
                            devices()
                        }
                        menu(tr("钱包余额"), money(wallet.optLong("balance"))) { walletView() }
                        menu(tr("订单记录")) { records("orders") }
                        menu(tr("兑换礼品卡")) { form("redeem") }
                        menu(tr("文档")) { documents() }
                    }
                    panel {
                        menu(tr("工具设置")) { tools() }
                    }
                }
            }
    }
    host.row {
        pad(10, 8)
        setBackgroundColor(card)
        tabs.forEachIndexed { i, title ->
            if (hidden(i)) return@forEachIndexed
            val count = tabCounts.forTab(i, inboxUnread, if (features.optBoolean("support")) unread else 0)
            val marker = if (i == 3 && count == 0 && remote.optJSONObject("update") != null) " •" else ""
            slot(
                action(title + marker) {
                        if (!busy) {
                            tab = i
                            render()
                            refresh()
                        }
                    }
                    .apply {
                        isSelected = tab == i
                        val foreground = if (isSelected) context.accent else context.hint
                        val fill = if (isSelected) context.tint else context.card
                        setTextColor(foreground)
                        background =
                            RippleDrawable(ColorStateList.valueOf(0x19294DC3), box(fill, 17), null)
                        setCompoundDrawablesWithIntrinsicBounds(0, icons[i], 0, 0)
                        compoundDrawableTintList = ColorStateList.valueOf(foreground)
                        compoundDrawablePadding = dp(3)
                        maxLines = 2
                        gravity = Gravity.CENTER
                        textSize = 12f
                        minimumHeight = dp(56)
                        pad(2, 6)
                    }.withUnread(count, tab = true),
                0,
                AUTO,
                1f,
            )
        }
    }
}

fun MainActivity.signIn(email: String, password: String, invite: String?, code: String = "") {
    if (!email.contains("@") || password.length < 10) {
        fail("invalid_input")
        return
    }
    work({
        if (invite != null)
            Core.call("register", obj("email" to email, "password" to password, "invite" to invite, "code" to code))
        Core.call("login", obj("email" to email, "password" to password))
    }) {
        state = it
        modal?.dismiss()
        render()
        refresh()
    }
}

fun MainActivity.logout() =
    confirm(tr("退出登录？"), tr("本机连接将断开，设备名额会保留。"), tr("退出登录")) { call("logout") { closeAccount() } }

fun MainActivity.links(view: LinearLayout, refreshLanguage: () -> Unit = { render() }) {
    with(view) {
        val update = remote.optJSONObject("update")
        panel {
            val language = when (InterfaceLanguage.choice) {
                "zh" -> "简体中文"
                "en" -> "English"
                else -> tr("跟随系统")
            }
            menu(tr("语言"), language) { InterfaceLanguage.choose(this@links, refreshLanguage) }
            val version = if (update != null) tr(" · 新版 {0}", update.optString("version"))
                else "${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})"
            menu(tr("检查更新"), version) { checkUpdates(true) }
        }
        row {
            listOf(
                    tr("官网") to remote.optJSONArray("sites")?.optString(0),
                    tr("隐私政策") to remote.optString("privacy"),
                    tr("服务条款") to remote.optString("terms"),
                )
                .forEach { (s, url) ->
                    slot(
                        label(s, 13, hint).apply {
                            gravity = Gravity.CENTER
                            setOnClickListener { url?.let(::open) }
                        },
                        0,
                        dp(44),
                        1f,
                    )
                }
        }
    }
}

private fun MainActivity.accountDetails() {
    sheet(tr("账号信息")) {
        menu(tr("更换头像")) { avatarSheet(account.optString("avatar")) }
        menu(tr("修改邮箱")) { verifyIdentity(false, "") }
        menu(tr("修改密码")) { form("password") }
        btn(tr("退出登录"), danger = true) { logout() }
        btn(tr("注销账户")) { permanentClosure() }
    }
}

fun MainActivity.membership(view: LinearLayout, showActions: Boolean = true) {
    val p = snapshot.list("store").firstOrNull { it.optString("plan") == account.optString("plan") }
    val summary = snapshot.part("summary")
    val expiry = account.optLong("expires")
    val remaining = (expiry - System.currentTimeMillis() / 1000).coerceAtLeast(0)
    val days = summary.optLong("days", (remaining + 86399) / 86400)
    val active = summary.optBoolean("active", remaining > 0)
    val renew = p != null && summary.optBoolean("renew", active && p.optBoolean("renewable"))
    fun openStore() {
        tab = 1
        render()
        refresh()
    }
    view.panel {
        if (expiry <= 0) {
            txt(tr("尚未开通套餐"), 17, bold = true)
            if (!remote.optBoolean("hide_store")) btn(tr(FCBrand.plans), true) { openStore() }
            return@panel
        }
        val name = account.optString("plan_name").ifBlank {
            p?.optString("name") ?: tr("当前套餐")
        }
        txt(name, 18, bold = true)
        val limit = account.optLong("quota")
        val used = account.optLong("used")
        val quota = quotaDisplay(limit, used)
        if (limit > 0) slot(
            ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
                max = 1000
                progress = quota.progress
                progressTintList = ColorStateList.valueOf(accent)
                contentDescription = tr("剩余流量")
            },
            top = 10,
        )
        val status = if (active) tr("剩余 {0} 天", days) else tr("套餐已到期")
        txt(tr("剩余 {0} / {1}", traffic(quota.left), traffic(limit)) + "   ·   " + status, 14, top = 6)
        txt(tr("{0} 到期", day(expiry)), 14, hint, 7)
        if (active && account.optLong("reset_at") > 0)
            txt(tr("{0} 重置流量", day(account.optLong("reset_at"))), 14, hint, 5)
        val renewButton = if (showActions && renew && p != null) {
            context.action(tr("续费套餐"), true) { purchase(p) }
        } else null
        val advanceButton = if (showActions && snapshot.optBoolean("can_advance")) {
            context.action(tr("开启新周期")) {
                val args = obj("period" to account.optLong("period"), "key" to key())
                confirm(tr("提前开启新周期？"), tr("当前周期会立即结束，剩余流量不会结转。")) {
                    call("advance", args) { refresh() }
                }
            }
        } else null
        val config = resources.configuration
        if (renewButton != null && advanceButton != null && config.screenWidthDp >= 360 && config.fontScale <= 1.15f) {
            row(top = 12) {
                slot(renewButton, 0, AUTO, 1f)
                slot(android.view.View(context), dp(10), 1)
                slot(advanceButton, 0, AUTO, 1f)
            }
        } else {
            if (renewButton != null) slot(renewButton, top = 12)
            if (advanceButton != null) slot(advanceButton, top = 12)
        }
        if (!active && !renew && !remote.optBoolean("hide_store")) {
            btn(tr(FCBrand.plans), true) { openStore() }
        }
    }
}
