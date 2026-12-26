package com.fastcat.platform.fastcat

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import org.json.JSONObject

// The user and publisher must both opt in. Keep only the application context.
// A foreground download takes over the SDK's existing transfer without ever
// handing the system installer a file in the background.
object ApkPrefetch {
    private var active: JSONObject? = null
    private var attempted = 0L
    private var ready = 0L

    fun enabled(context: Context) =
        context.getSharedPreferences("updates", Context.MODE_PRIVATE).getBoolean("unmetered", false)

    fun enable(context: Context, on: Boolean) {
        context.getSharedPreferences("updates", Context.MODE_PRIVATE).edit().putBoolean("unmetered", on).apply()
        if (!on) {
            stop()
            if (attempted != ready) attempted = 0L
        }
    }

    private fun unmetered(context: Context) = runCatching {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        val caps = cm.getNetworkCapabilities(cm.activeNetwork) ?: return@runCatching false
        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) &&
            caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
    }.getOrDefault(false)

    fun downloaded(build: Long) = build > 0 && build == ready

    fun takeOver(build: Long) {
        attempted = build
        active = null
    }

    fun stop() {
        val target = active ?: return
        active = null
        attempted = 0
        Core.worker.execute { runCatching { Core.call("updateCancel", target) } }
    }

    fun check(context: Context, remote: JSONObject) {
        val update = remote.part("update")
        val build = update.optLong("build")
        val revision = remote.optLong("update_revision")
        val allowed = build > 0 && revision > 0 && remote.optBoolean("remind") &&
            update.part("prompt").optBoolean("background") && update.part("artifact").optString("format") == "apk" &&
            enabled(context)
        if (!allowed || active?.optLong("revision") != revision) stop()
        if (!allowed || attempted == build || active != null || !unmetered(context)) return
        val target = obj("build" to build, "revision" to revision)
        attempted = build
        active = target
        poll(context.applicationContext, target, "updateStart")
    }

    private fun poll(context: Context, target: JSONObject, op: String) {
        if (active !== target) return
        if (!enabled(context) || !unmetered(context)) {
            stop()
            return
        }
        Core.worker.execute {
            val state = runCatching { Core.call(op, target).optString("state") }.getOrNull()
            Core.main.post {
                if (active !== target) return@post
                if (state == "downloading") {
                    Core.main.postDelayed({ poll(context, target, "updateState") }, 1000)
                } else {
                    active = null
                    if (state == "ready") {
                        ready = target.getLong("build")
                        UpdateResult.active?.get()?.showPrefetchedUpdate()
                    }
                }
            }
        }
    }
}

fun JSONObject.releaseTitle(): String {
    val title = part("prompt").optString("title")
    val version = optString("version")
    return if (title.isBlank()) tr("发现新版本 {0}", version) else "$title · $version"
}
