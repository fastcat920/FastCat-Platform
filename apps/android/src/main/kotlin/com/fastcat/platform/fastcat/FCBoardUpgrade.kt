package com.fastcat.platform.fastcat

import android.content.Context
import android.widget.CheckBox

private const val oldKey = "flutter.xboard_token"
private const val finished = "legacy-login-finished"

private fun Context.oldPrefs() = getSharedPreferences("FlutterSharedPreferences", Context.MODE_PRIVATE)
private fun Context.upgradeState() = getSharedPreferences("fastcat-upgrade", Context.MODE_PRIVATE)

internal fun MainActivity.canContinueLegacy(): Boolean =
    !logged && !Core.lab && remote.optBoolean("legacy_login") &&
        !upgradeState().getBoolean(finished, false) && oldPrefs().contains(oldKey)

internal fun MainActivity.continueLegacyLogin(consent: CheckBox) {
    if (!consent.isEnabled || !consent.isChecked || !canContinueLegacy()) return
    work({
        val value = runCatching { oldPrefs().getString(oldKey, null) }.getOrNull()
        if (value.isNullOrEmpty()) throw Failure("unauthorized")
        // The vault is committed in Core.dispatch before the response is returned.
        Core.call("legacyLogin", obj("credential" to value)).also {
            if (!it.optBoolean("logged")) throw Failure("unauthorized")
            upgradeState().edit().putBoolean(finished, true).apply()
        }
    }, error = { code ->
        if (code == "unauthorized") {
            notice(tr("旧版登录已失效，请使用邮箱和密码登录。"))
        } else fail(code)
    }) {
        savedLogin = null
        state = it
        restoreCounts()
        modal?.dismiss()
        refresh()
        watchInbox()
    }
}
