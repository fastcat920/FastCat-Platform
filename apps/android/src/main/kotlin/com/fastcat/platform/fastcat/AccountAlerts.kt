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
import java.util.Locale
import java.util.UUID

private const val alertAction = "fastcat.OPEN_NOTICE"
private const val channel = "fastcat_messages"
const val noticePermission = 319

// Nothing from a remote payload is used as a URL, Activity name or account.
// A valid session must resolve the opaque message id before the app navigates.
object MobileAlerts {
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

    fun clear(context: Context) {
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
        val useEnglish=InterfaceLanguage.choice=="en" ||
            (InterfaceLanguage.choice=="system" && Locale.getDefault().language=="en")
        Core.worker.execute {
            runCatching {
                if (Core.engine==null || Core.engine?.savedSession().isNullOrBlank() || !enabled(context))return@execute
                val payload=obj("device_id" to install(context),"provider" to "fcm","platform" to "android",
                    "token" to token,"enabled" to true,"language" to if(useEnglish)"en" else "zh")
                val result=Core.call("noticeRegister",payload)
                registered=result.part("configured").optBoolean("fcm")
                if (!registered) Core.call("noticeUnregister",obj("device_id" to install(context)))
                until=System.currentTimeMillis()+if(registered)3_600_000L else 300_000L
            }
        }
    }
    fun local(context:Context) = enabled(context)&&available(context)&&!registered
    fun post(context: Context,id: Long) {
        if (id<0 || !enabled(context) || !available(context) || !settings(context).getBoolean("active",false))return
        val manager=context.getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel(channel,tr("消息提醒"),NotificationManager.IMPORTANCE_DEFAULT))
        val intent=Intent(context,MainActivity::class.java).apply {
            action=alertAction
            putExtra("message",id)
            putExtra("binding",install(context))
            flags=Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        val pending=PendingIntent.getActivity(context,5501,intent,PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        val notice=Notification.Builder(context,channel).setSmallIcon(R.drawable.cat).setContentTitle("FastCat")
            .setVisibility(Notification.VISIBILITY_PRIVATE).setContentText(tr("有一条新消息")).setAutoCancel(true)
            .setContentIntent(pending).build()
        manager.notify(channel,1,notice)
    }
    fun take(context:Context,intent:Intent): Long? {
        if(intent.action!=alertAction || intent.getStringExtra("binding")!=install(context))return null
        intent.action=null
        return intent.getLongExtra("message",-1).takeIf{it>=0}
    }
}

class AccountMessagingService : FirebaseMessagingService() {
    override fun onNewToken(token:String) {
        MobileAlerts.bind(applicationContext,token)
    }
    override fun onMessageReceived(message:RemoteMessage) {
        val id=when(message.data["type"]){
            "notification"->message.data["messageId"]?.toLongOrNull()?.takeIf{it>0}
            "support.reply"->0L
            else->null
        } ?:return
        InterfaceLanguage.load(applicationContext)
        MobileAlerts.post(applicationContext,id)
    }
}

internal fun MainActivity.applyUnread(value: org.json.JSONObject): Boolean {
    val totals = value.part("unreadByTab")
    val tabs = TabCounts(totals.optInt("store"), totals.optInt("invite"), totals.optInt("profile"))
    val n = value.optInt("unread")
    val unified = value.optBoolean("rewards")
    val changed = n != alertUnread || unified != unifiedRewards || tabs != tabCounts
    tabCounts = tabs
    unifiedRewards = unified
    alertUnread = n
    return changed
}

fun MainActivity.syncAlerts() {
    if (!foreground || !logged || mandatory || testing || alertPolling) return
    alertPolling=true
    val epoch=alertSession
    MobileAlerts.refresh(applicationContext)
    Core.worker.execute {
        val response=runCatching { Core.call("noticeSync",obj("platform" to "android","local" to MobileAlerts.local(applicationContext))) }
        Core.main.post {
            alertPolling=false
            if (!logged||epoch!=alertSession||isDestroyed||isFinishing) return@post
            val value=response.getOrNull() ?: return@post
            val countsChanged = applyUnread(value)
            val stamp = value.optString("announcementVersion")
            val changed = stamp != announcementVersion
            if (!busy && foreground && modal == null) announcementVersion = stamp
            announcement = value.optJSONObject("announcement")?.takeIf {
                it.optString("level") in setOf("important", "urgent", "maintenance")
            }
            storeAnnouncement = value.optJSONObject("storeAnnouncement")
            if ((changed || countsChanged) && !busy && foreground) render()
            value.optJSONArray("alerts")?.let {
                if(it.length()>0)MobileAlerts.post(applicationContext,it.optLong(it.length()-1))
            }
            openAlert()
            if (!busy && foreground && modal == null) announcement?.let { viewAnnouncement(it) }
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

