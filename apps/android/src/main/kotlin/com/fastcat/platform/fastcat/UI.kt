package com.fastcat.platform.fastcat

import android.content.Context
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.InsetDrawable
import android.graphics.drawable.RippleDrawable
import android.os.Build
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowInsets
import android.widget.*
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt

const val FILL = ViewGroup.LayoutParams.MATCH_PARENT
const val AUTO = ViewGroup.LayoutParams.WRAP_CONTENT

fun Context.dp(v: Int) = (v * resources.displayMetrics.density).roundToInt()

val Context.dark
    get() =
        resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK ==
            Configuration.UI_MODE_NIGHT_YES

internal fun Context.clientAppearance(): Context {
    val theme = getSharedPreferences("interface", 0).getInt("theme", 0)
    val current = resources.configuration
    val scale = clientFontScale(current.fontScale)
    if (theme !in 1..2 && current.fontScale == scale) return this
    // Override only the requested attributes; keep density, language and
    // the available window size in sync with the system.
    val overrides = Configuration().apply {
        if (theme in 1..2) uiMode = theme shl 4
        if (scale != current.fontScale) fontScale = scale
    }
    return createConfigurationContext(overrides)
}

fun Context.tone(light: String, night: String) = Color.parseColor(if (dark) night else light)

val Context.surface
    get() = tone("#F2F2F2", "#101010")
val Context.card
    get() = tone("#FFFFFF", "#1E1E1E")
val Context.ink
    get() = tone("#181818", "#F4F4F4")
val Context.accent
    get() = tone(FCBrand.brand, "#B0C7F7")
val Context.hint
    get() = tone("#646464", "#B3B3B3")
val Context.tint
    get() = tone("#EFEFEF", "#303030")
val Context.line
    get() = tone("#DEDEDE", "#363636")
val Context.good
    get() = tone(FCBrand.success, "#57D7A0")
val Context.bad
    get() = tone("#C33837", "#FF9D94")

fun Context.box(bg: Int, radius: Int, border: Int = Color.TRANSPARENT) =
    GradientDrawable().apply {
        setColor(bg)
        cornerRadius = dp(radius).toFloat()
        if (border != Color.TRANSPARENT) setStroke(dp(1), border)
    }

// Full-screen dialogs have their own window and do not inherit the activity insets.
fun View.insetForSystemBars(window: Window, host: LinearLayout? = null) {
    if (Build.VERSION.SDK_INT < 30) return
    window.setDecorFitsSystemWindows(false)
    var edge = android.graphics.Insets.NONE
    var keyboard = 0
    fun place() {
        // Let only root lists scroll behind system chrome. Dialogs, login,
        // tools and the keyboard still get an inset viewport.
        val bars = host?.getChildAt(0) as? RootBars
        val bottom = if (keyboard > edge.bottom) keyboard else 0
        setPadding(edge.left, if (bars == null) edge.top else 0, edge.right,
            if (bars == null) maxOf(keyboard, edge.bottom) else bottom)
        bars?.systemEdges(edge.top, if (bottom == 0) edge.bottom else 0)
    }
    host?.setOnHierarchyChangeListener(object : ViewGroup.OnHierarchyChangeListener {
        override fun onChildViewAdded(parent: View, child: View) = place()
        override fun onChildViewRemoved(parent: View, child: View) = place()
    })
    setOnApplyWindowInsetsListener { _, insets ->
        edge = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
        keyboard = insets.getInsets(WindowInsets.Type.ime()).bottom
        place()
        WindowInsets.CONSUMED
    }
}

fun View.pad(x: Int, y: Int = x) {
    setPadding(context.dp(x), context.dp(y), context.dp(x), context.dp(y))
}

fun <V : View> LinearLayout.slot(
    child: V,
    w: Int = FILL,
    h: Int = AUTO,
    weight: Float = 0f,
    top: Int = 0,
): V {
    addView(child, LinearLayout.LayoutParams(w, h, weight).apply { topMargin = context.dp(top) })
    return child
}

fun Context.stack(horizontal: Boolean = false) =
    LinearLayout(this).apply {
        orientation = if (horizontal) LinearLayout.HORIZONTAL else LinearLayout.VERTICAL
        gravity = Gravity.CENTER_VERTICAL
    }

fun LinearLayout.row(top: Int = 0, init: LinearLayout.() -> Unit) =
    slot(context.stack(true).apply(init), top = top)

// Information cards, grouped menus and store columns share the home surface.
internal fun Context.panelBackground() = box(card, PANEL_RADIUS_DP)

fun LinearLayout.panel(top: Int = 14, init: LinearLayout.() -> Unit) =
    slot(
        context.stack().apply {
            background = context.panelBackground()
            pad(16)
            init()
        },
        top = top,
    )

// A menu already has vertical space inside each hit target.
fun LinearLayout.menuCard(init: LinearLayout.() -> Unit) = panel {
    pad(16, 0)
    init()
}

fun Context.label(
    value: String,
    size: Int = 15,
    color: Int = ink,
    bold: Boolean = false,
): TextView =
    TextView(this).apply {
        text = value
        setTextColor(color)
        textSize = size.toFloat()
        if (bold) typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        setLineSpacing(dp(2).toFloat(), 1f)
    }

fun LinearLayout.txt(
    value: String,
    size: Int = 15,
    color: Int = context.ink,
    top: Int = 0,
    bold: Boolean = false,
    center: Boolean = false,
) =
    slot(
        context.label(value, size, color, bold).apply { if (center) gravity = Gravity.CENTER },
        top = top,
    )

// Fit action pairs on one line only when both labels have room.
fun LinearLayout.actionPair(first: Button, second: Button?) {
    val available = context.dp(minOf(resources.configuration.screenWidthDp, 620) - 32) - paddingLeft - paddingRight
    val gap = context.dp(FCLayout.gap)
    fun Button.desired() = paint.measureText(text.toString()) + paddingLeft + paddingRight
    if (second != null && maxOf(first.desired(), second.desired()) * 2 + gap <= available) {
        row(12) {
            slot(first, 0, AUTO, 1f)
            slot(Space(context), gap, 1)
            slot(second, 0, AUTO, 1f)
        }
    } else {
        slot(first, top = 12)
        if (second != null) slot(second, top = FCLayout.gap)
    }
}

fun LinearLayout.pair(title: String, detail: String, color: Int = context.ink, top: Int = 10) {
    row(top) {
        slot(context.label(title), 0, AUTO, 1f)
        slot(context.label(detail, 15, color).apply { gravity = Gravity.END }, 0, AUTO, 1.4f)
    }
}

enum class ActionSize(val height: Int, val font: Float) {
    Regular(FCLayout.action, 16f),
    Medium(FCLayout.medium, 14f),
    Small(FCLayout.small, 13f),
}

fun Context.action(
    title: String,
    primary: Boolean = false,
    danger: Boolean = false,
    size: ActionSize = if (primary || danger) ActionSize.Regular else ActionSize.Medium,
    tap: () -> Unit,
): Button =
    styledAction(title, primary, danger, size) { tap() }

internal fun Context.requestAction(title: String, tap: (Button) -> Unit): Button =
    styledAction(title, true, false, ActionSize.Regular, tap)

internal fun LinearLayout.requestButton(title: String, tap: (Button) -> Unit) =
    slot(context.requestAction(title, tap), top = 12)

private fun Context.styledAction(
    title: String, primary: Boolean, danger: Boolean, size: ActionSize, tap: (Button) -> Unit,
): Button =
    ActionButton(this).apply {
        isAllCaps = false
        text = title
        textSize = size.font
        setSingleLine(false)
        ellipsize = null
        gravity = Gravity.CENTER
        minWidth = 0
        minimumWidth = dp(FCLayout.touch)
        minHeight = 0
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        val bg =
            when {
                danger -> tone("#FDEDEC", "#4D282A")
                primary -> Color.parseColor(FCBrand.brand)
                else -> tint
            }
        val textInk =
            when {
                danger -> bad
                primary -> Color.WHITE
                else -> accent
            }
        setTextColor(ColorStateList(
            arrayOf(intArrayOf(android.R.attr.state_activated), intArrayOf(-android.R.attr.state_enabled), intArrayOf()),
            intArrayOf(textInk, context.hint, textInk),
        ))
        val radius = actionCorner(size.height)
        val fill = box(bg, radius)
        val backgroundStates = android.graphics.drawable.StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_activated), box(bg, radius))
            addState(intArrayOf(-android.R.attr.state_enabled), box(line, radius))
            addState(intArrayOf(), fill)
        }
        // Inset only the fill. Keyboard focus, ripple and hit area stay native.
        val inset = (FCLayout.touch - size.height).coerceAtLeast(0) / 2
        val ripple = RippleDrawable(ColorStateList.valueOf(0x304566AE), backgroundStates, box(Color.WHITE, radius))
        background = if (inset == 0) ripple else InsetDrawable(ripple, 0, dp(inset), 0, dp(inset))
        pad(if (size == ActionSize.Small) 10 else 14, inset + if (size == ActionSize.Small) 4 else 6)
        minimumHeight = dp(maxOf(FCLayout.touch, size.height))
        setOnClickListener { tap(this) }
    }

fun LinearLayout.btn(
    title: String,
    primary: Boolean = false,
    danger: Boolean = false,
    top: Int = 12,
    tap: () -> Unit,
) = slot(context.action(title, primary, danger, tap = tap), top = top)

// Use one leading selection indicator for routes and billing periods.
internal fun LinearLayout.choiceIndicator(checked: Boolean, gap: Int = 10) {
    isSelected = checked
    slot(ImageView(context).apply {
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
        background = if (checked) context.box(context.accent, 12)
            else context.box(Color.TRANSPARENT, 12, context.tone("#A9B2C1", "#7C869B"))
        if (checked) {
            setImageResource(R.drawable.ic_check)
            setColorFilter(context.tone("#FFFFFF", "#13265B"))
        }
    }, context.dp(22), context.dp(22))
    slot(Space(context), context.dp(gap), 1)
}

private fun LinearLayout.menuSymbol(icon: Int) {
    val hue = when (icon) {
        R.drawable.ic_traffic, R.drawable.ic_appearance -> context.tone("#5856D6", "#5E5CE6")
        R.drawable.ic_routes -> context.tone("#AF52DE", "#BF5AF2")
        R.drawable.ic_wallet, R.drawable.ic_protection, R.drawable.power -> context.tone("#34C759", "#30D158")
        R.drawable.ic_article, R.drawable.ic_book -> context.tone("#FF9500", "#FF9F0A")
        R.drawable.ic_gift, R.drawable.ic_bell -> context.tone("#FF3B30", "#FF453A")
        R.drawable.ic_media -> context.tone("#FF2D55", "#FF375F")
        R.drawable.ic_settings, R.drawable.ic_about -> Color.rgb(142, 142, 147)
        R.drawable.ic_pulse -> context.tone("#30B0C7", "#40CBE0")
        else -> context.tone("#007AFF", "#0A84FF")
    }
    slot(ImageView(context).apply {
        setImageResource(icon)
        setColorFilter(Color.WHITE)
        background = context.box(hue, 8)
        pad(5)
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
    }, context.dp(30), context.dp(30))
    slot(Space(context), context.dp(12), 1)
}

internal fun LinearLayout.settingsRow(icon: Int, content: LinearLayout.() -> Unit) {
    if (childCount > 0)
        slot(View(context).apply { setBackgroundColor(context.line) }, h = context.dp(1))
    row {
        minimumHeight = context.dp(FCLayout.menu)
        if (icon != 0) menuSymbol(icon)
        content()
    }
}

internal fun Context.unreadDot() = View(this).apply {
    background = box(Color.parseColor(FCBrand.attention), 4)
    contentDescription = tr("未读")
}

fun LinearLayout.menu(
    title: String,
    detail: String = "",
    icon: Int = 0,
    selected: Boolean? = null,
    detailBelow: Boolean = false,
    unread: Boolean = false,
    tap: () -> Unit,
) {
    settingsRow(icon) {
        background =
            RippleDrawable(ColorStateList.valueOf(0x164566AE), null, context.box(Color.WHITE, 12))
        setOnClickListener { tap() }
        if (unread) {
            slot(context.unreadDot(), context.dp(8), context.dp(8))
            slot(Space(context), context.dp(6), 1)
        }
        if (detailBelow && detail.isNotEmpty()) {
            minimumHeight = context.dp(FCLayout.detail)
            slot(context.stack().apply {
                pad(0, 8)
                txt(title, 16)
                txt(detail, 13, context.hint, top = 2)
            }, 0, AUTO, 1f)
        } else {
            slot(context.label(title, 16), 0, AUTO, 1f)
            if (detail.isNotEmpty())
                slot(
                    context.label(detail, 14, context.hint).apply { gravity = Gravity.END },
                    0,
                    AUTO,
                    1f,
                )
        }
        if (selected == null) {
            slot(context.label("  ›", 20, context.hint).apply {
                importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
            }, AUTO)
        } else {
            isSelected = selected
            if (selected) {
                slot(ImageView(context).apply {
                    setImageResource(R.drawable.ic_check)
                    setColorFilter(context.accent)
                    importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
                }, context.dp(22), context.dp(22))
            }
        }
    }
}

const val PASS = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
const val MAIL = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS
const val MONEY = InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL

fun LinearLayout.field(title: String, type: Int = InputType.TYPE_CLASS_TEXT, value: String = "") =
    slot(
        EditText(context).apply {
            setSingleLine(true)
            hint = title
            contentDescription = title
            setHintTextColor(context.hint)
            setTextColor(context.ink)
            textSize = 16f
            inputType = type
            setText(value)
            isSaveEnabled = false
            background = context.box(context.surface, 14, context.line)
            pad(16, 12)
            minimumHeight = context.dp(54)
        },
        top = 14,
    )

val EditText.value
    get() = text.toString().trim()

fun money(n: Long) = "¥" + String.format(Locale.ROOT, "%.2f", n.toBigDecimal().movePointLeft(2))

fun traffic(n: Long) = when {
    n >= (1L shl 30) -> String.format(Locale.ROOT, "%.2f GB", n / 1073741824.0)
    n >= (1L shl 20) -> String.format(Locale.ROOT, "%.1f MB", n / 1048576.0)
    n >= 1024 -> String.format(Locale.ROOT, "%.1f KB", n / 1024.0)
    else -> n.coerceAtLeast(0).toString() + " B"
}

fun day(n: Long): String =
    if (n <= 0) tr("尚未开通") else SimpleDateFormat("yyyy/MM/dd", Locale.ROOT).format(Date(n * 1000))

fun cycle(n: Int) =
    when (n) {
        0 -> tr("重置流量")
        1 -> tr("月付")
        3 -> tr("季付")
        6 -> tr("半年付")
        12 -> tr("年付")
        else -> tr("{0}个月", n)
    }

fun failText(code: String) =
    when (code) {
        "configuration",
        "config_unavailable" -> tr("无法获取可信的服务配置，请检查网络后重试")
        "update_changed" -> tr("更新信息已变更，请重新检查。")
        "config_expired" -> tr("服务配置已过期，请联网刷新")
        "config_rollback",
        "config_conflict",
        "config_invalid" -> tr("远程配置未通过校验，已保留上一次记录")
        "unavailable",
        "timeout" -> tr("连接超时，请检查网络后重试")
        "email_alias_blocked" -> tr("请使用不含加号或英文句点的邮箱前缀")
        "email_domain_blocked" -> tr("该邮箱后缀暂不支持注册")
        "payment_method_required" -> tr("选择支付方式")
        "invalid_code" -> tr("验证码无效或已过期")
        "wrong_password" -> tr("当前密码不正确")
        "mail_disabled" -> tr("邮件验证暂未开放，请联系客服")
        "unsettled" -> tr("请先结清余额、佣金和待处理的订单或提现。")
        "retry_later" -> tr("操作频繁，请稍后再试")
        "unauthorized" -> tr("登录过期或账户信息有误，请重新登录")
        "no_line", "temporarily_unavailable" -> tr("线路暂时不可用，请稍后刷新。")
        "manual_only" -> tr("当前节点仅支持手动选择，请指定一个节点。")
        "group_empty" -> tr("该分组暂无可用线路")
        "group_unreachable" -> tr("组内线路连接失败，未切换到其他地区。")
        "no_authorized_line" -> tr("当前套餐尚未分配线路，请刷新或联系在线客服。")
        "no_plan" -> tr("尚未开通套餐")
        "expired" -> tr("套餐已到期")
        "quota_exhausted" -> tr("本周期流量已用完")
        "device_limit" -> tr("设备已达上限，请先移除闲置设备")
        "conflict",
        "credit_unverified" -> tr("原套餐记录不完整，请先联系客服核对折抵。")
        "change_disabled" -> tr("当前套餐不支持此变更。")
        "downgrade_disabled" -> tr("当前套餐不支持降级，请在到期后购买。")
        "reconfirm" -> tr("状态已变化，请刷新后重新确认")
        "invalid_promo_code" -> tr("优惠码无效")
        "coupon_unavailable" -> tr("优惠券已领完、暂停或过期")
        "coupon_limit" -> tr("已达到领取上限")
        "gift_pending_order" -> tr("请先完成或取消待支付订单")
        "gift_requires_plan" -> tr("需要有效套餐")
        "gift_redeemed" -> tr("你已兑换过此卡")
        "gift_already_scheduled" -> tr("已有预约套餐")
        "withdrawal_minimum" -> tr("未达到最低提现金额")
        "transfer_disabled" -> tr("当前不可划转佣金")
        "withdrawal_disabled" -> tr("当前不可提现")
        "coupon_ineligible" -> tr("此优惠券不适用于当前订单")
        "qr_expired" -> tr("二维码已过期，请重新生成")
        "update_required" -> tr("请先更新应用")
        "invalid_input" -> tr("请检查输入内容")
        "image_size" -> tr("请选择 512 KB 以内的 JPEG 或 PNG 图片")
        "permission_denied" -> tr("未授权 VPN，连接已取消")
        else -> tr("暂时无法完成，请稍后重试")
    }
