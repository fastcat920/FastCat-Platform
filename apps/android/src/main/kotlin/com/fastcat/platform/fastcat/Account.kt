package com.fastcat.platform.fastcat

import android.content.Intent
import android.graphics.BitmapFactory
import android.text.InputType
import android.util.Base64
import android.view.Gravity
import android.view.View
import android.view.ViewOutlineProvider
import android.widget.ImageView
import android.widget.LinearLayout

internal fun LinearLayout.profilePicture(image: String, side: Int): ImageView {
    val v =
        ImageView(context).apply {
            background = context.box(context.line, side)
            outlineProvider = ViewOutlineProvider.BACKGROUND
            clipToOutline = true
            scaleType = ImageView.ScaleType.CENTER_CROP
        }
    if (image.isNotEmpty()) {
        val bytes = Base64.decode(image, Base64.DEFAULT)
        v.setImageBitmap(BitmapFactory.decodeByteArray(bytes, 0, bytes.size))
    } else {
        v.background = context.box(context.tone("#8E8E93", "#98989D"), side)
        v.setImageResource(R.drawable.nav_profile)
        v.setColorFilter(context.card)
        v.pad(side / 12)
    }
    return slot(v, context.dp(side), context.dp(side))
}

internal fun MainActivity.avatarSheet(current: String) {
    memberForm(tr("更换头像"), ::accountDetails) {
        var draft = ""
        val preview = profilePicture(current, 106)
        (preview.layoutParams as LinearLayout.LayoutParams).gravity = Gravity.CENTER_HORIZONTAL
        val select = btn(tr("选择照片")) {}
        val save =
            btn(tr("保存头像"), true) {
                if (draft.isNotEmpty())
                    call("avatar", obj("image" to draft)) {
                        modal?.dismiss()
                        refresh()
                    }
            }
        save.isEnabled = false
        select.setOnClickListener {
            photoHandler = { uri ->
                work({ obj("image" to attachment(uri)) }) {
                    if (preview.isAttachedToWindow) {
                        val image = it.optString("image")
                        val bytes = Base64.decode(image, Base64.DEFAULT)
                        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
                        if (
                            bounds.outWidth !in 1..4096 ||
                                bounds.outHeight !in 1..4096 ||
                                bounds.outWidth * bounds.outHeight > 4194304 ||
                                bounds.outMimeType !in listOf("image/png", "image/jpeg")
                        ) {
                            fail("image_size")
                        } else {
                            val opts =
                                BitmapFactory.Options().apply {
                                    inSampleSize =
                                        (minOf(bounds.outWidth, bounds.outHeight) / 256)
                                            .coerceAtLeast(1)
                                }
                            val photo = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)
                            if (photo == null) fail("image_size")
                            else {
                                draft = image
                                preview.pad(0)
                                preview.clearColorFilter()
                                preview.background = preview.context.box(preview.context.line, 106)
                                preview.setImageBitmap(photo)
                                save.isEnabled = true
                            }
                        }
                    }
                }
            }
            val pick =
                Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                    addCategory(Intent.CATEGORY_OPENABLE)
                    type = "image/*"
                    putExtra(Intent.EXTRA_MIME_TYPES, arrayOf("image/png", "image/jpeg"))
                }
            try {
                startActivityForResult(pick, 814)
            } catch (_: android.content.ActivityNotFoundException) {
                notice(tr("暂时无法完成，请稍后重试"))
            }
        }
        if (current.isNotEmpty())
            btn(tr("恢复默认头像")) {
                call("avatar", obj("image" to "")) {
                    modal?.dismiss()
                    refresh()
                }
            }
    }
}

internal fun MainActivity.verifyIdentity(reset: Boolean, draft: String) {
    memberForm(if (reset) tr("找回密码") else tr("修改邮箱"), if (reset) null else ::accountDetails) {
        val address = field(if (reset) tr("登录邮箱") else tr("新邮箱"), MAIL, draft)
        val old = if (!reset) field(tr("当前密码"), PASS) else null
        val code = field(tr("六位验证码"), InputType.TYPE_CLASS_NUMBER)
        val send = btn(tr("发送验证码")) {}
        val status = txt("", 14, hint, 8).apply { visibility = View.GONE }
        val password = old ?: field(tr("新密码（至少 10 个字符）"), PASS)
        send.setOnClickListener {
            val to = address.value
            if (!to.contains("@") || (!reset && password.text.isEmpty())) {
                fail("invalid_input")
                return@setOnClickListener
            }
            val data = obj("email" to to)
            if (!reset) data.put("password", password.text.toString())
            call(if (reset) "recoverCode" else "emailCode", data) {
                if (send.isAttachedToWindow) {
                    code.setText("")
                    status.text =
                        if (reset) tr("若邮箱已注册，请查收验证码，10 分钟内有效。") else tr("请前往新邮箱查看验证码，10 分钟内有效。")
                    status.visibility = View.VISIBLE
                    val until = android.os.SystemClock.elapsedRealtime() + 60000L
                    fun tick() {
                        if (!send.isAttachedToWindow) return
                        val remaining =
                            (until - android.os.SystemClock.elapsedRealtime() + 999L) / 1000L
                        send.isEnabled = remaining <= 0
                        send.text = if (remaining > 0) tr("{0} 秒后重发", remaining) else tr("发送验证码")
                        if (remaining > 0) send.postDelayed({ tick() }, 1000)
                    }
                    tick()
                }
            }
        }
        txt(tr("更改后将退出所有设备，需要重新登录。"), 14, hint, 12)
        btn(if (reset) tr("重置密码") else tr("确认修改邮箱"), true) {
            if (
                code.value.length != 6 ||
                    !address.value.contains("@") ||
                    password.text.isEmpty() ||
                    (reset && password.text.length < 10)
            ) {
                fail("invalid_input")
            } else
                call(
                    if (reset) "recover" else "emailChange",
                    obj(
                        "email" to address.value,
                        "password" to password.text.toString(),
                        "code" to code.value,
                    ),
                ) {
                    forgetLogin()
                    if (!reset) closeAccount()
                    else {
                        modal?.dismiss()
                        render()
                    }
                    notice(if (reset) tr("密码已更新，请重新登录。") else tr("邮箱已修改，请重新登录。"))
                }
        }
    }
}

internal fun MainActivity.permanentClosure() {
    memberForm(tr("注销账户"), ::accountDetails) {
        val current = field(tr("当前密码"), PASS)
        val info = tr("注销后无法恢复，剩余套餐权益失效。系统将移除邮箱和头像，保留交易、审计及服务记录。")
        txt(info, 14, hint, 14)
        btn(tr("注销账户"), danger = true) {
            if (current.text.isEmpty()) fail("invalid_input")
            else
                confirm(tr("确认永久注销？"), info, tr("确认注销")) {
                    call(
                        "closeAccount",
                        obj("password" to current.text.toString(), "confirm" to true),
                    ) {
                        forgetLogin()
                        closeAccount()
                        notice(tr("账户已注销"))
                    }
                }
        }
    }
}
