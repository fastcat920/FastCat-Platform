package com.fastcat.platform.fastcat

import android.view.View
import org.json.JSONObject
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

// Only read-only member destinations use this lane. Core.worker still owns
// writes, tunnel changes, diagnostics and all persistence of the native vault.
internal object MenuReads {
    private val reads = Executors.newFixedThreadPool(2)
    private val cancellations = Executors.newSingleThreadExecutor()

    fun load(
        view: View,
        scope: String,
        op: String,
        args: JSONObject,
        complete: (Result<JSONObject>, cacheable: Boolean, revoked: Boolean) -> Unit,
    ) {
        val local = op in setOf("tools", "mediaList", "dnsPreferences", "diagnosticHistory")
        val executor = if (local) Core.worker else reads
        val engine = Core.engine
        val id = key()
        val left = AtomicBoolean()
        val listener = object : View.OnAttachStateChangeListener {
            override fun onViewAttachedToWindow(v: View) = Unit
            override fun onViewDetachedFromWindow(v: View) {
                v.removeOnAttachStateChangeListener(this)
                left.set(true)
                if (!local) cancellations.execute {
                    engine?.invoke("menuCancel", JSONObject.quote(id))
                }
            }
        }
        view.addOnAttachStateChangeListener(listener)
        executor.execute {
            if (left.get() || engine !== Core.engine) return@execute
            var cacheable = true
            fun read(name: String): JSONObject {
                if (left.get()) throw Failure("cancelled")
                val request = obj("id" to id, "scope" to scope, "op" to name, "args" to args)
                val raw = engine?.invoke("menuRead", request.toString()) ?: throw Failure("configuration")
                cacheable = raw.length <= 512 * 1024
                return Core.read(raw)
            }
            val result = runCatching {
                if (local) Core.call(op, args) else read(op).apply {
                    if (op == "noticePreferences") {
                        val bot = try { read("noticeBot") } catch (e: Failure) {
                            if (e.code == "unauthorized") throw e
                            obj()
                        }
                        put("bot", bot)
                    }
                }
            }
            val unauthorized = (result.exceptionOrNull() as? Failure)?.code == "unauthorized"
            fun deliver() {
                // savedSession takes the SDK lock. Never wait for it on the UI thread.
                val revoked = unauthorized && engine?.savedSession().isNullOrEmpty()
                Core.main.post {
                    view.removeOnAttachStateChangeListener(listener)
                    if (engine === Core.engine) complete(result, cacheable, revoked)
                }
            }
            if (!local && unauthorized) {
                // Persist a revoked session and shut down a stale tunnel via
                // the usual owner, even if the requesting page has gone away.
                Core.worker.execute {
                    if (engine === Core.engine) runCatching { Core.call("status") }
                    deliver()
                }
            } else deliver()
        }
    }
}
