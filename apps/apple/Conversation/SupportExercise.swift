#if DEBUG && targetEnvironment(simulator)
  import Foundation

  private func stage() throws -> String {
    let args = ProcessInfo.processInfo.arguments
    guard let i = args.firstIndex(of: "-FCPSupportAcceptance"), i + 1 < args.count,
      let url = Bundle.main.url(forResource: "client", withExtension: "json")
    else { throw Failure("arguments") }
    let conf = try JSONDecoder().decode(Fields.self, from: Data(contentsOf: url))
    guard conf["test_target"] != nil, conf["base"]?.string.hasPrefix("https://127.0.0.1:") == true
    else { throw Failure("lab_only") }
    return args[i + 1]
  }
  private func testFile(_ name: String) throws -> URL {
    try FileManager.default.url(
      for: .cachesDirectory, in: .userDomainMask,
      appropriateFor: nil, create: true
    ).appendingPathComponent(name)
  }

  private func logResult(_ text: String) {
    try? Data((text + "\n").utf8).write(
      to: testFile("support-test.txt"), options: .atomic)
  }
  #if FCP_DESK
    extension DeskModel {
      func exercise() async {
        do {
          let op = try stage()
          if op == "claim" {
            if logged { await logout() }
            let file = try testFile("seat-test.json")
            let secret = try Data(contentsOf: file)
            try FileManager.default.removeItem(at: file)
            let credential = try JSONDecoder().decode(Fields.self, from: secret)
            await login(credential["email"]?.string ?? "", credential["password"]?.string ?? "")
          }
          guard logged, person["role"].string == "support" else { throw Failure("login") }
          await heartbeat(visible: true)
          // The scene may send its own heartbeat during login. The latest
          // sequence wins, so await its result before asserting foreground.
          for _ in 0..<40 {
            if dutyState["foreground"].flag || dutySyncFailed { break }
            try await Task.sleep(nanoseconds: 100_000_000)
          }
          guard dutyState["foreground"].flag else { throw Failure("desk_heartbeat") }
          let duty = try await api.call("duty")
          guard duty["allowed"].flag else { throw Failure("duty") }
          if op == "claim" {
            let config = duty["settings"]
            _ = try await api.call("saveDuty", config.fields)
            let updated = try await api.call("duty")
            guard updated["settings"]["revision"].int == config["revision"].int + 1 else {
              throw Failure("duty_save")
            }
            let preferences = try await api.call("noticePreferences")
            _ = try await api.call("noticeSave", preferences.fields)
            _ = try await api.call("noticeBot")
            _ = try await api.call("noticeStatus")
          }
          let inbox = try await api.call("noticeFeed")
          guard !inbox.fields.isEmpty else { throw Failure("staff_inbox") }
          let resultPage = try await api.call("deskQueue", ["view": "open", "limit": 20])
          let list = resultPage["items"].items
          guard list.count == 1, let item = list.first else { throw Failure("queue") }
          let target: Fields = ["id": item["id"]]
          let thread: Fields = ["thread": item["id"]]
          if op == "claim" {
            remember(resultPage, for: conversations)
            remember(.object(["total": 0]), for: customers)
            tab = .customers
            guard queue.isEmpty else { throw Failure("mixed_queue") }
            tab = .conversations
            guard queue.first?.id == item.id, data(for: customers)["total"].int == 0,
              data(for: DeskQuery(view: "waiting")).fields.isEmpty else { throw Failure("navigation_cache") }
            for _ in 0..<20 {
              tab = .customers
              guard queue.isEmpty else { throw Failure("customer_switch") }
              tab = .replies
              tab = .account
              tab = .conversations
              guard queue.first?.id == item.id else { throw Failure("conversation_switch") }
            }
            open(item)
            guard path.first?.kind == .preview else { throw Failure("preclaim") }
            let preview = try await api.call("deskPreview", target)
            var waiting=DeskQuery(view:"waiting")
            waiting.filters=["member","awaiting"]
            let after = try await api.call("deskQueue",waiting.fields)
            guard let row=after["items"].items.first, row["awaiting"].flag,!row["preview"].string.isEmpty else{throw Failure("new_queue")}
            guard preview["messages"].items.last?["source"].string == "user",
              after["items"].items.first?.id == item.id, !item["assigned"].flag
            else { throw Failure("preview") }
            await receive(item)
            guard path.first?.id == item.id, path.first?.kind == .chat else {
              throw Failure("claim")
            }
            var args = DeskQuery().fields
            args["known"] = .object([:])
            let full = try await api.call("deskQueue", args)
            args["known"] = full["versions"]
            let delta = try await api.call("deskQueue", args)
            guard full["items"].items.first?.id == item.id,
              full["counts"].fields["mine_unread"] != nil,
              delta["items"].items.isEmpty, delta["order"].items.first?.string == item.id
            else { throw Failure("queue_delta") }
            let replies = DeskLibrary(rows: [.object(["body": "VPN 连接", "category": "帮助"]), .object(["body": "其他"])])
            guard replies.matches("vpn", category: "帮助").count == 1,
              replies.matches("", category: "未分类").count == 1,
              replies.matches("VPN", category: "其他").isEmpty else { throw Failure("library") }
            let sample = Value.object(["id": "cache-test", "mine": true, "round": 2])
            cache.store(sample, rows: (1...220).map { .number($0) }, more: false)
            let snapshot = await cache.read(DeskCache.History.self, key: "messages-cache-test")
            let other = await cache.history("cache-test", round: 3)
            cache.forget("cache-test")
            let removed = await cache.read(DeskCache.History.self, key: "messages-cache-test")
            guard snapshot?.rows.count == 200, snapshot?.rows.first?.int == 21,
              snapshot?.more == true, other == nil, removed == nil else { throw Failure("cache") }
            let context = try await api.call("deskContext", target)
            let history = try await api.call("deskHistory", target)
            let summary = try await api.call("deskSummary", target)
            guard context["member"].flag, context["round"].int == 1,
              history["rounds"].items.isEmpty, !summary["text"].string.isEmpty
            else { throw Failure("context") }
            let score = try JSONDecoder().decode(Value.self, from: Data(#"{"score":0.875}"#.utf8))
            guard case .double(0.875) = score["score"] else { throw Failure("score") }
            _ = try await api.call("supportPresence", ["thread": item["id"], "visible": true])
            let r = try await api.call("supportMessages", thread)
            _ = try await api.call("supportPresence", ["thread": item["id"], "visible": false])
            let info = r["thread"]
            _ = try await api.call("deskCase", ["id":item["id"],"round":info["round"],"revision":info["desk_revision"],"subject":"连接问题","priority":3,"progress":"follow","due":.number(Int(Date().timeIntervalSince1970)+3600)])
            var mine=DeskQuery()
            mine.filters=["follow","urgent"]
            let follow = try await api.call("deskQueue",mine.fields)
            guard follow["items"].items.first?["subject"].string == "连接问题" else { throw Failure("case_sync") }
            var draft = ChatDraft()
            draft.edit("draft")
            let original = r["messages"].items.last ?? .none
            draft.reference(original)
            guard draft.text == "draft", draft.payload(for: info, desk: true)["reply_to"]?.int == original["seq"].int else { throw Failure("quote") }
            drafts.save(draft, for: r["thread"])
            drafts.sent(draft.serial, in: r["thread"], failed: true)
            guard drafts.restore(r["thread"]).failed else { throw Failure("draft") }
            var nextRound = r["thread"].fields
            nextRound["round"] = 2
            guard drafts.restore(.object(nextRound)).empty else { throw Failure("old_draft") }
            guard r["messages"].items.last?["text"].string == "设备线路如何刷新？" else {
              throw Failure("question")
            }
            _ = try await api.call(
              "supportSend",
              ["thread": item["id"], "text": "为排查问题，请在会话中授权客服刷新线路。授权 5 分钟，可随时撤销。", "key": "seat-1", "round": item["round"], "reply_to": original["seq"]])
          } else if op == "inspect" {
            let result = try await api.call("diagnose", target)
            guard result["limit"].int > 0 else { throw Failure("limit") }
            _ = try await api.call("refresh", target)
            path = [DeskRoute(item)]
          } else if op == "finish" {
            guard item["refresh_until"].int == 0, item["diagnose_until"].int == 0 else {
              throw Failure("consent")
            }
            _ = try await api.call("close", ["id": item["id"], "round": item["round"]])
            await logout()
            guard !logged, path.isEmpty, queue.isEmpty, library.rows.isEmpty, customerInfo.isEmpty,
              chatUnread == 0, data(for: customers).fields.isEmpty else { throw Failure("clear") }
          } else {
            throw Failure("step")
          }
          logResult("PASS " + op)
        } catch { logResult("FAIL " + ((error as? Failure)?.code ?? "seat")) }
      }
    }
  #else
    extension Member {
      func supportExercise() async {
        do {
          let op = try stage()
          guard signedIn, profile["plan"].string == "pair" else { throw Failure("member") }
          let t = try await api.call("supportOpen")
          if op == "ask" {
            let check = try await api.call("supportSelfCheck", ["thread": t["id"], "round": t["round"]])
            guard !check["finding"].string.isEmpty, !check["reply"].string.isEmpty,
              check.fields.count == 2 else { throw Failure("self_check") }
            var handoff = CustomerHandoff()
            guard let first = handoff.begin(in: t), handoff.begin(in: t) == nil else {
              throw Failure("handoff")
            }
            let receipt = try await api.call("supportSend", first)
            handoff.fail()
            guard let retry = handoff.begin(in: t), retry["key"]?.string == first["key"]?.string
            else { throw Failure("retry_key") }
            let replay = try await api.call("supportSend", retry)
            let status = try await api.call("supportStatus")
            guard receipt["seq"].int == replay["seq"].int, status["state"].string == "waiting",
              !CustomerHandoff.available(in: status)
            else { throw Failure("retry_state") }
            _ = try await api.call(
              "supportSend", ["thread": t["id"], "text": "设备线路如何刷新？", "key": "user-1"])
          } else if op == "prompt" {
            let page = try await api.call("supportMessages", ["thread": t["id"]])
            guard page["quotes"][String(page["assistance_seq"].int)]["text"].string == "设备线路如何刷新？" else { throw Failure("quote_preview") }
            guard page["assistance"].string == "refresh", page["assistance_seq"].int > 0,
              t["diagnose_until"].int == 0, t["refresh_until"].int == 0
            else { throw Failure("unexpected_grant") }
          } else if op == "allow" {
            let page = try await api.call("supportMessages", ["thread": t["id"]])
            guard page["messages"].items.last?["staff"].flag == true, t["assigned"].flag else {
              throw Failure("reply")
            }
            for scope in ["diagnose", "refresh"] {
              _ = try await api.call(
                "supportConsent",
                [
                  "thread": t["id"], "owner": t["owner_id"], "scope": .string(scope),
                  "seconds": 300, "round": t["round"],
                ])
            }
          } else if op == "rate" {
            guard t["closed"].flag, t["can_rate"].flag else { throw Failure("rate_closed") }
            _ = try await api.call(
              "supportRating", ["thread": t["id"], "round": t["round"], "rating": 5])
            let status = try await api.call("supportStatus")
            guard !status["can_rate"].flag, status["rating"].int == 5 else {
              throw Failure("rate_once")
            }
          } else if op == "apply" {
            guard !t["refresh_id"].string.isEmpty else { throw Failure("missing") }
            let lines = try await api.call("supportAssist", ["id": t["refresh_id"]])
            guard !lines["lines"].items.isEmpty else { throw Failure("network") }
            applyLines(lines)
            _ = try await api.call(
              "supportConsent", ["thread": t["id"], "scope": "diagnose", "seconds": 0])
          } else {
            throw Failure("step")
          }
          sheet = .support
          logResult("PASS " + op)
        } catch { logResult("FAIL " + ((error as? Failure)?.code ?? "member")) }
      }
    }
  #endif
#endif
