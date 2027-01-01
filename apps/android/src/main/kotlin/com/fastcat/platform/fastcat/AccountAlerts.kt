package com.fastcat.platform.fastcat

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import android.media.AudioManager
import android.media.RingtoneManager
import org.json.JSONObject
import java.util.UUID

private const val alertAction = "fastcat.OPEN_NOTICE"
private const val channel = "fastcat_messages"
private const val quietChannel = "fastcat_messages_silent"
const val noticePermission = 319

// Start at the current inbox position. A quiet or already viewed event
// must never ring again when returning to the app or changing preferences.
internal class NoticeSounds {
    private var cursor: Long? = null
    private val delivered = linkedSetOf<String>()

    fun advance(latest: Long, message: Long, support: Long, reading: Boolean): Boolean {
        val previous = cursor
        cursor = maxOf(previous ?: 0, latest)
        return previous != null && (message > previous || (!reading && support > previous))
    }

    fun accept(key: String): Boolean {
        if (!delivered.add(key)) return false
        if (delivered.size > 64) delivered.remove(delivered.first())
        return true
    }
}

// Nothing from a remote payload is used as a URL, Activity name or account.
// A valid session must resolve the opaque message id before the app navigates.
object MobileAlerts {
    @Volatile var appInForeground = false
    @Volatile var readingChat = false
    @Volatile private var registrationLanguage: Boolean? = null
    private var sounds = NoticeSounds()

    private fun settings(context: Context) =
        context.getSharedPreferences("FastCat.notifications", Context.MODE_PRIVATE)
    private fun install(context: Context): String {
        val store = settings(context)
        return store.getString("installation",null) ?: UUID.randomUUID().toString().also {
            store.edit().putString("installation",it).apply()
        }
    }
    fun enabled(context: Context) = settings(context).getBoolean("enabled",false)
    fun available(context: Context) =
        context.getSystemService(NotificationManager::class.java).areNotificationsEnabled() &&
            (Build.VERSION.SDK_INT < 33 ||
                context.checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) ==
                PackageManager.PERMISSION_GRANTED)
    @Volatile private var registered = false
    @Volatile private var until = 0L
    @Volatile private var tokenRequest = false
    @Volatile private var permissionLost = false

    fun description(context: Context) = when {
        !enabled(context) -> tr("本机已关闭通知")
        !available(context) -> tr("系统通知未授权")
        registered -> tr("推送已连接")
        else -> tr("应用运行时接收")
    }

    fun choice(activity: MainActivity, enable: Boolean) {
        if (enable && Build.VERSION.SDK_INT >= 33 &&
            activity.checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED) {
            activity.requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS),noticePermission)
            return
        }
        if (enable && !available(activity)) {
            activity.notice(tr("系统通知未授权"))
            return
        }
        if (enable) {
            settings(activity).edit().putBoolean("enabled",true).apply()
            activity.syncAlerts()
            activity.preferences()
        } else {
            activity.call("noticeUnregister",obj("device_id" to install(activity))) {
                settings(activity).edit().putBoolean("enabled",false).apply()
                clear(activity)
                activity.syncAlerts()
                activity.preferences()
            }
        }
    }

    @Synchronized fun clear(context: Context) {
        lastBadge = null
        registrationLanguage = null
        sounds = NoticeSounds()
        registered=false
        until=0
        settings(context).edit().remove("active").apply()
        context.getSystemService(NotificationManager::class.java).cancel(channel,1)
    }

    fun refresh(context: Context) {
        if (!enabled(context)) return
        settings(context).edit().putBoolean("active",true).apply()
        if (!available(context)) {
            if (!permissionLost) {
                Core.worker.execute {
                    runCatching { Core.call("noticeUnregister",obj("device_id" to install(context))) }.onSuccess{
                        registered=false
                        permissionLost=true
                        until=0
                    }
                }
            }
            return
        }
        permissionLost=false
        if (registrationLanguage != null && registrationLanguage != InterfaceLanguage.usesEnglish()) until = 0
        if (System.currentTimeMillis()<until || tokenRequest || FirebaseApp.getApps(context).isEmpty()) return
        tokenRequest=true
        FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
            tokenRequest=false
            until=System.currentTimeMillis()+60_000
            if (task.isSuccessful) bind(context,task.result)
        }
    }
    fun bind(context:Context,token:String) {
        if(!enabled(context) || !available(context) || !settings(context).getBoolean("active",false))return
        val useEnglish = InterfaceLanguage.usesEnglish()
        Core.worker.execute {
            runCatching {
                if (Core.engine==null || Core.engine?.savedSession().isNullOrBlank() || !enabled(context))return@execute
                val payload=obj("device_id" to install(context),"provider" to "fcm","platform" to "android",
                    "token" to token,"enabled" to true,"language" to if(useEnglish)"en" else "zh")
                val result=Core.call("noticeRegister",payload)
                registrationLanguage = useEnglish
                registered=result.part("configured").optBoolean("fcm")
                if (!registered) Core.call("noticeUnregister",obj("device_id" to install(context)))
                until=System.currentTimeMillis()+if(registered)3_600_000L else 300_000L
            }
        }
    }
    fun local(context:Context) = enabled(context)&&available(context)&&!registered
    private var lastBadge: Int? = null

    // Android launchers reflect active notifications only. Never recreate a
    // dismissed notification or alert twice solely to update its count.
    @Synchronized fun badge(context: Context, total: Int) {
        if (total == lastBadge || !settings(context).getBoolean("active", false)) return
        val manager = context.getSystemService(NotificationManager::class.java)
        if (total <= 0) {
            manager.cancel(channel, 1)
        } else if (enabled(context) && available(context)) {
            val notice = manager.activeNotifications.firstOrNull { it.tag == channel && it.id == 1 }?.notification
            if (notice != null && notice.number != total) {
                val update = Notification.Builder.recoverBuilder(context, notice)
                    .setNumber(total).setOnlyAlertOnce(true).build()
                manager.notify(channel, 1, update)
            }
        }
        lastBadge = total
    }

    @Synchronized fun foreground(context: Context, delta: JSONObject, visible: Boolean, alerted: Boolean) {
        val fresh = sounds.advance(delta.optLong("cursor"), delta.optLong("message"), delta.optLong("support"), readingChat)
        if (!fresh || !visible || alerted) return
        val manager = context.getSystemService(NotificationManager::class.java)
        val audio = context.getSystemService(AudioManager::class.java)
        if (audio.ringerMode != AudioManager.RINGER_MODE_NORMAL ||
            manager.currentInterruptionFilter != NotificationManager.INTERRUPTION_FILTER_ALL) return
        val configured = manager.getNotificationChannel(channel)
        if (configured != null && (configured.importance < NotificationManager.IMPORTANCE_DEFAULT || configured.sound == null)) return
        runCatching {
            val sound = configured?.sound ?: RingtoneManager.getDefaultUri(RingtoneManager.TYPE_NOTIFICATION)
            RingtoneManager.getRingtone(context, sound)?.play()
        }
    }

    @Synchronized fun post(context: Context, id: Long, total: Int?, silent: Boolean, support: Boolean, key: String): Boolean {
        if (id < 0 || !enabled(context) || !available(context) || !settings(context).getBoolean("active",false)) return false
        if (total != null && total <= 0) {
            badge(context, 0)
            return false
        }
        if (!sounds.accept(key) || appInForeground || (support && readingChat)) return false
        val manager = context.getSystemService(NotificationManager::class.java)
        val target = if (silent) quietChannel else channel
        val settings = if (silent) {
            NotificationChannel(target, tr("静音消息"), NotificationManager.IMPORTANCE_LOW).apply {
                setSound(null, null)
                enableVibration(false)
            }
        } else NotificationChannel(target, tr("消息提醒"), NotificationManager.IMPORTANCE_DEFAULT)
        manager.createNotificationChannel(settings)
        val intent=Intent(context,MainActivity::class.java).apply {
            action=alertAction
            putExtra("message",id)
            putExtra("binding",install(context))
            flags=Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        val pending=PendingIntent.getActivity(context,5501,intent,PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        val count = total ?: 1
        val notice=Notification.Builder(context,target).setNumber(count).setSmallIcon(R.drawable.cat).setContentTitle(tr("快猫"))
            .setVisibility(Notification.VISIBILITY_PRIVATE).setContentText(if (support) tr("客服有一条新回复") else tr("有一条新消息")).setAutoCancel(true)
            .setContentIntent(pending).build()
        manager.notify(channel,1,notice)
        lastBadge = count
        return !silent
    }
    fun take(context:Context,intent:Intent): Long? {
        if(intent.action!=alertAction || intent.getStringExtra("binding")!=install(context))return null
        intent.action=null
        return intent.getLongExtra("message",-1).takeIf{it>=0}
    }
}

class AccountMessagingService : FirebaseMessagingService() {
    override fun onNewToken(token:String) {
        InterfaceLanguage.load(applicationContext)
        MobileAlerts.bind(applicationContext,token)
    }
    override fun onMessageReceived(message:RemoteMessage) {
        val id=when(message.data["type"]){
            "notification"->message.data["messageId"]?.toLongOrNull()?.takeIf{it>0}
            "support.reply"->0L
            else->null
        } ?:return
        InterfaceLanguage.load(applicationContext)
        val support = id == 0L || message.data["support"] == "true"
        val key = if (id > 0) "notification/$id" else "chat/" + (message.data["messageId"] ?: message.messageId)
        MobileAlerts.post(applicationContext, id, message.data["unreadCount"]?.toIntOrNull(),
            message.data["silent"] == "true", support, key)
    }
}

internal fun MainActivity.applyUnread(value: org.json.JSONObject): Boolean {
    val n = value.optInt("unread").coerceAtLeast(0)
    val unified = value.optBoolean("rewards")
    val split = if (value.has("messageUnread")) value.optInt("messageUnread").coerceIn(0, n)
        else messageUnread?.takeIf { n == alertUnread }
    val changed = n != alertUnread || unified != unifiedRewards || split != messageUnread
    messageUnread = split
    unifiedRewards = unified
    alertUnread = n
    inboxCountReady = true
    if (changed) cacheCounts() else syncIcon()
    return changed
}

fun MainActivity.syncAlerts() {
    if (!foreground || !logged || mandatory || testing || alertPolling) return
    alertPolling=true
    val epoch=alertSession
    val lastStamp = announcementVersion
    MobileAlerts.refresh(applicationContext)
    Core.worker.execute {
        val response=runCatching { Core.call("noticeSync",obj("platform" to "android","local" to MobileAlerts.local(applicationContext))) }
        // Dismissing a prompt does not remove a pinned or unread item from the passive carousel.
        val delta = response.getOrNull()
        val supplement = if (delta != null && delta.optString("announcementVersion") != lastStamp &&
            delta.list("announcements").count { it.homeEligible(System.currentTimeMillis() / 1000) } < 5) {
            runCatching { Core.call("noticeAnnouncements").list() }.getOrNull()
        } else null
        Core.main.post {
            alertPolling=false
            if (!logged||epoch!=alertSession||isDestroyed||isFinishing) return@post
            val preview = homePreview
            val hadPreview = preview != null
            homePreview = null
            val value = response.getOrNull()
            if (value == null) {
                if (hadPreview) {
                    previewWriter.schedule()
                    if (tab == 0) render()
                }
                return@post
            }
            val countsChanged = applyUnread(value)
            val latest = value.optLong("latest")
            val incoming = latest != alertLatest
            alertLatest = latest
            val stamp = value.optString("announcementVersion")
            val changed = hadPreview || stamp != announcementVersion
            if (changed) {
                val now = System.currentTimeMillis() / 1000
                val current = (preview?.cards ?: homeNews).getOrNull(homeIndex)?.optString("id")
                homeNews = homeFeed(value.list("announcements"), supplement.orEmpty(), now)
                announcement = value.optJSONObject("announcement")?.takeIf { it.optString("level") in homeLevels }
                storeAnnouncement = value.optJSONObject("storeAnnouncement")
                if (preview != null) {
                    // Reuse text only if the server confirms the same article, round and revision.
                    val confirmed = currentBulletins(now).map { it.previewKey() }
                    for (card in preview.cards) {
                        val snippet = card.optString("snippet")
                        if (snippet.isNotBlank() && card.previewKey() in confirmed)
                            homePreviews.put(card.previewKey(), snippet)
                    }
                }
                if (homeNews.isNotEmpty() || supplement != null) announcementVersion = stamp
                homeIndex = homeNews.indexOfFirst { it.optString("id") == current }.coerceAtLeast(0)
                previewWriter.newsReceived()
            }
            if (changed || countsChanged || incoming) inboxSync?.invoke()
            if (changed && (tab == 0 || !busy && foreground && modal == null)) render()
            else if (countsChanged) renderUnread()
            fun includes(key: String, id: Long): Boolean {
                val ids = value.optJSONArray(key) ?: return false
                return (0 until ids.length()).any { ids.optLong(it) == id }
            }
            val alerts = value.optJSONArray("alerts")
            val alerted = if (alerts != null && alerts.length() > 0 && inboxSync == null) {
                val id = alerts.optLong(alerts.length() - 1)
                MobileAlerts.post(applicationContext, id, iconUnread, includes("silentAlerts", id),
                    includes("supportAlerts", id), "notification/$id")
            } else false
            value.optJSONObject("sound")?.let { MobileAlerts.foreground(applicationContext, it, foreground, alerted) }
            openAlert()
            if (!busy && foreground && modal == null) announcement?.takeIf { it.optString("level") == "urgent" }?.let { viewAnnouncement(it) }
        }
    }
}

fun MainActivity.openAlert() {
    if(!foreground||busy||mandatory||!logged||testing)return
    val id=MobileAlerts.take(this,intent)?:return
    if (id == 0L) {
        if (features.optBoolean("support")) chat() else accountMessages()
        return
    }
    call("noticePage",obj("message" to id)){page->
        val target=page.list().firstOrNull{it.optLong("id")==id}
        if(target==null) accountMessages() else readMessages(listOf(target),target.optString("destination"))
    }
}

