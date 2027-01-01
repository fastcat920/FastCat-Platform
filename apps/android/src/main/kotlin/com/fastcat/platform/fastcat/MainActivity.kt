package com.fastcat.platform.fastcat

import android.app.Activity
import android.app.AlertDialog
import android.app.Dialog
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.view.*
import android.widget.*
import org.json.JSONObject

class MainActivity : Activity() {
    lateinit var host: LinearLayout
    internal val showsRootBar: Boolean get() = ::host.isInitialized && host.getChildAt(0) is RootBars
    internal lateinit var pages: DetailDeck
    internal lateinit var rootHost: LinearLayout

    internal fun newPageHost() = stack().apply {
        gravity = Gravity.TOP
        setBackgroundColor(surface)
        insetForSystemBars(window, this)
    }
    var remote = obj()
    var snapshot = obj()
    private var overviewFailed = false
    internal var overviewConnectionFailed = false
        private set
    internal val overviewState get() = resolveOverviewState(snapshot.optJSONObject("account") != null, overviewFailed)
    var connectionBase = 0L
    var state = obj()
        set(value) {
            if (value.optBoolean("connected") && !field.optBoolean("connected"))
                connectionBase = android.os.SystemClock.elapsedRealtime()
            field = value
        }
    private var reopenPage: ProfilePage? = null
    var profilePage = ProfilePage.TOOLS
    var toolBack: (() -> Unit)? = null
    internal var toolTitle: String? = null
        set(value) {
            if (field != value) feedback.clear()
            field = value
        }
    // At most one signed-in root is retained while a profile detail covers it.
    internal var profileRoot: RootBars? = null
    internal var returningToParent = false
    var toolResume: (() -> Unit)? = null
    internal var checkRouteChanged: (() -> Unit)? = null
    var tab = 0
        set(value) {
            if (value != field) feedback.clear()
            field = value
        }
    var switching = false
    var connecting = false
    var selected = ""
    var group = ""
    var unifiedRewards = false
    var storeAnnouncement: JSONObject? = null
    internal var homePreview: HomePreview? = null
    internal val previewWriter = HomePreviewWriter(this)
    var homeNews = emptyList<JSONObject>()
    var homeIndex = 0
    val homePreviews = android.util.LruCache<String, String>(5)
    internal val previewWaiters = mutableMapOf<String, MutableList<java.lang.ref.WeakReference<TextView>>>()
    var announcement: JSONObject? = null
    var announcementVersion = ""
    var alertClaim = ""
    var alertUnread = 0
    internal var homeSampleVersion = ""
    internal var homeSamples = obj()
    internal var messageUnread: Int? = null
    internal var alertLatest = 0L
    internal var inboxSync: (() -> Unit)? = null
    val inboxUnread get() = alertUnread + if (unifiedRewards) 0 else snapshot.part("marketing").optInt("unread")
    internal var activeChat: (() -> Boolean)? = null
        set(value) {
            field = value
            if (foreground) MobileAlerts.readingChat = value != null
        }
    internal val menuCache = MenuCache<JSONObject>()
    var alertSession = 0
    internal var savedLogin: JSONObject? = null
    internal fun forgetLogin() {
        savedLogin = null
        Core.forgetLogin()
    }
    private val counts by lazy { getSharedPreferences("unread-v1", MODE_PRIVATE) }
    private var scope = ""
    internal val iconUnread get() = tabUnread(0, inboxUnread, if (features.optBoolean("support")) unread else 0)
    internal var chatCountReady = false
    internal var inboxCountReady = false
    internal fun syncIcon() {
        if (logged && inboxCountReady && (chatCountReady || !features.optBoolean("support"))) {
            MobileAlerts.badge(applicationContext, iconUnread)
        }
    }
    internal fun cacheCounts() {
        syncIcon()
        if (!logged || scope.isEmpty()) return
        counts.edit().putString("scope", scope).putInt("chat", unread).putInt("alerts", alertUnread)
            .putBoolean("unified", unifiedRewards).apply()
    }
    internal fun restoreCounts() {
        chatCountReady = false
        inboxCountReady = false
        scope = state.optString("unreadScope")
        restartPresence()
        if (scope.isEmpty() || counts.getString("scope", "") != scope) return
        unread = counts.getInt("chat", 0)
        alertUnread = counts.getInt("alerts", 0)
        unifiedRewards = counts.getBoolean("unified", false)
    }
    private var listening = false
    private var feedEpoch = 0
    private fun stopInbox() {
        feedEpoch++
        if (listening) Core.stopChat()
        listening = false
    }
    internal fun watchInbox() {
        if (listening || !foreground || !logged || !features.optBoolean("support") || mandatory || testing) return
        listening = true
        val epoch = ++feedEpoch
        fun refreshInbox() {
            if (epoch != feedEpoch || isDestroyed) return
            if (!foreground || !logged || mandatory || !features.optBoolean("support")) {
                stopInbox()
                return
            }
            if (activeChat?.invoke() != true) {
                Core.worker.execute {
                    val n = runCatching { Core.call("supportStatus").optInt("unread") }.getOrNull()
                    Core.main.post {
                        if (epoch == feedEpoch && n != null && logged && activeChat == null) {
                            chatCountReady = true
                            if (unread == n) {
                                syncIcon()
                                return@post
                            }
                            unread = n
                            cacheCounts()
                            if (foreground) renderUnread()
                        }
                    }
                }
            }
            Core.waitForChat(activeChat != null) { signal ->
                if (epoch == feedEpoch) Core.main.postDelayed({ refreshInbox() }, if (signal) 80L else 3000L)
            }
        }
        refreshInbox()
    }
    var alertPolling = false
    var unread = 0
    val logged
        get() = state.optBoolean("logged")

    val connected
        get() = state.optBoolean("connected")

    val account
        get() = snapshot.part("account")

    val wallet
        get() = snapshot.part("wallet")

    val network
        get() = snapshot.part("network")

    val features
        get() = remote.part("features")

    var modal: Dialog? = null
        set(value) {
            if (value != null && field !== value) feedback.clear()
            field = value
        }
    var download: Dialog? = null
    var pendingInstall: JSONObject? = null
    var photoHandler: ((Uri) -> Unit)? = null
    var busy = false
    var foreground = false
    var testing = false
    var receivedGrant = false
    private var vpnPending: (() -> Unit)? = null
    private var sequence = 0
    private var tabOverview = TabOverview()
    private var polling = false
    private var updateDialog: AlertDialog? = null
    private var syncingLines = false
    private var refreshOnResume = false
    var rebuildLines: (() -> Unit)? = null
    private var initialized = false

    private var allowAuto = false

    override fun attachBaseContext(base: android.content.Context) {
        super.attachBaseContext(base.clientAppearance())
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        val page = savedInstanceState?.getString("profilePage")
        reopenPage = ProfilePage.entries.firstOrNull { it.name == page }
        if (reopenPage != null) tab = 3
        allowAuto = savedInstanceState == null && intent.action == Intent.ACTION_MAIN
        super.onCreate(savedInstanceState)
        InterfaceLanguage.load(this)
        if (Build.VERSION.SDK_INT < 30) {
            @Suppress("DEPRECATION")
            window.decorView.systemUiVisibility =
                if (dark) 0
                else
                    View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
        }
        val systemColor = if (Build.VERSION.SDK_INT >= 30) android.graphics.Color.TRANSPARENT else surface
        @Suppress("DEPRECATION")
        window.statusBarColor = systemColor
        @Suppress("DEPRECATION")
        window.navigationBarColor = systemColor
        rootHost = newPageHost()
        host = rootHost
        pages = DetailDeck(this).apply {
            setBackgroundColor(surface)
            canGoBack = { toolBack != null && !busy && logged && !mandatory }
            navigateBack = { toolBack?.invoke() }
            display(rootHost, motion = false)
        }
        setContentView(pages)
        if (Build.VERSION.SDK_INT >= 34) pages.predictive(onBackInvokedDispatcher, ::back)
        else if (Build.VERSION.SDK_INT >= 33)
            onBackInvokedDispatcher.registerOnBackInvokedCallback(0) { back() }
        startClient()
    }

    private fun back() {
        if (toolBack != null) { pages.back(); return }
        if (tab != 0 && logged) {
            selectRoot(0)
        } else moveTaskToBack(true)
    }

    @Deprecated("Android 12 and below")
    override fun onBackPressed() {
        back()
    }

    private fun startClient() {
        host.removeAllViews()
        val preparing = host.slot(txtCentered(tr("正在准备快猫…")), FILL, FILL)
        // Let the platform launch screen hand off directly to the restored
        // route. Don't keep it waiting on a slow configuration bootstrap.
        val deadline = SystemClock.uptimeMillis() + 400
        host.viewTreeObserver.addOnPreDrawListener(object : ViewTreeObserver.OnPreDrawListener {
            override fun onPreDraw(): Boolean {
                if (preparing.parent === host && SystemClock.uptimeMillis() < deadline) return false
                host.viewTreeObserver.removeOnPreDrawListener(this)
                return true
            }
        })
        var preview: HomePreview? = null
        work(
            {
                val initial = Core.start(applicationContext)
                if (!initial.optBoolean("logged")) savedLogin = Core.savedLogin()
                else preview = Core.loadHomePreview(initial)
                initial
            },
            error = { code ->
                host.removeAllViews()
                host.slot(
                    stack().apply {
                        pad(26)
                        txt(tr("暂时无法启动"), 22, bold = true, center = true)
                        txt(failText(code), 15, hint, 10, center = true)
                        btn(tr("重新获取"), primary = true) { startClient() }
                    },
                    FILL,
                    FILL,
                )
            },
        ) {
            state = it
            remote = it.part("remote")
            homePreview = preview
            restoreCounts()
            selected = it.optString("preferred_line")
            group = it.optString("preferred_group")
            initialized = true
            testing = BuildConfig.DEBUG && Core.lab && intent.hasExtra("fcp_test")
            if (testing) {
                exercise(intent.getStringExtra("fcp_test") == "resume")
            } else {
                if (!logged || mandatory) render() else refresh {
                    val page = reopenPage
                    reopenPage = null
                    if (tab == 3) {
                        when (page) {
                            ProfilePage.DOCUMENTS -> documents()
                            ProfilePage.TRAFFIC -> trafficHistory()
                            ProfilePage.ABOUT -> aboutTools(fromProfile = true)
                            ProfilePage.PREFERENCES -> preferences()
                            ProfilePage.TOOLS -> tools()
                            null -> Unit
                        }
                    }
                    if (allowAuto && foreground && !connected && !Core.lab && modal == null) {
                        allowAuto = false
                        call("tools") { prefs ->
                            if (prefs.optBoolean("auto") && !connected && foreground && !mandatory && !Tunnel.running) toggle()
                        }
                    }
                }
                // Queue the initial overview before optional support and update requests.
                watchInbox()
                checkUpdates(false)
            }
        }
    }

    private fun txtCentered(s: String) = label(s, 16, hint).apply { gravity = Gravity.CENTER }

    val mandatory
        get() = remote.part("update").optBoolean("required")

    private val feedback = MemberFeedback(this)
    fun notice(text: String) = feedback.show(text)
    fun success(text: String) = feedback.show(text, success = true)

    fun fail(code: String) {
        if (code == "unauthorized" && logged && Core.engine?.savedSession().isNullOrEmpty()) {
            closeAccount()
        }
        feedback.show(failText(code), error = true)
    }

    override fun onNewIntent(newIntent: Intent) {
        super.onNewIntent(newIntent)
        setIntent(newIntent)
        openAlert()
    }

    override fun onRequestPermissionsResult(code:Int,permissions:Array<out String>,results:IntArray){
        super.onRequestPermissionsResult(code,permissions,results)
        if(code==noticePermission && logged){
            if(results.firstOrNull()==android.content.pm.PackageManager.PERMISSION_GRANTED)
                MobileAlerts.choice(this,true)
            else notice(tr("系统通知未授权"))
        }
    }

    fun closeAccount() {
        Core.main.removeCallbacks(deviceHeartbeat)
        feedback.clear()
        stopInbox()
        scope = ""
        counts.edit().clear().apply()
        alertSession++
        menuCache.clear()
        tabOverview = TabOverview()
        Core.main.removeCallbacks(refreshTab)
        activeChat = null
        storeAnnouncement = null
        previewWriter.clear()
        homePreview = null
        homePreviews.evictAll()
        previewWaiters.clear()
        homeNews = emptyList()
        homeIndex = 0
        announcement = null
        announcementVersion = ""
        alertClaim = ""
        alertUnread = 0
        messageUnread = null
        homeSampleVersion = ""
        homeSamples = obj()
        alertLatest = 0L
        inboxSync = null
        unifiedRewards = false
        MobileAlerts.clear(applicationContext)
        intent.action = null
        modal?.dismiss()
        snapshot = obj()
        overviewFailed = false
        refreshOnResume = false
        state = obj()
        tab = 0
        selected = ""
        group = ""
        unread = 0
        render()
    }

    fun work(
        block: () -> JSONObject,
        error: (String) -> Unit = ::fail,
        progress: Button? = null,
        done: (JSONObject) -> Unit,
    ) {
        if (busy || isFinishing || isDestroyed) return
        busy = true
        val button = progress as? ActionButton
        button?.pending(true)
        val issued = ++sequence
        Core.worker.execute {
            val reply = runCatching(block)
            Core.main.post {
                button?.pending(false)
                if (issued != sequence || isDestroyed || isFinishing) return@post
                busy = false
                reply.fold(done) { error((it as? Failure)?.code ?: "unavailable") }
                // A notification may arrive while startup or another foreground operation is busy.
                if (initialized && !busy) openAlert()
                if (refreshOnResume) syncLines()
            }
        }
    }

    fun call(op: String, args: JSONObject = obj(), done: (JSONObject) -> Unit) =
        work({ Core.call(op, args) }, done = done)

    private fun fetchOverview(): JSONObject = Core.call("overview").also {
        if (it.optJSONObject("account") == null) throw Failure("unavailable")
    }

    fun refresh(done: (() -> Unit)? = null) {
        if (!logged || busy) return
        if (overviewState != OverviewState.Ready) {
            overviewFailed = false
            render()
        }
        work({ fetchOverview().put("status", Core.call("status")) }, error = { code ->
            overviewConnectionFailed = code in setOf("unavailable", "timeout", "offline", "config_unavailable")
            fail(code)
            if (logged && overviewState != OverviewState.Ready) {
                overviewFailed = true
                render()
            }
        }) {
            tabOverview.refreshed(SystemClock.elapsedRealtime())
            snapshot = it
            applyStatus(it.getJSONObject("status"))
            previewWriter.planReceived()
            syncIcon()
            reconcileLines()
            render()
            done?.invoke()
            syncAlerts()
        }
    }

    // A burst of taps is one read at most. Checkout, VPN actions, account
    // changes and explicit reloads take precedence over this optional read.
    internal fun scheduleTabRefresh() {
        Core.main.removeCallbacks(refreshTab)
        Core.main.postDelayed(refreshTab, 250L)
    }

    private fun canRefreshTab() = foreground && logged && !busy && !mandatory &&
        !isDestroyed && !isFinishing && modal == null && toolBack == null

    private val refreshTab = Runnable {
        val gate = tabOverview
        if (!canRefreshTab() || !gate.begin(SystemClock.elapsedRealtime())) return@Runnable
        val issued = sequence
        val version = network.optString("version")
        Core.worker.execute {
            val result = runCatching { fetchOverview() }
            Core.main.post {
                if (gate !== tabOverview) return@post
                val current = issued == sequence && canRefreshTab()
                val fresh = result.getOrNull()
                val accept = current && fresh != null && network.optString("version") == version
                gate.finish(SystemClock.elapsedRealtime(), accept)
                if (accept) {
                    snapshot = fresh
                    overviewFailed = false
                    previewWriter.planReceived()
                    reconcileLines()
                    syncIcon()
                    render()
                } else if (current && (result.exceptionOrNull() as? Failure)?.code == "unauthorized") {
                    fail("unauthorized")
                }
            }
        }
    }

    fun applyStatus(next: JSONObject) {
        state = next
        selected = next.optString("preferred_line")
        group = next.optString("preferred_group")
        checkRouteChanged?.invoke()
    }

    private fun reconcileLines() {
        // Never clear a missing fixed selection or empty group. The core
        // handles legacy group IDs and restores saved preferences on restart.
        rebuildLines?.invoke()
    }

    fun applyLines(fresh: JSONObject) {
        snapshot.put("network", fresh)
        reconcileLines()
        if (tab == 0) render()
    }

    // Run on the serial SDK worker without putting the page or its forms
    // into a loading state. A newer user operation always wins.
    private fun syncLines() {
        if (!initialized || !logged || !foreground || testing || mandatory || busy || syncingLines)
            return
        val version = network.optString("version")
        val offers = snapshot.part("marketing").optString("version")
        val force = refreshOnResume
        val previousLine = selected
        val previousGroup = group
        val issued = sequence
        refreshOnResume = false
        syncingLines = true
        Core.worker.execute {
            val result = runCatching {
                Core.call("networkSync", obj("version" to version, "force" to force, "line" to previousLine, "group" to previousGroup))
                    .put("status", Core.call("status"))
            }
            Core.main.post {
                syncingLines = false
                if (!logged || isDestroyed || isFinishing) return@post
                if (issued == sequence && !busy && foreground && !mandatory) {
                    result.onSuccess { delta ->
                        if (delta.optBoolean("changed") && network.optString("version") == version) {
                            val status = delta.getJSONObject("status")
                            if (!delta.optBoolean("reset_selection") && (status.optBoolean("connected") || !connected)) applyStatus(status)
                            if (delta.optBoolean("reset_selection") && selected == previousLine && group == previousGroup) {
                                selected = ""
                                group = ""
                                state.put("preferred_line", "").put("preferred_group", "").put("preferred_name", "")
                            }
                            applyLines(delta.part("network"))
                        }
                    }.onFailure {
                        if ((it as? Failure)?.code == "unauthorized") fail("unauthorized")
                    }
                }
                if (refreshOnResume) syncLines()
            }
            // Offer checks cannot cancel a network update or overwrite an open checkout.
            if (offers.isNotBlank()) {
                val changed = runCatching {
                    Core.call("marketingSync", obj("version" to offers, "force" to force)).optBoolean("changed")
                }.getOrDefault(false)
                if (changed) Core.main.post {
                    if (issued == sequence && logged && foreground && !busy && !mandatory &&
                        !isDestroyed && !isFinishing && modal == null &&
                        offers == snapshot.part("marketing").optString("version")) refresh()
                }
            }
        }
    }

    fun showPage(build: LinearLayout.() -> Unit) {
        host.slot(ScrollView(this).apply {
            populatePage(false, build)
            memberEdges()
        }, FILL, 0, 1f)
    }

    internal fun rootScroll(fill: Boolean, build: LinearLayout.() -> Unit): RootScroll =
        RootScroll(this).apply { populatePage(fill, build) }

    private fun ScrollView.populatePage(fill: Boolean, build: LinearLayout.() -> Unit) {
        isFillViewport = true
        isVerticalScrollBarEnabled = false
        val frame = FrameLayout(context)
        val column =
            stack().apply {
                pad(16, if (fill) HOME_PADDING else 8)
                build()
            }
        frame.addView(
            column,
            FrameLayout.LayoutParams(
                if (logged && tab == 1 && !mandatory) FILL else minOf(resources.displayMetrics.widthPixels, dp(620)),
                if (fill) FILL else AUTO,
                Gravity.CENTER_HORIZONTAL,
            ),
        )
        addView(frame)
    }

    fun sheet(
        title: String,
        build: LinearLayout.() -> Unit,
    ): Dialog {
        modal?.dismiss()
        rebuildLines = null
        val d = Dialog(this).apply { requestWindowFeature(Window.FEATURE_NO_TITLE) }
        val pane =
            stack().apply {
                pad(20, 18)
            }
        pane.row {
            slot(label(title, 20, ink, true), 0, AUTO, 1f)
            slot(action(tr("关闭")) { d.dismiss() }, AUTO)
        }
        pane.slot(
            ScrollView(this).apply {
                isFillViewport = false
                addView(
                    stack().apply {
                        pad(0, 10)
                        build()
                    }
                )
            },
            FILL,
            AUTO,
            1f,
        )
        d.setContentView(pane)
        d.window?.apply {
            sheetSurface(this@MainActivity)
            setGravity(Gravity.BOTTOM)
            setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
            attributes =
                attributes.apply {
                    dimAmount = 0.38f
                    y = dp(12)
                }
        }
        d.setOnDismissListener {
            if (modal === d) {
                modal = null
                rebuildLines = null
                photoHandler = null
            }
        }
        d.show()
        val dm = resources.displayMetrics
        d.window?.setLayout(minOf(dm.widthPixels - dp(20), dp(560)), AUTO)
        pane.post {
            val limit = (dm.heightPixels * 0.89f).toInt()
            if (pane.height > limit)
                d.window?.setLayout(minOf(dm.widthPixels - dp(20), dp(560)), limit)
        }
        modal = d
        return d
    }

    fun confirm(title: String, body: String, action: String = tr("确认"), yes: () -> Unit) {
        AlertDialog.Builder(this)
            .setTitle(title)
            .setMessage(body)
            .setPositiveButton(action) { _, _ -> yes() }
            .setNegativeButton(tr("取消"), null)
            .show()
    }

    fun open(url: String) {
        val uri = Uri.parse(url)
        if (uri.scheme != "https" || uri.host == null || uri.userInfo != null) return
        runCatching {
                startActivity(
                    Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE)
                )
            }
            .onFailure { notice(tr("没有可用的浏览器")) }
    }

    fun copy(label: String, s: String, confirmation: String = FCInteraction.copied) {
        // Do not read back clipboard contents. Android 13+ may additionally show its own preview.
        val copied = s.isNotBlank() && runCatching {
            getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, s))
        }.isSuccess
        if (copied) success(tr(confirmation)) else feedback.show(tr(FCInteraction.failed), error = true)
    }

    fun showPrefetchedUpdate() {
        if (!initialized || !foreground || isDestroyed || isFinishing || download != null) return
        if (!ApkPrefetch.downloaded(remote.part("update").optLong("build"))) return
        if (mandatory) {
            render()
        } else {
            updateDialog?.getButton(AlertDialog.BUTTON_POSITIVE)?.text = tr("安装更新")
        }
    }

    fun updatePrompt() {
        val v = remote.optJSONObject("update") ?: return
        if (!foreground || isDestroyed || isFinishing) return
        if (download?.isShowing == true || updateDialog?.isShowing == true) return
        val build = v.optLong("build")
        val policy = v.part("prompt")
        Core.offered = build
        Core.offeredAt = System.currentTimeMillis()
        fun mute(op: String) {
            ApkPrefetch.stop()
            Core.worker.execute {
                runCatching { Core.call(op, obj("build" to build)) }
                    .onSuccess { state -> Core.main.post { if (!isDestroyed) remote = state } }
            }
        }
        val notes = v.optString("notes")
        val recommended = !mandatory && policy.optString("mode") == "recommended"
        updateDialog = AlertDialog.Builder(this)
            .setTitle(v.releaseTitle())
            .setMessage(if (recommended) tr("推荐更新") + "\n\n" + notes else notes)
            .setPositiveButton(if (ApkPrefetch.downloaded(build)) tr("安装更新") else tr("下载更新")) { _, _ -> startDownload(v) }
            .setNegativeButton(if (mandatory) tr("重新检查") else tr("稍后更新")) { _, _ ->
                if (mandatory) checkUpdates(true) else mute("updateLater")
            }
            .apply {
                if (!mandatory) {
                    if (policy.optBoolean("ignore", true))
                        setNeutralButton(tr("忽略此版本")) { _, _ -> mute("updateIgnore") }
                    setOnCancelListener { mute("updateLater") }
                }
            }
            .setOnDismissListener { updateDialog = null }
            .show()
    }

    private var pendingCheck = false
    fun checkUpdates(manual: Boolean) {
        if (!initialized || testing) return
        if (polling) {
            if (manual) pendingCheck = true
            return
        }
        polling = true
        Core.worker.execute {
            val result = runCatching { Core.call(if (manual) "remote" else "foreground") }
            Core.main.post {
                polling = false
                if (isDestroyed || isFinishing) return@post
                if (pendingCheck) {
                    pendingCheck = false
                    checkUpdates(true)
                    return@post
                }
                val previousFeatures = features.toString()
                val hideStore = remote.optBoolean("hide_store")
                val hideInvite = remote.optBoolean("hide_invite")
                val wasMandatory = mandatory
                val wasSupport = features.optBoolean("support")
                val before = remote.optLong("revision")
                val releases = remote.optLong("update_revision")
                result.getOrNull()?.let { remote = it }
                if (previousFeatures != features.toString() || hideStore != remote.optBoolean("hide_store") ||
                    hideInvite != remote.optBoolean("hide_invite") || remote.optLong("revision") != before ||
                    releases != remote.optLong("update_revision")) {
                    updateDialog?.dismiss()
                    if (mandatory || (wasSupport && !features.optBoolean("support"))) modal?.dismiss()
                    if (wasMandatory && !mandatory && logged && !busy && overviewState == OverviewState.Loading)
                        refresh()
                    else render()
                }
                if (foreground && result.isSuccess && download == null) ApkPrefetch.check(this, remote)
                if (manual && result.isFailure)
                    fail((result.exceptionOrNull() as? Failure)?.code ?: "config_unavailable")
                else if (remote.has("update") && !remote.isNull("update")) {
                    val update = remote.part("update")
                    val hours = update.part("prompt").optLong("reminder_hours", 24L).coerceIn(1L, 720L)
                    val due = Core.offered != update.optLong("build") ||
                        System.currentTimeMillis() - Core.offeredAt >= hours * 3_600_000L
                    if (!mandatory && (manual || (remote.optBoolean("remind") && due && modal == null))) updatePrompt()
                } else if (manual) success(tr("已是最新版本"))
            }
        }
    }

    private val poll =
        object : Runnable {
            override fun run() {
                if (!foreground) return
                Core.main.postDelayed(this, 15000)
                if (!initialized || testing || busy) return
                // The engine applies the same refresh interval as every other host.
                checkUpdates(false)
                if (overviewState == OverviewState.Failed) scheduleTabRefresh()
                syncLines()
                watchInbox()
                syncAlerts()
                val issued = sequence
                if (logged)
                    Core.worker.execute {
                        val r = runCatching { Core.call("health") }
                        Core.main.post {
                            if (!foreground || !logged || busy || isDestroyed || issued != sequence) return@post
                            val next = r.getOrNull()
                            val lost = connected && next?.optBoolean("connected") != true
                            val redraw = connected != next?.optBoolean("connected") ||
                                state.optString("name") != next?.optString("name") ||
                                state.optString("route_mode") != next?.optString("route_mode") ||
                                state.optBoolean("recovering") != next?.optBoolean("recovering")
                            if (next != null) applyStatus(next) else state.put("connected", false)
                            if (redraw) render()
                            val failure = (r.exceptionOrNull() as? Failure)?.code ?: Core.tunnelFailure
                            if (lost && modal == null && !mandatory)
                                routeError(failure ?: "unavailable")
                        }
                    }
            }
        }

    private val deviceHeartbeat = object : Runnable {
        override fun run() {
            if (!foreground || !logged || scope.isEmpty() || isDestroyed || isFinishing) return
            Core.reportPresence(scope, true)
            Core.main.postDelayed(this, 60_000)
        }
    }

    private fun restartPresence() {
        Core.main.removeCallbacks(deviceHeartbeat)
        deviceHeartbeat.run()
    }

    override fun onResume() {
        super.onResume()
        MobileAlerts.appInForeground = true
        foreground = true
        restartPresence()
        MobileAlerts.readingChat = activeChat != null
        toolResume?.invoke()
        UpdateResult.active = java.lang.ref.WeakReference(this)
        showPrefetchedUpdate()
        if (initialized) {
            checkUpdates(false)
            watchInbox()
            openAlert()
        }
        refreshOnResume = initialized && logged
        if (refreshOnResume && overviewState == OverviewState.Failed) scheduleTabRefresh()
        if (refreshOnResume) syncLines()
        syncAlerts()
        Core.main.removeCallbacks(poll)
        Core.main.postDelayed(poll, 5000)
    }

    override fun onSaveInstanceState(out: Bundle) {
        if (toolBack != null) out.putString("profilePage", profilePage.name)
        super.onSaveInstanceState(out)
    }

    override fun onPause() {
        foreground = false
        MobileAlerts.appInForeground = false
        Core.main.removeCallbacks(deviceHeartbeat)
        if (logged) Core.reportPresence(scope, false)
        MobileAlerts.readingChat = false
        Core.main.removeCallbacks(refreshTab)
        stopInbox()
        Core.main.removeCallbacks(poll)
        super.onPause()
    }

    override fun onDestroy() {
        Core.main.removeCallbacks(deviceHeartbeat)
        feedback.clear()
        profileRoot = null
        menuCache.clear()
        previewWriter.clear()
        sequence++
        Core.main.removeCallbacks(refreshTab)
        if (UpdateResult.active?.get() === this) UpdateResult.active = null
        updateDialog?.dismiss()
        download?.dismiss()
        modal?.dismiss()
        Core.main.removeCallbacks(poll)
        super.onDestroy()
    }

    fun toggle() = connectApps(null, null)

    fun connectApps(proposal: AppScope?, applied: ((Boolean) -> Unit)?) {
        if (busy || vpnPending != null || Core.pending != null) return
        if (connected) {
            call("disconnect") {
                state = it
                render()
            }
            return
        }
        if (Tunnel.running) {
            notice(tr("正在断开，请稍候"))
            return
        }
        val start: () -> Unit = {
            sequence++
            Core.tunnelFailure = null
            val apps = proposal ?: appScope()
            val args = obj("mode" to "vpn", "line" to selected, "group" to group,
                "onlySelected" to apps.only, "exclude" to org.json.JSONArray(apps.ids))
            busy = true
            connecting = true
            if (tab == 0) render()
            Core.pending = { message ->
                Core.main.post {
                    applied?.invoke(runCatching { !JSONObject(message).has("error") }.getOrDefault(false))
                    if (!isDestroyed && !isFinishing) {
                        connecting = false
                        busy = false
                        runCatching { Core.read(message) }
                            .onSuccess {
                                applyStatus(it)
                                render()
                            }
                            .onFailure { render(); routeError((it as? Failure)?.code ?: "unavailable") }
                    }
                }
            }
            try {
                startForegroundService(
                    Intent(this, Tunnel::class.java).putExtra("connection", args.toString())
                )
            } catch (_: Exception) {
                Core.pending?.invoke(Core.unavailable)
                Core.pending = null
            }
        }
        val approval = VpnService.prepare(this)
        if (approval == null) start()
        else if (proposal != null) notice(tr("重连失败，保留原排除设置"))
        else {
            vpnPending = start
            startActivityForResult(approval, 812)
        }
    }

    @Deprecated("Platform activity results")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        when (requestCode) {
            812 -> {
                val start = vpnPending
                vpnPending = null
                if (resultCode == RESULT_OK) start?.invoke() else fail("permission_denied")
            }
            815 -> resumeInstall()
            813 -> if (resultCode == RESULT_OK) data?.getStringExtra("code")?.let { inspect(it) }
            814 -> if (resultCode == RESULT_OK) data?.data?.let { photoHandler?.invoke(it) }
            else -> super.onActivityResult(requestCode, resultCode, data)
        }
    }
}
