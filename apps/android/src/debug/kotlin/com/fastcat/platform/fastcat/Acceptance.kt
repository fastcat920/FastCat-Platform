package com.fastcat.platform.fastcat

import java.io.File

// Debug variant only. No credentials, endpoint overrides or personal traffic
// can be injected through the acceptance launcher.
fun MainActivity.exercise(resume: Boolean) {
    check(BuildConfig.DEBUG && Core.lab)
    val report = File(cacheDir, "native-lab.txt")
    var stage = "remote"
    fun save(result: String) {
        report.writeText("${BuildConfig.VERSION_CODE} $result\n")
    }
    save("running")
    work(
        {
            // The first business request should adopt a new revision without a manual check.
            val restored = if (resume) Core.call("overview") else null
            val feed = Core.call("status").part("remote")
            check(
                feed.optString("digest").length == 64 &&
                    feed.optInt("revision") in 1..2 &&
                    feed.part("features").optString("latency") ==
                        (if (feed.optInt("revision") == 2) "icon" else "number")
            )
            stage = "identity"
            if (!resume) {
                if (logged) Core.call("logout")
                val credentials = obj("email" to key() + "@example.invalid", "password" to key())
                stage = "register"
                Core.call("register", credentials)
                stage = "login"
                Core.call("login", credentials)
                stage = "avatar"
                Core.call("avatar", obj("image" to "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="))
                stage = "quote"
                val cart = obj("action" to "purchase", "plan" to "pair", "months" to 1)
                val q = Core.call("quote", cart)
                check(q.optInt("payable") == 1900)
                stage = "checkout"
                val order =
                    Core.call(
                        "checkout",
                        obj(
                            "cart" to cart,
                            "expected" to q.optString("version"),
                            "expires" to q.optLong("valid_until"),
                            "key" to key(),
                        ),
                    )
                check(
                    Core.call("pay", obj("id" to order.optString("id"))).optString("state") ==
                        "paid"
                )
            } else check(logged)
            stage = "overview"
            var snap = restored ?: Core.call("overview")
            check(
                snap.list("devices").size == 1 && snap.part("account").optString("plan") == "pair"
            )
            check(Core.call("orders").list().single().optString("state") == "paid")
            check(snap.part("account").optString("avatar").startsWith("/9j/"))
            stage = "membership"
            check(snap.part("summary").optBoolean("active"))
            val offer = snap.list("store").single { it.optString("plan") == "pair" }.part("offer")
            check(offer.list("periods").first().optLong("total") == 1900L)
            check(offer.part("lowest").optLong("monthly") == 1330L)
            check(snap.optString("invite_url").startsWith("https://"))
            check(Core.call("invites", obj("page" to 1)).list().isEmpty())
            stage = "traffic"
            val usage = Core.call("traffic")
            check(usage.optLong("quota") > 0 && usage.optLong("quota") == snap.part("account").optLong("quota"))
            check(usage.optLong("used") == snap.part("account").optLong("used") && usage.list("days").size <= 30)
            stage = "notifications"
            var notices = Core.call("noticeFeed")
            for (attempt in 0 until 12) {
                if (notices.list().any { !it.optString("kind").startsWith("marketing.") }) break
                Thread.sleep(300)
                notices = Core.call("noticeFeed")
            }
            check(notices.optBoolean("rewards"))
            val noticeID = notices.list().first { !it.optString("kind").startsWith("marketing.") }.getLong("id")
            Core.call("noticeReceipt", obj("ids" to org.json.JSONArray(listOf(noticeID)), "read" to true))
            check(Core.call("noticePage", obj("message" to noticeID)).list().single().getLong("read") > 0)
            val preferences = Core.call("noticePreferences")
            Core.call("noticeSave", preferences)
            check(Core.call("noticePreferences").getLong("revision") == preferences.getLong("revision") + 1)
            check(Core.call("noticeSync", obj("platform" to "android","local" to true)).getInt("unread") >= 0)
            stage = "marketing"
            val marketing = snap.part("marketing")
            check(marketing.optString("version").isNotEmpty())
            check(Core.call("giftHistory").list().isEmpty() || resume)
            check(Core.call("rewards").list().isEmpty())
            if (offer.list("periods").any { it.optString("campaign") == "Lab Renewal" }) {
                stage = "announcement"
                val summary = Core.call("noticeSync", obj("platform" to "android","local" to true))
                val article = Core.call("noticeAnnouncements").list().single{it.optString("id")=="lab-news"}
                check((article.optLong("read")>0)==resume)
                if (!resume) check(summary.part("announcement").optString("id")=="lab-news")
                val full = Core.call("noticeArticle",obj("id" to "lab-news")).list().single()
                check(full.getString("body")=="FastCat announcement preview")
                acknowledgeArticle(full)
                check(Core.call("noticeSync",obj("platform" to "android","local" to true)).optJSONObject("announcement")==null)
                stage = "marketing"
                if (!resume) {
                    check(marketing.optInt("unread") > 0)
                    val delta = Core.call("marketingSync", obj("version" to marketing.optString("version"), "force" to true))
                    check(delta.optBoolean("changed"))
                    val inbox = Core.call("overview").part("marketing")
                    check(inbox.optInt("unread") >= 2)
                    notices = Core.call("noticeFeed")
                    val expected = setOf("marketing.coupon", "marketing.promotion")
                    for (attempt in 0 until 15) {
                        if (notices.list().map { it.optString("kind") }.containsAll(expected)) break
                        Thread.sleep(300)
                        notices = Core.call("noticeFeed")
                    }
                    check(notices.list().count{it.optString("kind")=="marketing.coupon"}==1)
                    check(notices.list().count{it.optString("kind")=="marketing.promotion"}==1)
                    Core.call("marketingRead", obj("ids" to org.json.JSONArray(inbox.list().map { it.getLong("id") })))
                }
                snap = Core.call("overview")
                check(snap.part("marketing").optInt("unread") == 0)
                check(Core.call("noticeFeed").list().none { it.optString("kind").startsWith("marketing.") && it.optLong("read")==0L })
                val coupon = snap.list("coupons").single { it.optString("title") == "Lab Coupon" }
                check(coupon.isAvailableCoupon() && coupon.fits("pair", 3) && !coupon.fits("pair", 1))
                check(!obj("state" to "available", "blocked" to "no_matching_plan").isAvailableCoupon())
                val price = snap.list("store").single { it.optString("plan") == "pair" }
                    .part("offer").list("periods").single { it.optInt("months") == 3 }
                check(price.optLong("total") == 4730L && price.optBoolean("show_home"))
                check(price.part("bonus").optInt("days") == 7)
                val q = Core.call("quote", obj("plan" to "pair", "months" to 3, "action" to "purchase"))
                check(q.optLong("final") == 4730L && q.optString("coupon_id") == coupon.optString("id"))
                check(q.part("bonus").optInt("days") == 7)
            }
            stage = "language"
            check(InterfaceLanguage.translate("首页", emptyArray(), "en") == "Home")
            check(InterfaceLanguage.translate("已用 {0} / {1}", arrayOf("{1}", "2 GB"), "en") == "Used {1} of 2 GB")
            stage = "preference"
            val line = snap.part("network").list("lines").first().getString("id")
            check(line.isNotEmpty() && tr("{0} / 月", "{0}").startsWith("{0}"))
            if (!resume) Core.call("select", obj("line" to line))
            check(Core.call("status").optString("preferred_line") == line)
            stage = "latency"
            var report = Core.call("latencyStart", obj("version" to snap.part("network").optString("version")))
            while (report.optBoolean("running")) {
                Thread.sleep(100)
                report = Core.call("latencyState", obj("run" to report.getInt("run")))
            }
            check(report.part("lines").part(line).getInt("ms") > 0)
            stage = "diagnose"
            val tests = Core.call("diagnose").list()
            check(tests.any { it.optString("stage") == "quic" && it.optString("status") == "ok" })
            check(tests.any { it.optInt("http") == 204 && it.optString("region") == "ZZ" && it.optString("line") == line })
            stage = "standalone-probe"
            val standalone = Core.call("mediaCheck")
            check(standalone.optString("probePath") == "临时连接" && standalone.optLong("checkedAt") > 0)
            check(standalone.list("items").any { it.optInt("http") == 204 })
            val afterProbe = Core.call("status")
            check(!afterProbe.optBoolean("connected") && afterProbe.optString("preferred_line") == line)
            stage = "support"
            val thread = Core.call("supportOpen").optString("id")
            for (visible in listOf(true, false)) {
                Core.call("supportPresence", obj("thread" to thread, "visible" to visible))
            }
            if (!resume)
                Core.call(
                    "supportSend",
                    obj("thread" to thread, "key" to key(), "text" to "Native Android lab"),
                )
            check(
                Core.call("supportMessages", obj("thread" to thread)).list("messages").isNotEmpty()
            )
            stage = "connect"
            val result = Core.call("connect", obj("mode" to "probe", "line" to line))
            check(result.optBoolean("connected") && Core.call("health").optBoolean("connected"))
            stage = "live-probe"
            val live = Core.call("mediaCheck")
            check(live.optString("probePath") == "当前隧道" && live.optLong("checkedAt") >= standalone.optLong("checkedAt"))
            check(live.list("items").any { it.optInt("http") == 204 })
            stage = "switch"
            check(Core.call("select").optBoolean("connected"))
            check(Core.call("select", obj("line" to line)).optString("line") == line)
            check(runCatching { Core.call("select", obj("group" to "missing")) }.isFailure)
            check(Core.call("health").optBoolean("connected"))
            Core.call("disconnect")
            obj(
                "snapshot" to snap,
                "state" to Core.call("status"),
                "oss" to feed.optString("digest"),
            )
        },
        error = { code -> save("FAIL $stage $code") },
    ) { out ->
        snapshot = out.part("snapshot")
        state = out.part("state")
        remote = state.part("remote")
        selected = state.optString("preferred_line")
        testing = false
        render()
        save(
            "PASS ${if(resume)"resume" else "fresh"} paid=1 devices=1 diagnose=ok support=ok quic_echo=ok oss=${out.optString("oss")}"
        )
    }
}
