package com.fastcat.platform.fastcat

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.LayerDrawable
import android.graphics.drawable.RippleDrawable
import android.os.SystemClock
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.widget.*
import java.util.Locale
import org.json.JSONObject

internal data class HomeControls(
    val connected: Boolean, val connecting: Boolean, val switching: Boolean,
    val recovering: Boolean, val base: Long, val mode: String, val language: String,
)

internal fun MainActivity.homeControls() = HomeControls(connected, connecting, switching,
    state.optBoolean("recovering"), connectionBase, state.optString("route_mode", "rule"), InterfaceLanguage.choice)

internal data class HomeRoute(
    val network: JSONObject?, val selected: String, val group: String, val preferred: String,
    val active: String, val name: String, val samples: JSONObject, val support: Boolean, val ready: Boolean,
)

internal sealed interface HomeInformation {
    data class Plan(
        val phase: OverviewState, val account: JSONObject?, val hideStore: Boolean,
        val day: java.time.LocalDate, val daysLeft: Long, val resetPending: Boolean,
    ) : HomeInformation
    data class News(val cached: Boolean, val cards: List<JSONObject>, val unread: List<Boolean>) : HomeInformation
}

internal class RootHome(owner: MainActivity, controls: HomeControls) {
    val stage = HomeStage(owner).also { owner.dashboard(it, controls) }
    val header = RootHeader(owner, tr("快猫"), true, stage.shortcuts)
    val scroll = owner.rootScroll(fill = true) {
        slot(stage)
        slot(stage.offers)
    }
}

internal const val HOME_PADDING = 2

// The information card grows for large fonts. The remaining controls can
// scroll rather than overlapping the card or the bottom navigation.
internal class HomeStage(context: Context) : LinearLayout(context) {
    lateinit var controls: HomeControls
    val upperCard = context.stack().apply {
        gravity = Gravity.TOP
        setPadding(0, 0, 0, context.dp(10))
    }
    val shortcuts = context.stack(true).apply { clipChildren = false }
    val routes = context.stack()
    val offers = context.stack()
    lateinit var power: View
    lateinit var modes: RadioGroup
    var badges: Pair<Int, Int?>? = null
    var information: HomeInformation? = null
    var route: HomeRoute? = null
    var offerSource: org.json.JSONArray? = null
    var offerUntil = Long.MAX_VALUE
    var powerSize = 0
    init {
        orientation = VERTICAL
        slot(upperCard)
    }

    fun fit(viewport: Int, center: Int): Boolean {
        val below = (1 until childCount).sumOf { index ->
            val child = getChildAt(index)
            val layout = child.layoutParams as LayoutParams
            val height = when {
                child === routes -> context.dp(FCLayout.node) // Additional route warnings scroll below.
                layout.height >= 0 -> layout.height
                else -> child.measuredHeight
            }
            height + layout.topMargin + layout.bottomMargin
        }
        val reserve = with(resources.configuration) { homeInfoReserve(screenHeightDp, fontScale) }
        val upper = maxOf(context.dp(reserve), homeTopSpace(viewport, center, powerSize, below))
        if (upperCard.minimumHeight == upper && minimumHeight == viewport) return false
        upperCard.minimumHeight = upper
        minimumHeight = viewport
        return true
    }
}

// Separate the soft shadow from the opaque face so the ripple stays inside the disk.
private fun Context.idlePowerFace(fill: Int): LayerDrawable {
    val base = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(fill) }
    val light = GradientDrawable(GradientDrawable.Orientation.TL_BR,
        intArrayOf(0x11FFFFFF, Color.TRANSPARENT, 0x17000000)).apply { shape = GradientDrawable.OVAL }
    val edge = GradientDrawable(GradientDrawable.Orientation.TOP_BOTTOM,
        intArrayOf(if (dark) 0x6EFFFFFF else 0xD1FFFFFF.toInt(), 0x17FFFFFF,
            if (dark) 0x47000000 else 0x1F000000, 0x57FFFFFF)).apply { shape = GradientDrawable.OVAL }
    return LayerDrawable(arrayOf(edge, base, light)).apply {
        val rim = dp(1)
        setLayerInset(1, rim, rim, rim, rim)
        setLayerInset(2, rim, rim, rim, rim)
    }
}

private fun Context.powerShadow(diameterPx: Int, fill: Int): View = object : View(this) {
    private val radius = diameterPx / 2f
    private val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = fill
        setShadowLayer(context.dp(12).toFloat(), 0f, context.dp(5).toFloat(), 0x3D4566AE)
    }
    init {
        // Hardware shadow layers for non-text primitives start at API 28.
        if (android.os.Build.VERSION.SDK_INT < 28) setLayerType(LAYER_TYPE_SOFTWARE, null)
    }
    override fun onDraw(canvas: Canvas) = canvas.drawCircle(width / 2f, height / 2f, radius, paint)
}

internal fun MainActivity.overviewPlaceholder(parent: LinearLayout) {
    val compact = resources.configuration.screenHeightDp < 700
    parent.panel(top = if (compact) 4 else 16) {
        minimumHeight = dp(if (compact) 102 else FCLayout.info)
        pad(16, if (compact) 7 else 10)
        if (overviewState == OverviewState.Failed) {
            txt(if (overviewConnectionFailed) tr("暂时无法连接服务") else tr("暂时无法读取账户信息"), HOME_HEADING, bold = true)
            if (overviewConnectionFailed) txt(tr("请检查网络，恢复后将自动重试。"), 13, hint, 4)
            row(6) {
                slot(action(tr("重新获取"), primary = true) { refresh() }, 0, AUTO, 1f)
                slot(Space(context), dp(FCLayout.gap), 1)
                slot(action(tr("退出登录"), danger = true) { logout() }, 0, AUTO, 1f)
            }
        } else {
            contentDescription = tr("正在获取账户…")
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
            fun line(width: Int, height: Int, top: Int) {
                slot(View(context).apply { background = context.box(context.tint, 8) },
                    width, dp(height), top = top)
            }
            line(dp(106), 15, 0)
            line(FILL, 10, 14)
            line(dp(148), 10, 10)
        }
    }
}

internal fun MainActivity.dashboard(stage: HomeStage, initial: HomeControls) = with(stage) {
    controls = initial
    val status = connectionDisplay(controls.connected, controls.switching, controls.recovering)
    val online = status == ConnectionDisplay.Connected
    val starting = controls.connecting && !controls.connected && !controls.switching
    val inFlight = starting || status == ConnectionDisplay.Recovering || status == ConnectionDisplay.Switching
    val diameter = with(resources.configuration) {
        homeDiameter(screenHeightDp, fontScale)
    }
    val compact = resources.configuration.screenHeightDp < 700
    val halo = if (compact) 20 else if (diameter <= 114) 28 else 40
    powerSize = dp(diameter + halo)
    val idle = status == ConnectionDisplay.Offline
    val foreground = when {
        online || dark -> Color.WHITE
        idle -> Color.rgb(61, 79, 110)
        else -> Color.rgb(70, 70, 70)
    }
    val fill = when {
        online -> Color.parseColor(FCBrand.brand)
        idle -> tone("#E0E8F5", "#38455C")
        else -> tone("#E6E6E6", "#383838")
    }
    val ring = FrameLayout(context).apply {
        if (idle) {
            clipChildren = false
            val side = dp(diameter + 48)
            addView(context.powerShadow(dp(diameter), fill), FrameLayout.LayoutParams(side, side, Gravity.CENTER))
        } else if (online) {
            background = box(0x124566AE, 110)
            addView(View(context).apply { background = context.box(0x204566AE, 110) },
                FrameLayout.LayoutParams(dp(diameter + halo / 2), dp(diameter + halo / 2), Gravity.CENTER))
        }
    }
    val disk = stack().apply {
        gravity = Gravity.CENTER
        val face = if (idle) context.idlePowerFace(fill) else box(fill, 110)
        background = RippleDrawable(ColorStateList.valueOf(0x33FFFFFF), face, null)
        if (!online && !idle) elevation = dp(3).toFloat()
        isFocusable = true
        setOnClickListener { toggle() }
        contentDescription = when {
            starting -> tr("连接中···")
            connected -> tr("断开连接")
            else -> tr("点击连接")
        }
        val iconSize = dp(if (diameter <= 114) 36 else 43)
        val icon = if (inFlight) ProgressBar(context).apply {
            indeterminateTintList = ColorStateList.valueOf(foreground)
        } else ImageView(context).apply {
            setImageResource(R.drawable.power)
            scaleType = ImageView.ScaleType.FIT_CENTER
            imageTintList = ColorStateList.valueOf(foreground)
        }
        slot(icon, iconSize, iconSize)
        if (online || status == ConnectionDisplay.Offline) {
            val caption = if (online) Chronometer(context).apply {
                base = controls.base
                setOnChronometerTickListener {
                    val seconds = ((SystemClock.elapsedRealtime() - it.base) / 1000).coerceAtLeast(0)
                    it.text = "%02d:%02d:%02d".format(Locale.ROOT, seconds / 3600, seconds / 60 % 60, seconds % 60)
                }
                start()
            } else TextView(context).apply { text = if (starting) tr("连接中···") else tr("点击连接") }
            caption.apply {
                gravity = Gravity.CENTER
                setTextColor(foreground)
                includeFontPadding = false
                maxLines = 1
                setAutoSizeTextTypeUniformWithConfiguration(10, HOME_DETAIL, 1, TypedValue.COMPLEX_UNIT_SP)
            }
            slot(caption, dp(diameter - 20), dp(22), top = 4)
        }
    }
    power = disk
    ring.addView(disk, FrameLayout.LayoutParams(dp(diameter), dp(diameter), Gravity.CENTER))
    slot(ring, powerSize, powerSize).apply {
        (layoutParams as LinearLayout.LayoutParams).gravity = Gravity.CENTER_HORIZONTAL
    }
    txt(when (status) {
        ConnectionDisplay.Switching -> tr("正在切换线路…")
        ConnectionDisplay.Recovering -> tr("正在恢复连接")
        ConnectionDisplay.Connected -> tr(FCBrand.connected)
        ConnectionDisplay.Offline -> tr(FCBrand.offline)
    }, HOME_HEADING, color = if (online) good else ink, top = if (compact) 4 else 10, bold = true, center = true)
    if (Core.lab) txt(tr("本地演练 · 仅访问测试服务"), 13, hint, 5, center = true)
    fun gap() { slot(Space(context), FILL, dp(if (compact) 4 else 10), 1f) }
    gap()
    val mode = controls.mode
    val choices = listOf("rule", "global")
    val segments = segmentBar(tr("分流方式"), listOf(tr("智能分流"), tr("全局代理")), choices.indexOf(mode)) { index ->
        val next = choices[index]
        if (mode == next) return@segmentBar
        if (busy || switching || connecting) {
            render()
            return@segmentBar
        }
        work({ Core.call("toolChange", obj("action" to "mode", "mode" to next)) },
            error = { render(); fail(it) }) {
            state.put("route_mode", it.getString("mode"))
            render()
        }
    }
    modes = segments
    val barWidth = if (resources.configuration.fontScale > 1.15f) FILL else dp(260)
    slot(segments, barWidth).apply { (layoutParams as LinearLayout.LayoutParams).gravity = Gravity.CENTER_HORIZONTAL }
    gap()
    slot(routes)
    gap()
}

// Keep the disk, running clock, pager and scroll container mounted while
// independent account, route and notification requests finish.
internal fun MainActivity.bindDashboard(stage: HomeStage) = with(stage) {
    val ready = overviewState == OverviewState.Ready
    power.isEnabled = !connecting && !switching && (ready || connected)
    for (i in 0 until modes.childCount) modes.getChildAt(i).isEnabled = !switching && !connecting && ready
    val choice = if (controls.mode == "global") 1 else 0
    modes.check(modes.getChildAt(choice).id)
    homeInformation(stage)
    val next = HomeRoute(snapshot.optJSONObject("network"), selected, group, state.optString("preferred_name"),
        state.optString("line"), state.optString("name"), homeSamples, features.optBoolean("support"), ready)
    if (route != next) {
        route = next
        routes.removeAllViews()
        routeCard(routes)
    }
    val store = if (ready) snapshot.optJSONArray("store") else null
    if (offerSource !== store || System.currentTimeMillis() / 1000 >= offerUntil) {
        offerSource = store
        offers.removeAllViews()
        offerUntil = if (store != null) featuredOffer(offers) else Long.MAX_VALUE
    }
}
