package com.fastcat.platform.fastcat

import android.app.TimePickerDialog
import android.widget.LinearLayout
import android.widget.Switch
import java.util.Locale
import java.util.TimeZone
import org.json.JSONArray
import org.json.JSONObject

fun MainActivity.accountMessages(before:Long=0,previous:List<Long> = emptyList()) {
    work({
        val response=Core.call("noticePage",obj("before" to before))
        val received=response.list().filter { it.optLong("received")==0L }.map {it.getLong("id")}
        if(received.isNotEmpty())Core.call("noticeReceipt",obj("ids" to JSONArray(received),"read" to false))
        response
    }){ page ->
        val messages=page.list()
        val unread=messages.filter{it.optLong("read")==0L}
        unifiedRewards=page.optBoolean("rewards")
        alertUnread=page.optInt("unread")
        sheet(tr("消息中心"),onDismiss={if(logged && !isDestroyed && !isFinishing)render()}) {
            panel {
                menu(tr("全部公告")) { announcements() }
                menu(tr("通知偏好"),MobileAlerts.description(context)){preferences()}
                if(!unifiedRewards && snapshot.part("marketing").list().isNotEmpty()){
                    menu(tr("旧版权益消息"),snapshot.part("marketing").optInt("unread").toString()){marketingInbox()}
                }
            }
            if(unread.isNotEmpty())btn(tr("本页标为已读")){ readMessages(unread,"",before,previous) }
            if(messages.isEmpty())txt(tr("暂无消息"),15,hint,20)
            messages.forEach{v->
                panel{
                    val marker=if(v.optLong("read")==0L)"● " else ""
                    menu(marker+v.optString("title"),day(v.optLong("created"))){readMessages(listOf(v),v.optString("destination"),before,previous)}
                    if(v.optString("body").isNotBlank())txt(v.optString("body"),14,hint,5)
                }
            }
            if(previous.isNotEmpty())btn(tr("上一页")){accountMessages(previous.last(),previous.dropLast(1))}
            if(messages.size==50)btn(tr("加载更早消息")){accountMessages(messages.last().getLong("id"),previous+before)}
            btn(tr("刷新消息")){accountMessages()}
        }
    }
}

fun MainActivity.readMessages(items:List<JSONObject>,destination:String,before:Long=0,previous:List<Long> = emptyList()) {
    if (destination == "announcement") {
        val resource = items.singleOrNull()?.optString("resource").orEmpty()
        if (resource.isNotEmpty()) { openAnnouncement(resource); return }
    }
    val ids=items.filter{it.optLong("read")==0L}.map{it.getLong("id")}
    fun follow(){
        alertUnread=(alertUnread-ids.size).coerceAtLeast(0)
        if (destination != "support" || !features.optBoolean("support")) modal?.dismiss()
        if(destination.isNotEmpty() && items.singleOrNull()?.optString("kind") == "client.update") checkUpdates(true)
        else when(destination){
            "store","home","invite"->{tab=when(destination){"store"->1;"invite"->2;else->0};render()}
            "coupons"->coupons()
            "gifts"->giftHistory()
            "orders"->records("orders")
            "devices"->devices()
            "support"->if(features.optBoolean("support"))chat() else accountMessages()
            else->accountMessages(before,previous)
        }
        syncAlerts()
    }
    if(ids.isEmpty()) follow() else call("noticeReceipt",obj("ids" to JSONArray(ids),"read" to true)){follow()}
}

private fun LinearLayout.choice(title:String,checked:Boolean,action:(Boolean)->Unit){
    slot(Switch(context).apply {
        text=title
        isChecked=checked
        setTextColor(context.ink)
        minHeight=context.dp(50)
        setOnCheckedChangeListener{_,value->action(value)}
    })
}
private fun JSONArray?.tags():MutableSet<String>{
    val result=mutableSetOf<String>()
    if(this!=null) for(i in 0 until length())result.add(getString(i))
    return result
}

fun MainActivity.preferences() {
    work({
        val profile=Core.call("noticePreferences")
        profile.put("bot",runCatching { Core.call("noticeBot") }.getOrDefault(obj()))
    }){profile ->
        val p=profile.part("preferences")
        val disabled=p.optJSONArray("disabled").tags()
        val muted=p.optJSONArray("muted").tags()
        val bot=profile.part("bot")
        var start=p.optInt("quietStart")
        var end=p.optInt("quietEnd")
        var offset=p.optInt("offset")
        var english=p.optString("language")=="en"
        sheet(tr("通知偏好")){
            panel{
                txt(tr("本机通知"),16,bold=true)
                txt(MobileAlerts.description(context),14,hint,6)
                val on=MobileAlerts.enabled(context)
                btn(if(on)tr("关闭本机通知")else tr("开启本机通知")){
                    MobileAlerts.choice(this@preferences,!on)
                }
            }
            panel{
                txt(tr("接收通知"),16,bold=true)
                fun channel(title:String,tag:String) {
                    choice(title,tag !in disabled){if(it)disabled.remove(tag)else disabled.add(tag)}
                }
                channel(tr("客户端推送"),"push")
                channel(tr("邮件通知"),"mail")
                channel(tr("Telegram 私聊"),"telegram")
                choice(tr("英文"),english){english=it}
            }
            panel{
                txt(tr("消息类型"),16,bold=true)
                fun topic(title:String,vararg tags:String) {
                    choice(title,tags.any{it !in muted}){ enabled ->
                        if(enabled)muted.removeAll(tags.toSet())else muted.addAll(tags)
                    }
                }
                topic(tr("安全与设备"),"account.welcome","account.security","account.device","account.revoked","account.rights")
                topic(tr("套餐与流量"),"plan.expiring","plan.changed","plan.expired","traffic.low","traffic.empty","traffic.reset")
                topic(tr("订单与支付"),"order.paid","order.refund")
                topic(tr("在线客服"),"support.reply")
                topic(tr("公告提醒"),"announcement.normal","announcement.important","announcement.urgent")
                choice(tr("接收营销公告提醒"),p.optBoolean("announcementMarketing")){p.put("announcementMarketing",it)}
                topic(tr("权益与活动"),"marketing.coupon","marketing.gift","marketing.referral","marketing.promotion","marketing.expiry","marketing.update")
            }
            panel{
                txt(tr("免打扰"),16,bold=true)
                fun clock(n:Int)=String.format(Locale.ROOT,"%02d:%02d",n/60,n%60)
                fun time(title:String,read:()->Int,write:(Int)->Unit){
                    val field=action(title+" · "+clock(read())){}
                    field.setOnClickListener{
                        TimePickerDialog(context,{_,h,m->
                            write(h*60+m)
                            field.text=title+" · "+clock(read())
                        },read()/60,read()%60,true).show()
                    }
                    slot(field,top=12)
                }
                time(tr("开始时间"),{start}){start=it}
                time(tr("结束时间"),{end}){end=it}
                fun zoneLabel()=tr("当前时区 UTC{0}",(if(offset<0) "-" else "+")+clock(kotlin.math.abs(offset)))
                val zone=label(zoneLabel(),14,hint)
                slot(zone,top=8)
                btn(tr("使用本机时区")){
                    offset=TimeZone.getDefault().getOffset(System.currentTimeMillis())/60000
                    zone.text=zoneLabel()
                }
                txt(tr("时间相同时关闭免打扰，消息中心仍会保留提醒。"),14,hint,8)
            }
            btn(tr("保存设置"),primary=true){
                p.put("disabled",JSONArray(disabled)).put("muted",JSONArray(muted))
                    .put("quietStart",start).put("quietEnd",end).put("offset",offset).put("language",if(english)"en" else "zh")
                call("noticeSave",obj("preferences" to p,"revision" to profile.getLong("revision"))){
                    notice(tr("接收设置已保存"))
                    accountMessages()
                }
            }
            if(bot.optBoolean("enabled")||bot.optBoolean("linked")){
                panel{
                    if(bot.optBoolean("linked")){
                        btn(tr("解除 Telegram 绑定")){
                            confirm(tr("解除 Telegram 绑定"),tr("确认解绑")){
                                call("noticeUnlink",obj("confirmed" to true)){preferences()}
                            }
                        }
                    }else{
                        btn(tr("绑定 Telegram")){
                            call("noticeLink",obj("confirmed" to true)){reply->
                                val uri=android.net.Uri.parse(reply.optString("url"))
                                if(uri.scheme=="https"&&uri.host=="t.me"){notice(tr("请在 5 分钟内通过 Telegram 确认绑定。"));open(uri.toString())}
                            }
                        }
                    }
                }
            }
            btn(tr("返回消息中心")){accountMessages()}
        }
    }
}
