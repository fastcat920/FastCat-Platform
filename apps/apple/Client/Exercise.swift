#if DEBUG && (targetEnvironment(simulator) || os(macOS))
  import Foundation

  extension Member {
    func exercise() async {

      let resume = ProcessInfo.processInfo.arguments.contains("-FCPResume")
      #if !os(macOS)
        guard let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
        else { return }
        let file = cache.appendingPathComponent("fastcat-acceptance.txt")
      #endif
      let build = Bundle.main.infoDictionary?["CFBundleVersion"] as? String ?? "?"
      var step = "init"
      func write(_ text: String) {
        #if os(macOS)
          if text.hasPrefix("PASS") || text.hasPrefix("FAIL") {
            FileHandle.standardOutput.write(Data("\(build) \(text)\n".utf8))
            exit(text.hasPrefix("PASS") ? 0 : 1)
          }
        #else
          try? Data("\(build) \(text)\n".utf8).write(to: file, options: .atomic)
        #endif
      }
      guard local else {
        do {
          let state = try await api.call("status")
          write(state["lab"].flag ? "FAIL startup not_ready" : "FAIL startup non_lab")
        } catch {
          write("FAIL startup \((error as? Failure)?.code ?? "unexpected")")
        }
        return
      }
      write("running")
      do {
        step = "oss"
        // Inspect the automatic refresh. Do not force an update before measuring it.
        let config = remote
        let revision = config["revision"].int
        guard (1...2).contains(revision),
          config["features"]["latency"].string == (revision == 2 ? "icon" : "number"),
          config["digest"].string.count == 64
        else { throw Failure("configuration") }
        var prePurchaseVersion = Value.none
        if resume {
          step = "resume"
          guard signedIn else { throw Failure("missing_session") }
        } else {
          if signedIn { await logout() }
          let credentials: Fields = [
            "email": .string(UUID().uuidString.lowercased() + "@example.invalid"),
            "password": .string(UUID().uuidString),
          ]
          step = "register"
          _ = try await api.call("register", credentials)
          step = "login"
          _ = try await api.call("login", credentials)
          signedIn = true
          step = "overview"
          // Deliver a foreground event while the first account request is in flight.
          // Capture the caller's snapshot before waiting for any background work.
          let activation = Task { await self.resumeAccount() }
          try await refresh()
          prePurchaseVersion = snapshot["marketing"]["version"]
          await activation.value
          guard !prePurchaseVersion.string.isEmpty else { throw Failure("missing_initial_snapshot") }
          guard profile["expires"].int == 0 else { throw Failure("signup_entitlement") }
          step = "avatar"
          _ = try await api.call("avatar", ["image":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="])
          step = "quote"
          let cart: Fields = ["action": "purchase", "plan": "pair", "months": 1]
          let quote = try await api.call("quote", cart)
          guard quote["payable"].int == 1900 else { throw Failure("unexpected_price") }
          step = "checkout"
          let order = try await api.call(
            "checkout",
            [
              "cart": .object(cart), "expected": quote["version"], "expires": quote["valid_until"],
              "key": .string(UUID().uuidString),
            ])
          step = "pay"
          let paid = try await api.call("pay", ["id": order["id"]])
          guard paid["state"].string == "paid" else { throw Failure("unpaid") }
        }
        step = "account"
        try await refresh()
        let orders = try await api.call("orders").items
        guard profile["expires"].int > Int(Date().timeIntervalSince1970),
          profile["avatar"].string.hasPrefix("/9j/"), profile["plan"].string == "pair", orders.count == 1, orders[0]["state"].string == "paid",
          snapshot["devices"].items.count == 1
        else { throw Failure("account_mismatch") }
        #if !os(macOS)
          // Exercise the same reader and separate Keychain writer as the
          // extension. The simulator does not start a system packet tunnel.
          step = "shared-cache"
          let before = try Vault.read("session-v1")
          let reader = try Link(create: false)
          let peerState = try reader.run("status")
          let peerEnvelope = try Vault.read("public-config-tunnel-v1")
          guard before != nil, peerState["logged"].flag,
            peerState["remote"]["digest"].string == config["digest"].string,
            peerEnvelope != nil, peerEnvelope == (try Vault.read("public-config-v1")),
            before == (try Vault.read("session-v1"))
          else { throw Failure("shared-cache") }
        #endif
        step = "membership"
        let invitePage = try await api.call("invites", ["page": 1])
        guard snapshot["summary"]["active"].flag,
          plan["offer"]["periods"].items.first?["total"].int == 1900,
          plan["offer"]["lowest"]["monthly"].int == 1330,
          snapshot["invite_url"].string.hasPrefix("https://"), invitePage["items"].items.isEmpty
        else { throw Failure("membership") }
        step = "traffic"
        let usage = try await api.call("traffic")
        guard usage["quota"].int == profile["quota"].int, usage["used"].int == profile["used"].int,
          usage["quota"].int > 0, usage["days"].items.count <= 30
        else { throw Failure("traffic_summary") }
        step = "notifications"
        var notifications = try await api.call("noticeFeed")
        for _ in 0..<12 where notifications["items"].items.allSatisfy({ $0["kind"].string.hasPrefix("marketing.") }) {
          try await Task.sleep(nanoseconds: 300_000_000)
          notifications = try await api.call("noticeFeed")
        }
        guard notifications["rewards"].flag, let target = notifications["items"].items.first(where: { !$0["kind"].string.hasPrefix("marketing.") }) else { throw Failure("empty_notice") }
        let item = try await api.call("noticePage", ["message":target["id"]])
        guard item["items"].items.count == 1 else { throw Failure("notice_lookup") }
        try await markNotices([target],read:true)
        let receipt = try await api.call("noticePage", ["message":target["id"]])
        guard (receipt["items"].items.first?["read"].int ?? 0) > 0 else { throw Failure("notice_read") }
        let choices = try await api.call("noticePreferences")
        _ = try await api.call("noticeSave", choices.fields)
        let savedChoices = try await api.call("noticePreferences")
        guard savedChoices["revision"].int == choices["revision"].int + 1 else { throw Failure("notice_save") }
        await syncNotices()
        let supportCount = supportEnabled ? unread : 0
        let counts = (0...3).map { tabUnread($0) }
        guard counts == [noticeUnread + offerUnread + supportCount, 0, 0, 0] else { throw Failure("tab_unread") }
        followNotice("orders")
        guard sheet == .orders else { throw Failure("notice_route") }
        sheet = nil
        step = "member navigation"
        let previousTab = tab
        tab = 3
        sheet = .account
        sheet = .emailChange
        guard memberPath == [.screen(.account), .screen(.emailChange)] else {
          throw Failure("account_path")
        }
        back(from: .screen(.emailChange))
        guard sheet == .account else { throw Failure("account_back") }
        sheet = nil
        visit(.tool(.menu))
        visit(.tool(.noticeSettings))
        visit(.tool(.menu))
        guard memberPath == [.tool(.menu)] else { throw Failure("tool_back") }
        tab = 0
        guard memberPath.isEmpty && loginSheet == nil else { throw Failure("root_path") }
        tab = previousTab
        step = "chat presence"
        let conversation = try await api.call("supportOpen")
        for visible in [true, false] {
          _ = try await api.call(
            "supportPresence", ["thread": conversation["id"], "visible": .bool(visible)])
        }
        step = "marketing"
        let marketing = snapshot["marketing"]
        let cards = try await api.call("giftHistory")
        let rewards = try await api.call("rewards")
        guard !marketing["version"].string.isEmpty, cards.items.isEmpty || resume, rewards.items.isEmpty
        else { throw Failure("marketing_inbox") }
        if plan["offer"]["periods"].items.contains(where: { $0["campaign"].string == "Lab Renewal" }) {
          step = "announcement"
          let current = try await api.call("noticeAnnouncements")
          guard let headline = current.items.first(where: { $0.id == "lab-news" }),
            (headline["read"].int > 0) == resume else { throw Failure("announcement_state") }
          let delta = try await api.call("noticeSync", ["platform":.string(NoticeBridge.shared.os), "local":false])
          guard resume || delta["announcement"].id == "lab-news" else { throw Failure("announcement_banner") }
          let detail = try await api.call("noticeArticle", ["id":headline["id"]])
          guard let article = detail.items.first, article["body"].string == "FastCat announcement preview" else {
            throw Failure("announcement_detail")
          }
          try await acknowledgeAnnouncement(article)
          await syncNotices()
          guard announcement.id.isEmpty else { throw Failure("announcement_read") }
          step = "marketing"
          if !resume {
            guard marketing["unread"].int > 0 else { throw Failure("marketing_notice") }
            // The post-payment overview may already contain the coupon.
            // Compare against the version from before the purchase.
            let delta = try await api.call("marketingSync", ["version": prePurchaseVersion, "force": true])
            guard delta["changed"].flag else { throw Failure("marketing_sync") }
            try await refresh()
            let inbox = snapshot["marketing"]
            guard inbox["unread"].int >= 2 else { throw Failure("marketing_count") }
            var combined = try await api.call("noticeFeed")
            // The notification worker materialises both events independently.
            let expected: Set<String> = ["marketing.coupon", "marketing.promotion"]
            for _ in 0..<15 {
              if expected.isSubset(of: combined["items"].items.map { $0["kind"].string }) { break }
              try await Task.sleep(nanoseconds: 300_000_000)
              combined = try await api.call("noticeFeed")
            }
            guard combined["items"].items.filter({ $0["kind"].string == "marketing.coupon" }).count == 1,
              combined["items"].items.filter({ $0["kind"].string == "marketing.promotion" }).count == 1 else { throw Failure("central_marketing") }
            _ = try await api.call("marketingRead", ["ids": .array(inbox["items"].items.map { $0["id"] })])
          }
          try await refresh()
          let checked = try await api.call("noticeFeed")
          guard !checked["items"].items.contains(where: { $0["kind"].string.hasPrefix("marketing.") && $0["read"].int == 0 }) else { throw Failure("receipt_not_shared") }
          let q = try await api.call("quote", ["plan": "pair", "months": 3, "action": "purchase"])
          guard snapshot["marketing"]["unread"].int == 0,
            let c = snapshot["coupons"].items.first(where: { $0["title"].string == "Lab Coupon" }),
            c.isAvailableCoupon, c.fits(plan: "pair", months: 3), !c.fits(plan: "pair", months: 1),
            !Value.object(["state": "available", "blocked": "no_matching_plan"]).isAvailableCoupon,
            let values = plan["offer"]["periods"].items.first(where: { $0["months"].int == 3 }),
            values["total"].int == 4730, values["show_home"].flag, values["bonus"]["days"].int == 7,
            q["final"].int == 4730, q["coupon_id"].string == c.id, q["bonus"]["days"].int == 7
          else { throw Failure("marketing_price") }
        }
        step = "preference"
        guard let line = network["lines"].items.first?.id, !line.isEmpty,
              InterfaceLanguage.english["首页"] == "Home",
              tr("{0} / 月", "{0}").hasPrefix("{0}") else { throw Failure("catalog") }
        if !resume { await choose(line) }
        let choice = try await api.call("status")
        guard selected == line, choice["preferred_line"].string == line else {
          throw Failure("lost_preference")
        }
        step = "directory"
        let sections = network["sections"].items
        let all = sections.flatMap { $0["primary"].items.map(\.string) }
        guard all.sorted() == network["lines"].items.map(\.id).sorted() else {
          throw Failure("missing_section")
        }
        if let automatic = sections.first(where: { !$0.id.isEmpty && !$0["lines"].items.isEmpty }) {
          await choose("", group: automatic.id)
          guard group == automatic.id, selected.isEmpty, chosen.hasPrefix(tr(FCBrand.group)) else {
            throw Failure("choose_group")
          }
          await choose(line)
        }
        step = "latency"
        var report = try await api.call("latencyStart", ["version": network["version"]])
        while report["running"].flag {
          try await Task.sleep(nanoseconds: 100_000_000)
          report = try await api.call("latencyState", ["run": report["run"]])
        }
        guard report["lines"][line]["status"].string == "ok",
              report["lines"][line]["ms"].int > 0 else { throw Failure("no_latency") }
        step = "diagnose"
        let tests = try await api.call("diagnose").items
        guard tests.contains(where: { $0["stage"].string == "quic" && $0["status"].string == "ok" }),
          tests.contains(where: { $0["http"].int == 204 && $0["region"].string == "ZZ" && $0["line"].string == line })
        else {
          throw Failure("no_probe")
        }
        step = "standalone-probe"
        let diagnostic = try await api.call("mediaCheck")
        guard diagnostic["probePath"].string == "临时连接", diagnostic["checkedAt"].int > 0,
          diagnostic["items"].items.contains(where: { $0["http"].int == 204 }),
          chosen.hasPrefix(tr(FCBrand.fixed)), !connected,
          try await api.call("status")["preferred_line"].string == line else {
          throw Failure("standalone_probe")
        }
        step = "connect"
        let result = try await api.call("connect", ["mode": .string(mode), "line": .string(selected)])
        connected = result["connected"].flag
        let state = try await api.call("health")
        guard connected, state["connected"].flag else { throw Failure("no_connection") }
        let liveDiagnostic = try await api.call("mediaCheck")
        guard liveDiagnostic["probePath"].string == "当前隧道",
          liveDiagnostic["items"].items.contains(where: { $0["http"].int == 204 }),
          liveDiagnostic["checkedAt"].int >= diagnostic["checkedAt"].int else {
          throw Failure("live_probe")
        }
        step = "routing-mode"
        for value in ["global", "rule"] {
          await setRoutingMode(value)
          let current = try await api.call("status")
          guard routingMode == value, current["route_mode"].string == value,
                current["connected"].flag else { throw Failure("routing_mode") }
        }
        step = "switch"
        await choose("")
        guard connected, selected.isEmpty, group.isEmpty, chosen == tr(FCBrand.auto) else { throw Failure("auto_switch") }
        await choose(line)
        guard connected, selected == line, actualID == line, !actualName.isEmpty,
          connectedRouteName == actualName, chosen.hasPrefix(tr(FCBrand.fixed))
        else { throw Failure("fixed_switch") }
        await choose("", group: "missing")
        guard connected, selected == line, group.isEmpty else { throw Failure("invalid_selection") }
        message = nil
        #if os(macOS) && !FCP_MAC_TUNNEL
          guard !result["proxy"].string.isEmpty, !result["system"].flag else {
            throw Failure("proxy")
          }
          _ = try await api.call("disconnect")
          connected = false
        #endif
        #if targetEnvironment(simulator)
          if ProcessInfo.processInfo.environment["FCP_PLAN_PREVIEW"] == "1" {
            let runs = catalog.flatMap { snapshot["planText"][$0.planID].items }
            guard runs.contains(where: { $0["heading"].int > 0 }),
              runs.contains(where: { !$0["light"].string.isEmpty }),
              runs.contains(where: { !$0["link"].string.isEmpty })
            else { throw Failure("plan_text") }
            sheet = nil
            tab = 1
          } else {
            // Capture the actual selected row in the default acceptance screenshot.
            sheet = .lines
          }
          try await Task.sleep(nanoseconds: 900_000_000)
        #endif
        write(
          "PASS \(resume ? "resume":"fresh") paid=1 devices=1 diagnose=ok quic_echo=ok oss=\(config["digest"].string)"
        )
      } catch {
        write("FAIL \(step) \((error as? Failure)?.code ?? "unexpected")")
        handle(error)
      }
    }
  }
#endif
