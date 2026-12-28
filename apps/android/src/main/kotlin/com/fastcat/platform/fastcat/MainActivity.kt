package com.fastcat.platform.fastcat

import android.app.Activity
import android.app.AlertDialog
import android.app.Dialog
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.view.*
import android.widget.*
import org.json.JSONObject

class MainActivity : Activity() {
    lateinit var host: LinearLayout
    private lateinit var busyBar: ProgressBar
    var remote = obj()
    var snapshot = obj()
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
    var toolResume: (() -> Unit)? = null
    var tab = 0
    var switching = false
    var selected = ""
    var group = ""
    var unifiedRewards = false
    var storeAnnouncement: JSONObject? = null
    var announcement: JSONObject? = null
    var announcementVersion = ""
    var alertClaim = ""
    internal var tabCounts = TabCounts()
    var alertUnread = 0
    val inboxUnread get() = alertUnread + if (unifiedRewards) 0 else snapshot.part("marketing").optInt("unread")
    internal var activeChat: (() -> Boolean)? = null
    var alertSession = 0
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
    var download: Dialog? = null
    var pendingInstall: JSONObject? = null
    var photoHandler: ((Uri) -> Unit)? = null
    var busy = false
    var foreground = false
    var testing = false
    var receivedGrant = false
    private var vpnPending: (() -> Unit)? = null
    private var sequence = 0
    private var polling = false
    private var updateDialog: AlertDialog? = null
    private var syncingLines = false
    private var refreshOnResume = false
    var rebuildLines: (() -> Unit)? = null
    private var initialized = false

    private var allowAuto = false

    override fun attachBaseContext(base: android.content.Context) {
        val mode = base.getSharedPreferences("interface", 0).getInt("theme", 0)
        val config = android.content.res.Configuration(base.resources.configuration)
        if (mode in 1..2) config.uiMode = (config.uiMode and 0x30.inv()) or (mode shl 4)
        super.attachBaseContext(if (mode in 1..2) base.createConfigurationContext(config) else base)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        val page = savedInstanceState?.getString("profilePage")
        reopenPage = ProfilePage.entries.firstOrNull { it.name == page }
        if (reopenPage != null) tab = 3
        allowAuto = savedInstanceState == null && intent.action == Intent.ACTION_MAIN
        super.onCreate(savedInstanceState)
        InterfaceLanguage.load(this)
        if (Build.VERSION.SDK_INT >= 30) window.setDecorFitsSystemWindows(false)
        else {
            @Suppress("DEPRECATION")
            window.decorView.systemUiVisibility =
                if (dark) 0
                else
                    View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
        }
        @Suppress("DEPRECATION")
        window.statusBarColor = surface
        @Suppress("DEPRECATION")
        window.navigationBarColor = surface
        val root =
            FrameLayout(this).apply {
                setBackgroundColor(surface)
                if (Build.VERSION.SDK_INT >= 30)
                    setOnApplyWindowInsetsListener { v, i ->
                        val edge =
                            i.getInsets(
                                WindowInsets.Type.systemBars() or
                                    WindowInsets.Type.displayCutout() or
                                    WindowInsets.Type.ime()
                            )
                        v.setPadding(edge.left, edge.top, edge.right, edge.bottom)
                        WindowInsets.CONSUMED
                    }
            }
        host = stack().apply { gravity = Gravity.TOP }
        root.addView(host, FrameLayout.LayoutParams(FILL, FILL))
        busyBar =
            ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
                isIndeterminate = true
                visibility = View.GONE
            }
        root.addView(busyBar, FrameLayout.LayoutParams(FILL, dp(5), Gravity.TOP))
        setContentView(root)
        if (Build.VERSION.SDK_INT >= 33)
            onBackInvokedDispatcher.registerOnBackInvokedCallback(0) { back() }
        startClient()
    }

    private fun back() {
        toolBack?.let { if (!busy) it(); return }
        if (tab != 0 && logged) {
            tab = 0
            render()
        } else moveTaskToBack(true)
    }

    @Deprecated("Android 12 and below")
    override fun onBackPressed() {
        back()
    }

    private fun startClient() {
        host.removeAllViews()
        host.slot(txtCentered(tr("正在准备 FastCat…")), FILL, FILL)
        work(
            { Core.start(applicationContext) },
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
            selected = it.optString("preferred_line")
            group = it.optString("preferred_group")
            initialized = true
            testing = BuildConfig.DEBUG && Core.lab && intent.hasExtra("fcp_test")
            if (testing) {
                exercise(intent.getStringExtra("fcp_test") == "resume")
            } else {
                render()
                if (logged && !mandatory) refresh {
                    val page = reopenPage
                    reopenPage = null
                    if (tab == 3) {
                        when (page) {
                            ProfilePage.DOCUMENTS -> documents()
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
                checkUpdates(false)
            }
        }
    }

    private fun txtCentered(s: String) = label(s, 16, hint).apply { gravity = Gravity.CENTER }

    val mandatory
        get() = remote.part("update").optBoolean("required")

    fun notice(text: String) {
        Toast.makeText(this, text, Toast.LENGTH_SHORT).show()
    }

    fun fail(code: String) {
        if (code == "unauthorized" && logged && Core.engine?.savedSession().isNullOrEmpty()) {
            closeAccount()
        }
        notice(failText(code))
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
        alertSession++
        activeChat = null
        storeAnnouncement = null
        announcement = null
        announcementVersion = ""
        alertClaim = ""
        tabCounts = TabCounts()
        alertUnread = 0
        unifiedRewards = false
        MobileAlerts.clear(applicationContext)
        intent.action = null
        modal?.dismiss()
        snapshot = obj()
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
        done: (JSONObject) -> Unit,
    ) {
        if (busy || isFinishing || isDestroyed) return
        busy = true
        busyBar.visibility = View.VISIBLE
        val issued = ++sequence
        Core.worker.execute {
            val reply = runCatching(block)
            Core.main.post {
                if (issued != sequence || isDestroyed || isFinishing) return@post
                busy = false
                busyBar.visibility = View.GONE
                reply.fold(done) { error((it as? Failure)?.code ?: "unavailable") }
                // A notification may arrive while startup or another foreground operation is busy.
                if (initialized && !busy) openAlert()
                if (refreshOnResume) syncLines()
            }
        }
    }

    fun call(op: String, args: JSONObject = obj(), done: (JSONObject) -> Unit) =
        work({ Core.call(op, args) }, done = done)

    fun refresh(done: (() -> Unit)? = null) {
        if (!logged) return
        work({ Core.call("overview").put("status", Core.call("status")) }) {
            snapshot = it
            applyStatus(it.getJSONObject("status"))
            reconcileLines()
            render()
            done?.invoke()
            syncAlerts()
        }
    }

    fun applyStatus(next: JSONObject) {
        state = next
        selected = next.optString("preferred_line")
        group = next.optString("preferred_group")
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
        val issued = sequence
        refreshOnResume = false
        syncingLines = true
        Core.worker.execute {
            val result = runCatching {
                Core.call("networkSync", obj("version" to version, "force" to force))
                    .put("status", Core.call("status"))
            }
            Core.main.post {
                syncingLines = false
                if (!logged || isDestroyed || isFinishing) return@post
                if (issued == sequence && !busy && foreground && !mandatory) {
                    result.onSuccess { delta ->
                        if (delta.optBoolean("changed") && network.optString("version") == version) {
                            val status = delta.getJSONObject("status")
                            if (status.optBoolean("connected") || !connected) applyStatus(status)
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
        val view =
            ScrollView(this).apply {
                isFillViewport = true
                isVerticalScrollBarEnabled = false
                val frame = FrameLayout(context)
                val column =
                    stack().apply {
                        pad(20, 12)
                        build()
                    }
                frame.addView(
                    column,
                    FrameLayout.LayoutParams(
                        minOf(resources.displayMetrics.widthPixels, dp(620)),
                        AUTO,
                        Gravity.CENTER_HORIZONTAL,
                    ),
                )
                addView(frame)
            }
        host.slot(view, FILL, 0, 1f)
    }

    fun sheet(
        title: String,
        onDismiss: (() -> Unit)? = null,
        expanded: Boolean = false,
        build: LinearLayout.() -> Unit,
    ): Dialog {
        modal?.dismiss()
        rebuildLines = null
        val d = Dialog(this).apply { requestWindowFeature(Window.FEATURE_NO_TITLE) }
        val pane =
            stack().apply {
                background = box(card, 24)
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
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setGravity(Gravity.BOTTOM)
            setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
            attributes =
                attributes.apply {
                    dimAmount = 0.38f
                    y = dp(12)
                }
        }
        d.setOnDismissListener {
            onDismiss?.invoke()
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
            if (expanded || pane.height > limit)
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

    fun copy(label: String, s: String) {
        getSystemService(ClipboardManager::class.java)
            .setPrimaryClip(ClipData.newPlainText(label, s))
        if (Build.VERSION.SDK_INT < 33) notice(tr("已复制"))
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
                val wasSupport = features.optBoolean("support")
                val before = remote.optLong("revision")
                val releases = remote.optLong("update_revision")
                result.getOrNull()?.let { remote = it }
                if (previousFeatures != features.toString() || hideStore != remote.optBoolean("hide_store") ||
                    hideInvite != remote.optBoolean("hide_invite") || remote.optLong("revision") != before ||
                    releases != remote.optLong("update_revision")) {
                    updateDialog?.dismiss()
                    if (mandatory || (wasSupport && !features.optBoolean("support"))) modal?.dismiss()
                    render()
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
                } else if (manual) notice(tr("已是最新版本"))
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
                syncLines()
                syncAlerts()
                val issued = sequence
                if (logged)
                    Core.worker.execute {
                        val r = runCatching { Core.call("health") }
                        val count =
                            if (features.optBoolean("support"))
                                runCatching { Core.call("supportStatus").optInt("unread") }
                                    .getOrNull()
                            else 0
                        Core.main.post {
                            if (!foreground || !logged || busy || isDestroyed || issued != sequence) return@post
                            val next = r.getOrNull()
                            val lost = connected && next?.optBoolean("connected") != true
                            val redraw = connected != next?.optBoolean("connected") ||
                                state.optString("name") != next?.optString("name") ||
                                state.optString("route_mode") != next?.optString("route_mode") ||
                                state.optBoolean("recovering") != next?.optBoolean("recovering") ||
                                count != null && unread != count
                            unread = count ?: unread
                            if (next != null) applyStatus(next) else state.put("connected", false)
                            if (redraw) render()
                            val failure = (r.exceptionOrNull() as? Failure)?.code ?: Core.tunnelFailure
                            if (lost && modal == null && !mandatory)
                                routeError(failure ?: "unavailable")
                        }
                    }
            }
        }

    override fun onResume() {
        super.onResume()
        foreground = true
        toolResume?.invoke()
        UpdateResult.active = java.lang.ref.WeakReference(this)
        showPrefetchedUpdate()
        if (initialized) {
            checkUpdates(false)
            activeChat?.invoke()
            openAlert()
        }
        refreshOnResume = initialized && logged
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
        Core.main.removeCallbacks(poll)
        super.onPause()
    }

    override fun onDestroy() {
        sequence++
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
            busyBar.visibility = View.VISIBLE
            Core.pending = { message ->
                Core.main.post {
                    applied?.invoke(runCatching { !JSONObject(message).has("error") }.getOrDefault(false))
                    if (!isDestroyed && !isFinishing) {
                        busy = false
                        busyBar.visibility = View.GONE
                        runCatching { Core.read(message) }
                            .onSuccess {
                                applyStatus(it)
                                render()
                            }
                            .onFailure { routeError((it as? Failure)?.code ?: "unavailable") }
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
