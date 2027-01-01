package com.fastcat.platform.fastcat

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.net.VpnService
import android.os.ParcelFileDescriptor
import android.system.Os
import android.system.OsConstants
import android.system.StructPollfd
import java.io.FileInputStream
import java.io.FileOutputStream
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.concurrent.thread
import org.json.JSONObject

class Tunnel : VpnService() {
    companion object {
        @Volatile var current: Tunnel? = null
        val running
            get() = current != null
    }

    @Volatile private var wakeWriter: ParcelFileDescriptor? = null
    private val stopped = AtomicBoolean(false)
    @Volatile private var tunnel: ParcelFileDescriptor? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (current != null) return START_NOT_STICKY
        current = this
        InterfaceLanguage.load(this)
        val notices = getSystemService(NotificationManager::class.java)
        notices.createNotificationChannel(
            NotificationChannel("fcp", "VPN", NotificationManager.IMPORTANCE_LOW).apply { setShowBadge(false) }
        )
        val open =
            PendingIntent.getActivity(
                this,
                0,
                Intent(this, MainActivity::class.java),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
        startForeground(
            7254,
            Notification.Builder(this, "fcp")
                .setSmallIcon(android.R.drawable.ic_lock_lock)
                .setContentTitle(tr("快猫"))
                .setContentText(if (Core.lab) tr("本地 VPN 演练") else tr("VPN 服务运行中"))
                .setOngoing(true)
                .setContentIntent(open)
                .build(),
        )
        val args = intent?.getStringExtra("connection")
        val reply = Core.pending
        Core.pending = null
        Core.worker.execute {
            val msg = runCatching { establish(requireNotNull(args)) }.getOrElse { Core.unavailable }
            if (JSONObject(msg).has("error")) shutdown()
            reply?.invoke(msg)
        }
        return START_NOT_STICKY
    }

    private fun establish(body: String): String {
        val core = requireNotNull(Core.engine)
        val result = Core.invoke("connect", body)
        if (JSONObject(result).has("error")) return result
        val builder =
            Builder()
                .setSession(tr("快猫"))
                .setMtu(1400)
                .addAddress("100.69.0.1", 32)
                .addAddress("fd52:fc::1", 128)
        val config = JSONObject(body)
        val only = !Core.lab && config.optBoolean("onlySelected")
        if (!only) builder.addDisallowedApplication(packageName)
        if (Core.lab) {
            // Only the explicitly queried lab resolver and its first A/AAAA records.
            // Never set a system DNS server or capture unrelated app traffic here.
            builder
                .addRoute("100.69.0.2", 32)
                .addRoute("198.18.0.1", 32)
                .addRoute("fd52:fc:1::1", 128)
        } else {
            builder.addRoute("0.0.0.0", 0).addRoute("::", 0).addDnsServer("100.69.0.2")
            var added = 0
            val excluded = config.optJSONArray("exclude")
            if (excluded != null) {
                require(excluded.length() <= 100)
                for (i in 0 until excluded.length()) {
                    val id = excluded.getString(i)
                    if (id == packageName) continue
                    try {
                        if (only) builder.addAllowedApplication(id) else builder.addDisallowedApplication(id)
                        added++
                    }
                    catch (_: android.content.pm.PackageManager.NameNotFoundException) { /* uninstalled */ }
                }
            }
            require(!only || added > 0)
        }
        check(!stopped.get())
        val fd = requireNotNull(builder.establish())
        tunnel = fd
        if (stopped.get()) {
            fd.close()
            error("stopped")
        }
        thread(name = "FastCat-in") {
            try {
                val reader = FileInputStream(fd.fileDescriptor)
                val poll =
                    StructPollfd().apply {
                        this.fd = fd.fileDescriptor
                        events = OsConstants.POLLIN.toShort()
                    }
                val (wakeReader, writer) = ParcelFileDescriptor.createPipe()
                wakeWriter = writer
                wakeReader.use {
                    try {
                        val wake = StructPollfd().apply {
                            this.fd = wakeReader.fileDescriptor
                            events = OsConstants.POLLIN.toShort()
                        }
                        val packets = arrayOf(poll, wake)
                        val b = ByteArray(1400)
                        while (!stopped.get()) {
                            if (Os.poll(packets, -1) <= 0) continue
                            if (wake.revents.toInt() != 0 || stopped.get()) break
                            val n = reader.read(b)
                            if (n < 0) break
                            if (n > 0) core.writePacketN(b, n.toLong())
                        }
                    } finally {
                        writer.close()
                        wakeWriter = null
                    }
                }
            } catch (_: Exception) {
                // The file descriptor is closed by the system on VPN revocation.
            } finally {
                shutdown()
            }
        }
        thread(name = "FastCat-out") {
            try {
                val writer = FileOutputStream(fd.fileDescriptor)
                val b = ByteArray(1400)
                while (!stopped.get()) {
                    val n = core.readInto(b, true).toInt()
                    if (n <= 0) break
                    writer.write(b, 0, n)
                }
            } catch (_: Exception) {
                // The system may already have revoked the tunnel.
            } finally {
                shutdown()
            }
        }
        Core.main.postDelayed(heartbeat, 20_000)
        return result
    }

    // Only the single Core.worker reads or writes covered. A fresh ticket
    // limits coalescing to this service instance and this particular queue wait.
    internal class Heartbeat {
        var covered = false
    }

    @Volatile
    internal var pendingHeartbeat: Heartbeat? = null
        private set

    // Keep grant renewal and signed configuration refresh alive when the
    // activity is backgrounded. Only one check may be queued at a time.
    private val heartbeat =
        object : Runnable {
            override fun run() {
                if (stopped.get() || current !== this@Tunnel) return
                val ticket = Heartbeat()
                pendingHeartbeat = ticket
                Core.worker.execute {
                    pendingHeartbeat = null
                    if (stopped.get() || current !== this@Tunnel) return@execute
                    var nextCheck = 20_000L
                    val ok =
                        ticket.covered ||
                            runCatching {
                                val state = Core.call("health")
                                nextCheck = if (state.optBoolean("recovering")) 10_000L else 30_000L
                                state.optBoolean("connected")
                            }
                                .getOrDefault(false)
                    if (!ok) shutdown() else if (!stopped.get()) Core.main.postDelayed(this, nextCheck)
                }
            }
        }

    fun shutdown() {
        if (!stopped.compareAndSet(false, true)) return
        Core.main.removeCallbacks(heartbeat)
        runCatching { wakeWriter?.close() }
        runCatching { tunnel?.close() }
        Core.worker.execute {
            Core.engine?.invoke("disconnect", "{}")
            Core.main.post {
                if (current === this) current = null
                stopForeground(STOP_FOREGROUND_REMOVE)
                stopSelf()
            }
        }
    }

    override fun onRevoke() {
        shutdown()
    }

    override fun onDestroy() {
        shutdown()
        super.onDestroy()
    }
}
