package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.widget.Toast
import java.io.File
import java.lang.ref.WeakReference
import java.security.MessageDigest
import org.json.JSONObject

// Only PackageInstaller receives this explicit, non-exported callback.
// No remote data is interpreted as an Android intent.
class UpdateResult : BroadcastReceiver() {
    companion object {
        var active: WeakReference<MainActivity>? = null
    }

    @Suppress("DEPRECATION")
    override fun onReceive(context: Context, intent: Intent) {
        val id = intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1)
        if (id < 0 || intent.action != context.packageName + ".INSTALL." + id) return
        val installer = context.packageManager.packageInstaller
        val message = when (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, -1)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val prompt = intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT)
                val host = active?.get()
                if (prompt != null && host != null && host.foreground && !host.isFinishing &&
                    !host.isDestroyed && installer.getSessionInfo(id)?.appPackageName == context.packageName &&
                    runCatching { host.startActivity(prompt) }.isSuccess
                ) return
                runCatching { installer.abandonSession(id) }
                tr("未能完成安装，请检查系统提示后重试。")
            }
            PackageInstaller.STATUS_SUCCESS -> return
            PackageInstaller.STATUS_FAILURE_ABORTED -> tr("取消安装")
            else -> tr("未能完成安装，请检查系统提示后重试。")
        }
        Toast.makeText(context, message, Toast.LENGTH_LONG).show()
    }
}

private fun MainActivity.updateFailure(code: String) {
    if (isDestroyed || isFinishing) return
    fail(code)
    // A withdrawn mandatory update should not leave its blocking page visible.
    if (code == "update_changed") checkUpdates(false)
}

private fun transferError(reply: JSONObject) = when (reply.optString("reason")) {
    "size", "digest" -> tr("文件校验失败，请重新下载。")
    "certificate" -> tr("下载服务的证书无效。")
    "storage" -> tr("无法保存安装包，请检查可用空间。")
    "http" -> tr("下载失败 · HTTP {0}", reply.optInt("http"))
    else -> tr("下载失败，请检查网络后重试。")
}

fun MainActivity.startDownload(update: JSONObject = remote.part("update")) {
    if (download?.isShowing == true || isFinishing || isDestroyed) return
    val shown = update.part("artifact")
    val current = remote.part("update")
    if (update.optLong("build") != current.optLong("build") ||
        shown.optString("sha256") != current.part("artifact").optString("sha256") ||
        shown.optString("format") != "apk") {
        fail("update_changed")
        return
    }
    val target = obj("revision" to remote.optLong("update_revision", remote.optLong("revision")), "build" to update.getLong("build"))
    ApkPrefetch.takeOver(update.getLong("build"))
    var running = true
    val box = AlertDialog.Builder(this)
        .setTitle(update.releaseTitle())
        .setMessage(tr("正在下载 {0}%", 0))
        .setNegativeButton(tr("取消下载"), null)
        .setCancelable(false)
        .show()
    download = box
    box.setOnDismissListener {
        if (download === box) download = null
        if (running) {
            Core.worker.execute { runCatching { Core.call("updateCancel", target) } }
        }
    }
    fun poll(op: String) {
        if (!box.isShowing || isDestroyed || isFinishing) return
        Core.worker.execute {
            val response = runCatching { Core.call(op, target) }
            Core.main.post {
                if (!box.isShowing || isDestroyed || isFinishing) return@post
                val reply = response.getOrNull()
                when (reply?.optString("state")) {
                    "downloading" -> {
                        val n = reply.optLong("received")
                        val total = maxOf(reply.optLong("total"), 1L)
                        box.setMessage(
                            if (n >= total) tr("正在校验安装包")
                            else tr("正在下载 {0}%", 100 * n / total)
                        )
                        Core.main.postDelayed({ poll("updateState") }, 400)
                    }
                    "ready" -> {
                        running = false
                        box.dismiss()
                        confirmUpgrade(target, update)
                    }
                    else -> {
                        running = false
                        box.dismiss()
                        if (reply != null) notice(transferError(reply))
                        else updateFailure((response.exceptionOrNull() as? Failure)?.code ?: "unavailable")
                    }
                }
            }
        }
    }
    poll("updateStart")
}

private fun MainActivity.confirmUpgrade(target: JSONObject, update: JSONObject) {
    if (isFinishing || isDestroyed) return
    AlertDialog.Builder(this)
        .setTitle(tr("已验证安装包"))
        .setMessage("FastCat " + update.getString("version"))
        .setPositiveButton(tr("安装更新")) { _, _ -> installConfirmed(target, update) }
        .setNegativeButton(if (update.optBoolean("required")) tr("取消") else tr("稍后更新"), null)
        .show()
}

fun MainActivity.resumeInstall() {
    val target = pendingInstall ?: return
    pendingInstall = null
    val update = remote.part("update")
    when {
        !packageManager.canRequestPackageInstalls() -> fail("permission_denied")
        remote.optLong("update_revision", remote.optLong("revision")) != target.optLong("revision") ||
            update.optLong("build") != target.optLong("build") -> fail("update_changed")
        else -> confirmUpgrade(target, update)
    }
}

@Suppress("DEPRECATION")
private fun MainActivity.installConfirmed(target: JSONObject, update: JSONObject) {
    if (!packageManager.canRequestPackageInstalls()) {
        AlertDialog.Builder(this)
            .setMessage(tr("需要在系统设置中允许 FastCat 安装本次更新。"))
            .setPositiveButton(tr("前往设置")) { _, _ ->
                val action = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + packageName))
                pendingInstall = target
                if (runCatching { startActivityForResult(action, 815) }.isFailure) {
                    pendingInstall = null
                    fail("permission_denied")
                }
            }
            .setNegativeButton(tr("稍后更新"), null)
            .show()
        return
    }
    val ctx = applicationContext
    Core.worker.execute {
        val result = runCatching {
            val ready = Core.call("updateReady", target)
            val apk = File(ready.getString("path"))
            val artifact = update.getJSONObject("artifact")
            check(apk.canonicalFile.parentFile == File(ctx.cacheDir, "updates").canonicalFile)
            check(apk.length() == artifact.getLong("size"))
            stagePackage(ctx, apk, target.getLong("build"), artifact.getString("sha256"))
        }
        Core.main.post {
            when (val e = result.exceptionOrNull()) {
                null -> Unit
                is Failure -> updateFailure(e.code)
                is IllegalStateException -> notice(tr("安装包不匹配，请重新检查。"))
                else -> notice(tr("未能完成安装，请检查系统提示后重试。"))
            }
        }
    }
}

// Recheck the exact bytes copied to the session. Android enforces the
// installed application's signing identity and requests the user's consent.
@Suppress("DEPRECATION")
private fun stagePackage(ctx: Context, apk: File, build: Long, expected: String) {
    val info = checkNotNull(ctx.packageManager.getPackageArchiveInfo(apk.absolutePath, 0))
    val number = if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()
    check(info.packageName == ctx.packageName && number == build && number > BuildConfig.VERSION_CODE)
    val installer = ctx.packageManager.packageInstaller
    val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
    params.setAppPackageName(ctx.packageName)
    params.setSize(apk.length())
    if (Build.VERSION.SDK_INT >= 31) params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
    val id = installer.createSession(params)
    try {
        installer.openSession(id).use { session ->
            val digest = MessageDigest.getInstance("SHA-256")
            session.openWrite("base.apk", 0, apk.length()).use { sink ->
                apk.inputStream().use { file ->
                    java.security.DigestInputStream(file, digest).use { it.copyTo(sink) }
                }
                session.fsync(sink)
            }
            check(digest.digest().joinToString("") { "%02x".format(it) } == expected)
            val result = Intent(ctx, UpdateResult::class.java).setAction(ctx.packageName + ".INSTALL." + id)
            val mutable = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
            val status = PendingIntent.getBroadcast(ctx, id, result, PendingIntent.FLAG_UPDATE_CURRENT or mutable)
            session.commit(status.intentSender)
        }
    } catch (e: Exception) {
        runCatching { installer.abandonSession(id) }
        throw e
    }
}
