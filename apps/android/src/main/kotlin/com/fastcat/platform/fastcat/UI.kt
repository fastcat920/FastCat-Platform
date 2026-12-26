package com.fastcat.platform.fastcat

import android.content.Context
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.RippleDrawable
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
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

fun Context.tone(light: String, night: String) = Color.parseColor(if (dark) night else light)

val Context.surface
    get() = tone(FCBrand.background, FCBrand.night)
val Context.card
    get() = tone("#FFFFFF", "#1C2029")
val Context.ink
    get() = tone(FCBrand.text, "#EFF2FB")
val Context.accent
    get() = tone(FCBrand.brand, "#ADBEFF")
val Context.hint
    get() = tone(FCBrand.secondary, "#A4AFC4")
val Context.tint
    get() = tone("#EAF0FF", "#253455")
val Context.line
    get() = tone("#DEE4EE", "#303846")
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

fun LinearLayout.panel(init: LinearLayout.() -> Unit) =
    slot(
        context.stack().apply {
            background = context.box(context.card, 22, context.line)
            pad(18)
            init()
        },
        top = 14,
    )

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

fun LinearLayout.pair(title: String, detail: String, color: Int = context.ink, top: Int = 10) {
    row(top) {
        slot(context.label(title), 0, AUTO, 1f)
        slot(context.label(detail, 15, color).apply { gravity = Gravity.END }, 0, AUTO, 1.4f)
    }
}

fun Context.action(
    title: String,
    primary: Boolean = false,
    danger: Boolean = false,
    tap: () -> Unit,
): Button =
    Button(this).apply {
        isAllCaps = false
        text = title
        textSize = 15f
        minWidth = 0
        minimumWidth = 0
        minHeight = 0
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        val bg =
            when {
                danger -> tone("#FDEDEC", "#4D282A")
                primary -> accent
                else -> tint
            }
        val textInk =
            when {
                danger -> bad
                primary -> tone("#FFFFFF", "#13265B")
                else -> accent
            }
        setTextColor(textInk)
        pad(14, 10)
        background = RippleDrawable(ColorStateList.valueOf(0x20294DC3), box(bg, 15), null)
        minimumHeight = dp(48)
        stateListAnimator = null
        setOnClickListener { tap() }
    }

fun LinearLayout.btn(
    title: String,
    primary: Boolean = false,
    danger: Boolean = false,
    top: Int = 12,
    tap: () -> Unit,
) = slot(context.action(title, primary, danger, tap), top = top)

fun LinearLayout.menu(title: String, detail: String = "", tap: () -> Unit) {
    if (childCount > 0)
        slot(View(context).apply { setBackgroundColor(context.line) }, h = context.dp(1))
    row {
        minimumHeight = context.dp(54)
        background =
            RippleDrawable(ColorStateList.valueOf(0x16294DC3), null, context.box(Color.WHITE, 12))
        setOnClickListener { tap() }
        slot(context.label(title, 16), 0, AUTO, 1f)
        if (detail.isNotEmpty())
            slot(
                context.label(detail, 14, context.hint).apply { gravity = Gravity.END },
                0,
                AUTO,
                1f,
            )
        slot(context.label("  ›", 20, context.hint), AUTO)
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

fun traffic(n: Long) =
    if (n >= (1L shl 30)) String.format(Locale.ROOT, "%.2f GB", n / 1073741824.0)
    else String.format(Locale.ROOT, "%.1f MB", n / 1048576.0)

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
