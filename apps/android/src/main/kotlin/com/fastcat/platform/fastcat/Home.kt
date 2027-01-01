package com.fastcat.platform.fastcat

import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.widget.*

internal fun Int.badgeText() = if (this > 99) "99+" else toString()

internal fun android.content.Context.unreadPill(root: Boolean) = label("", 11, Color.WHITE, true).apply {
    importantForAccessibility = android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO
    gravity = Gravity.CENTER
    elevation = context.dp(1).toFloat()
    minWidth = context.dp(18)
    minHeight = context.dp(18)
    includeFontPadding = false
    pad(4, 1)
    background = context.box(Color.parseColor(if (root) FCBrand.attention else FCBrand.brand), 30)
}

internal fun android.view.View.withUnread(count: Int, label: String, toolbar: Boolean = false): android.view.View {
    if (count <= 0) return this
    val button = this
    contentDescription = "$label, " + tr("{0} 条未读", count)
    val bubble = context.unreadPill(root = false).apply {
        text = count.badgeText()
        elevation += button.elevation
    }
    return FrameLayout(context).apply {
        val size = context.dp(FCLayout.touch)
        if (toolbar) {
            // Let wide counts grow on both sides of the same anchor.
            // A chat arrow has no toolbar padding and must stay in-bounds.
            clipChildren = false
            bubble.translationY = -context.dp(4).toFloat()
            bubble.addOnLayoutChangeListener { _, l, _, r, _, _, _, _, _ ->
                val extra = ((r - l - bubble.minWidth) / 2f).coerceIn(0f, context.dp(8).toFloat())
                bubble.translationX = if (layoutDirection == android.view.View.LAYOUT_DIRECTION_RTL) -extra else extra
            }
        }
        addView(button, FrameLayout.LayoutParams(size, size))
        addView(bubble, FrameLayout.LayoutParams(AUTO, AUTO, Gravity.END or Gravity.TOP))
    }
}

private fun LinearLayout.shortcut(title: String, icon: Int, count: Int = 0, standalone: Boolean = false, tap: () -> Unit) {
    val button = context.roundAction(title, icon, floating = standalone, click = tap)
    slot(button.withUnread(count, title, toolbar = true), context.dp(FCLayout.touch), context.dp(FCLayout.touch))
}

private fun MainActivity.versionLink(view: LinearLayout, tap: () -> Unit) {
    val update = remote.optJSONObject("update")
    view.row(top = 14) {
        gravity = Gravity.CENTER
        minimumHeight = dp(48)
        val label = tr("当前版本：V{0}", BuildConfig.VERSION_NAME)
        slot(context.label(label, 14, hint), AUTO)
        contentDescription = label
        if (update != null) {
            slot(Space(context), dp(6), 1)
            slot(context.unreadDot(), dp(7), dp(7))
            contentDescription = label + ", " + tr("发现新版本 {0}", update.optString("version"))
        }
        isFocusable = true
        setOnClickListener { tap() }
    }
}

private fun MainActivity.bindShortcuts(home: HomeStage) {
    val chatCount = unread.takeIf { features.optBoolean("support") }
    val counts = inboxUnread to chatCount
    if (home.badges == counts) return
    home.badges = counts
    with(home.shortcuts) {
        removeAllViews()
        shortcut(tr(FCBrand.inbox), R.drawable.ic_bell, inboxUnread) { accountMessages() }
        if (chatCount != null) shortcut(tr(FCBrand.support), R.drawable.ic_headset, chatCount) { chat() }
    }
}

internal fun MainActivity.renderUnread() {
    val root = host.getChildAt(0) as? RootBars ?: return
    root.navigation.showUnread(iconUnread)
    root.home?.let { bindShortcuts(it) }
}

fun MainActivity.render() = render("", "")

private fun MainActivity.hiddenTab(index: Int) =
    (index == 1 && remote.optBoolean("hide_store")) || (index == 2 && remote.optBoolean("hide_invite"))

internal fun MainActivity.selectRoot(index: Int) {
    if (!logged || mandatory || index !in 0..3 || index == tab || hiddenTab(index)) return
    tab = index
    render()
    scheduleTabRefresh()
}

private fun MainActivity.render(emailDraft: String, passwordDraft: String) {
    if (toolBack != null && logged && !mandatory && tab == 3) return
    toolBack = null
    toolTitle = null
    if (host !== rootHost) {
        host = rootHost
        val returning = logged && !mandatory && returningToParent
        pages.display(host, back = returning, motion = returning)
    }
    toolResume = null
    val bars = if (logged && !mandatory) host.getChildAt(0) as? RootBars else null
    if (bars == null) host.removeAllViews()
    if (!logged || mandatory) profileRoot = null
    if (mandatory) {
        showPage {
            val update = remote.part("update")
            txt(if (update.part("prompt").optString("title").isBlank()) tr("请更新快猫") else update.releaseTitle(),
                24, bold = true, top = 38)
            txt(remote.part("update").optString("notes"), 15, hint, 12)
            btn(if (ApkPrefetch.downloaded(update.optLong("build"))) tr("安装更新") else tr("下载更新"), true) { startDownload() }
            btn(tr("重新检查")) { checkUpdates(true) }
            if (connected) btn(tr("断开连接")) { toggle() }
            if (logged) btn(tr("退出登录"), danger = true) { logout() }
        }
        return
    }
    if (!logged) {
        showPage {
            gravity = Gravity.CENTER
            val toolbar = row { gravity = Gravity.START or Gravity.CENTER_VERTICAL }
            slot(
                ImageView(context).apply { setImageResource(R.drawable.fastcat_logo) },
                dp(60),
                dp(60),
                top = 20,
            )
            txt(tr("快猫"), 28, bold = true, top = 14, center = true)
            if (Core.lab) txt(tr("本地演练"), 14, hint, 4, center = true)
            val email = field(tr("邮箱"), MAIL, emailDraft.ifEmpty { savedLogin?.optString("email").orEmpty() })
            val password = field(tr("密码"), PASS, if (emailDraft.isEmpty()) savedLogin?.optString("password").orEmpty() else passwordDraft)
            val remember = CheckBox(context).apply {
                text = tr("记住账号和密码")
                setTextColor(ink)
                isChecked = savedLogin != null
                setOnCheckedChangeListener { _, enabled -> if (!enabled) forgetLogin() }
            }
            if (!Core.lab) slot(remember)
            if (savedLogin != null) email.addTextChangedListener(object : android.text.TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: android.text.Editable?) {
                    if (password.text.toString() == savedLogin?.optString("password")) password.setText("")
                }
            })
            val consent = agreement(this)
            val login = requestButton(tr("登录")) { button ->
                if (consent.isChecked) signIn(email.value, password.text.toString(), null, remember = remember.isChecked, progress = button)
            }
            login.isEnabled = false
            val legacy = if (!Core.lab && remote.optBoolean("legacy_login") && canContinueLegacy()) {
                val button = action(tr("使用本机旧版账号登录"), size = ActionSize.Regular) {
                    if (consent.isChecked) continueLegacyLogin(consent)
                }
                slot(button, top = 8)
                button.apply { isEnabled = false }
            } else null
            consent.setOnCheckedChangeListener { _, checked ->
                login.isEnabled = checked
                legacy?.isEnabled = checked
            }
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
                                            success(tr("验证码已发送"))
                                        }
                                    }
                                    input
                                } else null
                                val agreement = agreement(this)
                                val submit = requestButton(tr("注册并登录")) { button ->
                                    signIn(user.value, secret.text.toString(), invite.value, code?.value.orEmpty(), remember.isChecked, button)
                                }
                                submit.isEnabled = false
                                agreement.setOnCheckedChangeListener { _, checked -> submit.isEnabled = checked }
                            }
                        },
                        0,
                        AUTO,
                        1f,
                    )
                    slot(Space(context), dp(FCLayout.gap), 1)
                }
                slot(action(tr("忘记密码")) { verifyIdentity(true, email.value) }, 0, AUTO, 1f)
            }
            toolbar.shortcut(tr("语言"), R.drawable.ic_language, standalone = true) {
                InterfaceLanguage.choose(this@render) { render(email.text.toString(), password.text.toString()) }
            }
            remote.optJSONArray("sites")?.optString(0)?.takeIf { it.isNotBlank() }?.let { site ->
                toolbar.slot(Space(context), dp(8), 1)
                toolbar.slot(action(tr("官网")) { open(site) }, AUTO)
            }
            versionLink(this) { checkUpdates(true) }
        }
        return
    }
    if (hiddenTab(tab)) tab = 0
    val root = bars ?: profileRoot ?: RootBars(this, ::selectRoot)
    profileRoot = null
    val tabs = listOf(tr(FCBrand.home), tr(FCBrand.store), tr(FCBrand.invite), tr(FCBrand.account))
    root.navigation.show(tab, tabs, iconUnread, ::hiddenTab)
    if (tab == 0) {
        val controls = homeControls()
        val page = root.homePage(controls) { RootHome(this, controls) }
        bindShortcuts(page.stage)
        bindDashboard(page.stage)
        root.display(tab, page.scroll, page.header, page.stage)
    } else {
        val index = tab
        val page = root.list(index) { RootList(this, tabs[index]) }
        page.scroll.whenIdle {
            if (tab == index && logged && !mandatory && !isFinishing && !isDestroyed)
                bindList(page, tabs[index])
        }
        root.display(index, page.scroll, page.header)
    }
    if (bars == null) host.slot(root, FILL, FILL)
}

private fun MainActivity.bindList(page: RootList, title: String) {
    page.begin(overviewState, title)
    if (tab == 1) {
        val count = snapshot.list("coupons").count { it.isAvailableCoupon() }
        if (page.coupons != count) {
            page.coupons = count
            page.shortcuts.removeAllViews()
            page.shortcuts.shortcut(tr("优惠券"), R.drawable.ic_ticket, count) { coupons() }
        }
    }
    if (overviewState != OverviewState.Ready) {
        page.section(overviewState, overviewConnectionFailed) { overviewPlaceholder(this) }
        return
    }
    when (tab) {
        1 -> {
            val banner = storeAnnouncement?.takeUnless { it.optLong("ends") in 1..(System.currentTimeMillis() / 1000) }
            page.section(banner) { announcementBanner(this, true) }
            page.section(snapshot.optJSONArray("store"), snapshot.optJSONObject("planText"), snapshot.optJSONObject("planTextEN")) { store(this) }
        }
        2 -> invites(page)
        3 -> profile(page)
    }
}

private fun MainActivity.profile(page: RootList) {
    val email = account.optString("email")
    page.section(email, account.optString("avatar")) {
        panel {
            pad(16, 0)
            row {
                minimumHeight = dp(80)
                profilePicture(account.optString("avatar"), 52)
                slot(context.stack().apply {
                    pad(14, 0)
                    txt(tr("账号信息"), 17, bold = true)
                    txt(email, 15, hint, 3).apply {
                        if (resources.configuration.fontScale < 1.2f) {
                            maxLines = 1
                            ellipsize = android.text.TextUtils.TruncateAt.MIDDLE
                        }
                    }
                }, 0, AUTO, 1f)
            }
                .apply {
                    pad(0, 14)
                    slot(context.label("  ›", 20, hint), AUTO)
                    contentDescription = tr("账号信息") + " " + email
                    setOnLongClickListener { copy(tr("邮箱"), email, FCInteraction.email); true }
                    setOnClickListener { accountDetails() }
                }
        }
    }
    val plan = snapshot.list("store").firstOrNull { it.optString("plan") == account.optString("plan") }
    // Expiry and a same-day quota reset can pass without any new JSON.
    val now = System.currentTimeMillis() / 1000
    page.section(account, plan, snapshot.optJSONObject("summary"), snapshot.optBoolean("can_advance"),
        remote.optBoolean("hide_store"), java.time.LocalDate.now(), account.optLong("reset_at") > now,
        daysRemaining(account.optLong("expires"), now)) { membership(this) }
    val deviceCount = snapshot.optJSONArray("devices")?.length() ?: 0
    page.section(deviceCount, account.optInt("devices"), wallet.optLong("balance")) {
        txt(tr("我的服务"), 14, hint, 20)
        menuCard {
            menu(tr("订单记录"), icon = R.drawable.ic_article) { records("orders") }
            menu(
                tr("设备管理"),
                deviceCountText(deviceCount, account.optInt("devices")),
                R.drawable.device_monitor,
            ) { devices() }
            menu(tr("流量明细"), icon = R.drawable.ic_traffic) { trafficHistory() }
            menu(tr("钱包余额"), money(wallet.optLong("balance")), R.drawable.ic_wallet) { walletView() }
            menu(tr("使用文档"), icon = R.drawable.ic_book) { documents() }
            menu(tr("兑换礼品卡"), icon = R.drawable.ic_gift) { form("redeem") }
        }
        menuCard {
            menu(tr("工具设置"), icon = R.drawable.ic_settings) { tools() }
        }
    }
    page.section(remote.optJSONObject("update")) {
        versionLink(this) { aboutTools(fromProfile = true) }
    }
}

private fun MainActivity.agreement(body: LinearLayout): CheckBox {
    val privacy = remote.optString("privacy")
    val terms = remote.optString("terms")
    val valid = listOf(privacy, terms).all {
        val uri = android.net.Uri.parse(it)
        uri.scheme in listOf("http", "https") && !uri.host.isNullOrEmpty()
    }
    val check = body.slot(CheckBox(this).apply {
        text = tr("我已阅读并同意")
        setTextColor(ink)
        isEnabled = valid
    })
    body.row {
        slot(action(tr("隐私政策")) { open(privacy) }, 0, AUTO, 1f)
        slot(Space(context), dp(8), 1)
        slot(action(tr("服务条款")) { open(terms) }, 0, AUTO, 1f)
    }
    if (!valid) body.btn(tr("重新获取")) { checkUpdates(true) }
    return check
}

private fun MainActivity.signIn(
    email: String, password: String, invite: String?, code: String = "", remember: Boolean = false, progress: Button,
) {
    if (!email.contains("@") || password.isEmpty() || (invite != null && password.length < 10)) {
        fail("invalid_input")
        return
    }
    work({
        if (invite != null)
            Core.call("register", obj("email" to email, "password" to password, "invite" to invite, "code" to code))
        val credentials = obj("email" to email, "password" to password)
        val result = Core.call("login", credentials)
        if (runCatching { Core.rememberLogin(credentials.takeIf { remember && !Core.lab }) }.isFailure) {
            Core.forgetLogin()
        }
        result
    }, progress = progress) {
        savedLogin = null
        state = it
        restoreCounts()
        modal?.dismiss()
        refresh()
        watchInbox()
    }
}

fun MainActivity.logout() =
    confirm(tr("退出登录？"), tr("本机将断开连接。退出成功后释放设备名额。"), tr("退出登录")) {
        work({ Core.call("logout").also { savedLogin = Core.savedLogin() } }) { result ->
            closeAccount()
            if (result.optBoolean("logout_unconfirmed")) {
                notice(tr("本机已退出，暂未确认名额释放。可在官网或其他设备上移除本机。"))
            }
        }
    }

internal fun MainActivity.accountDetails() {
    memberForm(tr("账号信息")) {
        val email = account.optString("email")
        txt(email, 16, top = 4, bold = true).setTextIsSelectable(true)
        menu(tr("复制邮箱")) { copy(tr("邮箱"), email, FCInteraction.email) }
        menu(tr("更换头像")) { avatarSheet(account.optString("avatar")) }
        menu(tr("修改邮箱")) { verifyIdentity(false, "") }
        menu(tr("修改密码")) { form("password") }
        btn(tr("退出登录"), danger = true) { logout() }
        btn(tr("注销账户"), danger = true) { permanentClosure() }
    }
}

private fun MainActivity.planSummary(view: LinearLayout, expiry: Long, active: Boolean, days: Long,
    details: Boolean, plan: org.json.JSONObject) = with(view) {
    val now = System.currentTimeMillis() / 1000
    val date = day(expiry) + " " + android.text.format.DateFormat.getTimeFormat(context).format(java.util.Date(expiry * 1000))
    val warning = tone("#A15412", "#F8B968")
    val expires = if (expiry == 253402271999L) tr("长期有效")
        else if (active) tr("{0} 到期", date) + " · " + tr("剩余 {0} 天", days)
        else tr("套餐已到期") + " · " + date
    txt(expires, 13, if (!active) bad else if (days < 7) warning else ink, 4)
    val reset = plan.optLong("reset_at")
    if (active && reset > now && reset < expiry) {
        fun localDay(seconds: Long) = java.time.Instant.ofEpochSecond(seconds)
            .atZone(java.time.ZoneId.systemDefault()).toLocalDate()
        val left = java.time.temporal.ChronoUnit.DAYS.between(localDay(now), localDay(reset))
        txt(if (left == 0L) tr("今天重置流量") else tr("{0} 天后重置流量", left), 13, hint, 3)
    }
    val limit = plan.optLong("quota")
    val used = plan.optLong("used").coerceAtLeast(0L)
    val quota = quotaDisplay(limit, used)
    if (limit > 0) {
        val fraction = quota.usedPermille
        val tint = if (fraction == 1000) bad else if (fraction >= 900) warning else accent
        row(top = 5) {
            slot(ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
                max = 1000
                progress = fraction
                progressTintList = ColorStateList.valueOf(tint)
                contentDescription = tr("已用流量")
            }, 0, AUTO, 1f)
            slot(context.label("  " + (fraction / 10) + "%", 13, tint, true), AUTO)
        }
        txt(tr("已用流量 {0} / 总流量 {1}", traffic(used), traffic(limit)), 13,
            if (fraction >= 900) tint else ink, 2, bold = true)
    }
    if (details) {
        val left = if (limit > 0) tr("剩余流量") + " " + traffic(quota.left) + " · " else ""
        txt(left + plan.planBandwidth(), 13, hint, 5)
    } else if (overviewState == OverviewState.Ready) {
        isFocusable = true
        foreground = RippleDrawable(ColorStateList.valueOf(0x164566AE), null, context.box(Color.WHITE, PANEL_RADIUS_DP))
        setOnClickListener { if (!busy) refresh() }
    }
}

internal fun daysRemaining(expiry: Long, now: Long) = ((expiry - now).coerceAtLeast(0) + 86399) / 86400

fun MainActivity.membership(view: LinearLayout, showActions: Boolean = true) {
    val cached = !showActions && overviewState == OverviewState.Loading
    val plan = if (cached) homePreview?.plan ?: return else account
    val p = snapshot.list("store").firstOrNull { it.optString("plan") == plan.optString("plan") }
    val summary = snapshot.part("summary")
    val expiry = plan.optLong("expires")
    val now = System.currentTimeMillis() / 1000
    val days = summary.optLong("days", daysRemaining(expiry, now))
    val active = summary.optBoolean("active", expiry > now)
    val renew = p != null && summary.optBoolean("renew", active && p.optBoolean("renewable"))
    fun openStore() = selectRoot(1)
    val compact = !showActions && resources.configuration.screenHeightDp < 700
    view.panel(top = if (compact) 4 else if (showActions) 14 else 16) {
        if (!showActions) {
            minimumHeight = dp(if (compact) 102 else FCLayout.info)
            pad(16, if (compact) 7 else 10)
        }
        if (expiry <= 0) {
            txt(tr("尚未开通套餐"), 17, bold = true)
            if (!cached && !remote.optBoolean("hide_store")) btn(tr(FCBrand.plans), true) { openStore() }
            return@panel
        }
        val name = plan.localized("plan_name").ifBlank {
            p?.localized("name") ?: tr("当前套餐")
        }
        txt(name, if (showActions) 18 else 17, bold = true).apply {
            if (!showActions) {
                maxLines = 1
                ellipsize = android.text.TextUtils.TruncateAt.END
            }
        }
        planSummary(this, expiry, active, days, details = showActions, plan = plan)
        if (!showActions) {
            if (!cached && !active && !renew && !remote.optBoolean("hide_store")) btn(tr(FCBrand.plans), true) { openStore() }
            return@panel
        }
        val renewButton = if (renew) {
            context.requestAction(tr("续费套餐")) { purchase(p, progress = it) }
        } else null
        val advanceButton = if (snapshot.optBoolean("can_advance")) {
            context.action(tr("开启新周期"), primary = renewButton == null, size = ActionSize.Regular) {
                val args = obj("period" to account.optLong("period"), "key" to key())
                confirm(tr("提前开启新周期？"), tr("当前周期会立即结束，剩余流量不会结转。")) {
                    call("advance", args) { refresh() }
                }
            }
        } else null
        if (renewButton != null) actionPair(renewButton, advanceButton)
        else if (advanceButton != null) slot(advanceButton, top = 12)
        if (!active && !renew && !remote.optBoolean("hide_store")) {
            btn(tr(FCBrand.plans), true) { openStore() }
        }
    }
}
