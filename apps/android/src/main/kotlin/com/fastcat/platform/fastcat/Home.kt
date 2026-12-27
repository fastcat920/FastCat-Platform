package com.fastcat.platform.fastcat

import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.widget.*

fun MainActivity.render() = render("", "")

private fun MainActivity.render(emailDraft: String, passwordDraft: String) {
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
            tab == 0 -> slot(action(tr(FCBrand.inbox) + if (inboxUnread > 0) " · $inboxUnread" else "") { accountMessages() }, AUTO)
            tab == 1 -> {
                val count = snapshot.list("coupons").count { it.optString("state") == "available" && !it.optBoolean("blocked") }
                slot(action(tr("优惠券") + if (count > 0) " · $count" else "") { coupons() }, AUTO)
            }
            tab == 3 && features.optBoolean("support") -> slot(action(tr(FCBrand.support) + if (unread > 0) " · $unread" else "") { chat() }, AUTO)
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
                    membership(this, false)
                    val display = connectionDisplay(connected, switching, state.optBoolean("recovering"))
                    val color = if (display == ConnectionDisplay.Connected) good else accent
                    val ring =
                        FrameLayout(context).apply {
                            background = box(if (connected && !switching) (color and 0xffffff) or 0x18000000 else tint, 100, (color and 0xffffff) or 0x38000000)
                            val power =
                                ImageButton(context).apply {
                                    setImageResource(R.drawable.power)
                                    scaleType = ImageView.ScaleType.CENTER
                                    setOnClickListener { toggle() }
                                    contentDescription = if (connected) tr("断开连接") else tr("点击连接")
                                    setPadding(0, 0, 0, context.dp(24))
                                    imageTintList =
                                        ColorStateList.valueOf(if (dark) surface else Color.WHITE)
                                    background =
                                        RippleDrawable(
                                            ColorStateList.valueOf(0x33FFFFFF),
                                            box(color, 80),
                                            null,
                                        )
                                }
                            addView(
                                power,
                                FrameLayout.LayoutParams(dp(122), dp(122), Gravity.CENTER),
                            )
                            if (display == ConnectionDisplay.Connected || display == ConnectionDisplay.Offline) {
                                val caption = Chronometer(context).apply {
                                    gravity = Gravity.CENTER
                                    textSize = 14f
                                    setTextColor(if (dark) surface else Color.WHITE)
                                    if (display == ConnectionDisplay.Connected) {
                                        base = connectionBase
                                        setOnChronometerTickListener {
                                            val seconds = (android.os.SystemClock.elapsedRealtime() - it.base) / 1000
                                            it.text = "%02d:%02d:%02d".format(seconds / 3600, seconds / 60 % 60, seconds % 60)
                                        }
                                        start()
                                    } else text = tr("点击连接")
                                }
                                addView(caption, FrameLayout.LayoutParams(dp(106),dp(26),Gravity.CENTER).apply { topMargin = dp(28) })
                            }
                        }
                    slot(ring, dp(154), dp(154), top = 20).apply {
                        (layoutParams as LinearLayout.LayoutParams).gravity =
                            Gravity.CENTER_HORIZONTAL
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
                    routeCard(this)
                    featuredOffer(this)
                }
                1 -> store(this)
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
                    membership(this, true)
                    txt(tr("我的服务"), 14, hint, 20)
                    panel {
                        menu(
                            tr("设备管理"),
                            "${snapshot.list("devices").size} / ${account.optInt("devices")}",
                        ) {
                            devices()
                        }
                        menu(tr("扫一扫")) {
                            startActivityForResult(
                                Intent(this@render, ScanActivity::class.java),
                                813,
                            )
                        }
                        menu(tr("钱包余额"), money(wallet.optLong("balance"))) { walletView() }
                        menu(tr("订单记录")) { records("orders") }
                        menu(tr("兑换礼品卡")) { form("redeem") }
                    }
                    panel {
                        menu(tr("工具设置")) {
                            sheet(tr("工具设置")) {
                                menu(tr("公告与指南")) { modal?.dismiss(); records("content") }
                                menu(tr("刷新账户")) { modal?.dismiss(); refresh() }
                                links(this)
                            }
                        }
                    }
                }
            }
    }
    host.row {
        pad(10, 8)
        setBackgroundColor(card)
        tabs.forEachIndexed { i, title ->
            if (hidden(i)) return@forEachIndexed
            val marker =
                if (i == 0 && inboxUnread > 0) " · $inboxUnread"
                else if (i == 3 && unread > 0) " · $unread"
                else if (i == 3 && remote.optJSONObject("update") != null) " •" else ""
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
                    },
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
            if (logged) {
                menu(tr("更新设置")) {
                    sheet(tr("更新设置")) {
                        slot(Switch(context).apply {
                            text = tr("仅在非计费网络预下载更新")
                            isChecked = ApkPrefetch.enabled(context)
                            setTextColor(context.ink)
                            minHeight = context.dp(48)
                            setOnCheckedChangeListener { _, on ->
                                ApkPrefetch.enable(context, on)
                                if (on) checkUpdates(false)
                            }
                        })
                        txt(tr("安装前仍需你确认。"), 14, hint, 6)
                        btn(tr("检查更新")) { modal?.dismiss(); checkUpdates(true) }
                    }
                }
            }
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

fun MainActivity.membership(view: LinearLayout, detail: Boolean) {
    val p = snapshot.list("store").firstOrNull { it.optString("plan") == account.optString("plan") }
    val summary = snapshot.part("summary")
    val expiry = account.optLong("expires")
    val remaining = (expiry - System.currentTimeMillis() / 1000).coerceAtLeast(0)
    val days = summary.optLong("days", (remaining + 86399) / 86400)
    val active = summary.optBoolean("active", remaining > 0)
    val renew = p != null && summary.optBoolean("renew", active && p.optBoolean("renewable"))
    val soon = renew && summary.optBoolean("soon", days <= 7)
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
        row {
            val label = account.optString("plan_name").ifBlank {
                p?.optString("name") ?: tr("当前套餐")
            }
            slot(context.label(label, 18, ink, true), 0, AUTO, 1f)
            if (!detail && (active || !remote.optBoolean("hide_store"))) {
                val action = when {
                    soon -> tr("立即续费")
                    !active -> tr(FCBrand.plans)
                    else -> tr("套餐详情")
                }
                slot(context.action(action, soon) {
                    when {
                        soon && p != null -> purchase(p)
                        !active -> openStore()
                        else -> { tab = 3; render() }
                    }
                }, AUTO)
            }
        }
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
        if (!detail) return@panel
        if (renew && p != null) btn(tr("续费套餐"), true) { purchase(p) }
        else if (!active || p == null) if (!remote.optBoolean("hide_store")) btn(tr(FCBrand.plans), true) { openStore() }
        if (p != null && active &&
            summary.optBoolean("reset", p.list("prices").any { it.optInt("months") == 0 }))
            btn(tr("重置流量")) { purchase(p, 0) }
        if (snapshot.optBoolean("can_advance"))
            btn(tr("提前开启新周期")) {
                val args = obj("period" to account.optLong("period"), "key" to key())
                confirm(tr("提前开启新周期？"), tr("当前周期会立即结束，剩余流量不会结转。")) {
                    call("advance", args) { refresh() }
                }
            }
    }
}

fun MainActivity.devices() {
    call("devices") { response ->
        sheet(tr("设备管理")) {
            response.list().forEach { d ->
                panel {
                    txt(d.optString("name"), 17, bold = true)
                    if (d.optBoolean("current")) txt(tr("当前设备"), 14, good, 4)
                    btn(tr("移除此设备"), danger = true) {
                        confirm(tr("移除设备？"), tr("该设备将被退出登录并失去连接权限。")) {
                            call("revoke", obj("id" to d.optString("id"))) {
                                if (d.optBoolean("current")) closeAccount()
                                else {
                                    modal?.dismiss()
                                    refresh()
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
