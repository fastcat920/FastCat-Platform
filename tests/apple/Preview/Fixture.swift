import Foundation

@MainActor final class VPN {
  let connected = false
  func restore() async throws {}
  func start(line: String, group: String) async throws { throw Failure("offline") }
  func routeStatus(_ request: String = "route-status") async -> Value? { nil }
  func stopForSwitch() async throws {}
  func refreshLines() {}
  func disconnect() {}
}

struct Link: Sendable {
  init(create: Bool) throws { throw Failure("offline") }
  func run(_ op: String) throws -> Value { throw Failure("offline") }
  func progress() -> Value { .none }
  func stop() {}
}

#if FCP_DESK
  private let staffSeat = true
#else
  private let staffSeat = false
#endif

actor API {
  // The offline preview never registers real devices or sends heartbeats.
  nonisolated func reportPresence(_ foreground: Bool, scope: String) {}

  #if FCP_DESK
    func deskEvents() -> AsyncStream<Void> {
      AsyncStream { stream in
        let task = Task {
          while !Task.isCancelled {
            stream.yield(())
            try? await Task.sleep(nanoseconds: 450_000_000)
          }
          stream.finish()
        }
        stream.onTermination = { _ in task.cancel() }
      }
    }
  #endif
  nonisolated let runningTool = Locked<Link?>(nil)
  private var seen: Int = {
    let scenario = UserDefaults.standard.string(forKey: "Scenario") ?? ""
    if scenario == "assist" { return 74 }
    if scenario == "history" && ProcessInfo.processInfo.arguments.contains("-LaterStart") { return 148 }
    return ["photo", "reopenTail", "older", "quote", "quoteChain", "tail", "cached", "newRound"].contains(scenario) ? 75 : 2
  }()
  private var failedKey: Value?
  private var failedReceipt = false
  private var photoAt: Date?
  private var keys: Fields = [:]
  private var rows: [Value] = {
    let scenario = UserDefaults.standard.string(forKey: "Scenario") ?? ""
    let long = scenario == "history"
    let count = long ? 240 : 75
    let firstUnread = ProcessInfo.processInfo.arguments.contains("-LaterStart") ? 149 : 4
    return (1...count).map { i in
      let own = (long && i % 3 == 0) || (scenario == "reopenTail" && (i % 5 == 0 || i % 5 == 1) && i < count)
      var text = "记录 \(i) · 示例消息"
      if long {
        switch i % 9 {
        case 0: text = "可以了，谢谢 😊"
        case 3: text = "我在另一台设备也遇到了同样的问题，应该怎么操作？"
        case 4: text = "先查看当前套餐的到期时间，然后选择可用线路。\n如果仍无法连接，可以继续联系我。"
        case 5: text = "这条示例消息用于确认长链接排版 https://example.invalid/help/abcdefghijk1234567890/guide/details"
        case 6: text = "收到。我稍后试一下。"
        case 7: text = "长按一条消息可以复制文字，也可以向左滑动来引用。"
        case 8: text = "祝你使用愉快！"
        default: text = i.isMultiple(of: 2) ? "演示记录 \(i)" : "你好，有什么可以帮你？"
        }
      }
      if long && i == firstUnread && ProcessInfo.processInfo.arguments.contains("-VerifyBoundary") {
        text = "首条未读" + text.dropFirst(4)
      }
      if scenario == "reopenTail" && i < count {
        text = i % 7 == 0 ? "第一行\n第二行\n第三行" : "🙂"
      }
      if scenario == "tail" && i == count {
        text = String(repeating: "长消息正文\n", count: 32) + "最后一行"
      }
      return Value.object([
        "seq": .number(i), "round": 1, "name": own ? "我" : "客服",
        "staff": .bool(staffSeat == own), "source": staffSeat == own ? "staff" : "user",
        "text": .string(text), "at": .number(1_800_000_000 + i)
      ])
    }
  }()

  private nonisolated let cachedDraft = Locked<Fields>([:])
  private nonisolated let newRoundReady = Locked(false)
  nonisolated func releaseNewRound() { newRoundReady.withLock { $0 = true } }
  nonisolated func saveChatDraft(_ draft: Fields) { cachedDraft.withLock { $0 = draft } }
  func recentChat(_ cursor: Fields = [:]) async -> Value {
    guard ["cached", "newRound", "reopenTail"].contains(scenario), cursor.isEmpty else { return .none }
    let page = (try? await call("fixtureCache", [:])) ?? .none
    var fields = page.fields
    let thread = page["thread"]
    fields["messages"] = .array(Array(rows.suffix(50)))
    if scenario == "reopenTail" { return .object(fields) }
    var draft = cachedDraft.withLock { $0 }
    if draft.isEmpty {
      draft = ["thread": thread["id"], "round": thread["round"],
        "text": "草稿示例", "quote": rows[67]]
    } else if let quoted = rows.first(where: { $0["seq"] == draft["reply_to"] }) {
      draft["quote"] = quoted
    }
    fields["draft"] = .object(draft)
    return .object(fields)
  }

  func runDiagnostic(_ op: String, _ data: Fields = [:]) throws -> Value {
    #if !FCP_DESK
      if scenario.hasPrefix("service-"), let result = ServicePreview.reply(op, data) { return result }
    #endif
    throw Failure("offline")
  }

  func waitForChat(fallback: UInt64, activeChat: Bool = false) async {
    try? await Task.sleep(nanoseconds: 450_000_000)
  }

  static let plan: Value = .object([
    "plan": "sample", "visible": true, "name": "轻享套餐", "devices": 3, "quota": 53_687_091_200,
    "prices": .array([1, 3, 6, 12].map { n in .object(["months": .number(n), "amount": .number(1900 * n)]) })
  ])
  static var bulletins: [Value] {
    let count = UserDefaults.standard.integer(forKey: "Bulletins")
    let samples = [
      InterfaceLanguage.usesEnglish
        ? ("Scheduled maintenance for all international connections", "Please switch to another location if your current route is unavailable during the maintenance period.")
        : ("线路维护提醒", "周四凌晨将进行例行维护，连接中的设备可切换到其他线路。"),
      ("出行前的小提示", "提前更新客户端，出发前确认套餐和设备状态。"),
      ("新手指南", "在「我的」页面可查看流量记录与设备列表。"),
      ("如何选择线路", "选择自动模式可按当前网络状况为你推荐线路。"),
      ("服务时间调整", "假期期间仍可在客户端联系在线客服。")
    ]
    return samples.prefix(count > 0 ? count : 5).enumerated().map { i, sample in
      .object(["id": .string("post-\(i)"), "round": 1, "revision": 1, "level": "normal",
        "title": .string(sample.0), "body": .string(sample.1), "starts": 1_800_000_000])
    }
  }

  static let overview: Value = .object([
    "wallet": .object(["invite_code": "EXAMPLE"]),
    "store": .array(["轻享套餐", "标准套餐", "进阶套餐", "畅享套餐", "家庭套餐", "旅行套餐"].enumerated().map { index, name in
      var fields = plan.fields
      fields["plan"] = .string(index == 0 ? "sample" : "product-\(index)")
      fields["name"] = .string(name)
      fields["quota"] = .number(53_687_091_200 * (index + 1))
      return .object(fields)
    }),
    "account": .object(["email": UserDefaults.standard.string(forKey: "Scenario") == "profile"
      ? "long-address-for-layout-review@subdomain.example.invalid" : "demo@example.invalid", "plan": "sample",
      "quota": 53_687_091_200, "used": 8_589_934_592,
      "expires": .number(Int(Date.now.timeIntervalSince1970) + 30 * 86400),
      "reset_at": .number(Int(Date.now.timeIntervalSince1970) + 10 * 86400)]),
    "coupons": .array([.object(["id": "trial", "state": "available", "title": "演示券"])])
  ])
  private let scenario = UserDefaults.standard.string(forKey: "Scenario") ?? ""
  // Synthetic remote assistance for the two isolated preview targets only.
  private var assistStatus = staffSeat ? "" : "pending"
  private var assistance: Value {
    guard scenario == "assist", staffSeat || newRoundReady.withLock({ $0 }) else { return .none }
    let now = Int(Date.now.timeIntervalSince1970)
    let names = ["pending": "等待确认", "later": "稍后处理", "granted": "已授权", "revoked": "已撤销", "cancelled": "已停止", "declined": "已拒绝"]
    let title = "基础诊断 · " + (names[assistStatus] ?? "")
    let state: Fields = [
      "id": "example-grant", "scope": "basic", "seq": 75, "current": .bool(!staffSeat),
      "state": .string(assistStatus), "actor": "staff", "name": "演示客服",
      "target": "sample-a", "title": .string(title),
      "explanation": "查看套餐、应用和连接状态。仅限本设备，15 分钟内有效，随时可撤销。智能客服与接手客服可查看本次报告，不含浏览记录或密码。",
      "created": .number(now - 5), "expires": .number(now + (assistStatus == "granted" ? 900 : 290))
    ]
    let devices: [Value] = staffSeat ? [
      .object(["target": "sample-a", "platform": "iOS", "seen": .number(now)]),
      .object(["target": "second-b", "platform": "Android", "seen": .number(now)])
    ] : []
    return .object([
      "now": .number(now), "devices": .array(devices), "scopes": .array(["basic","deep","repair"]),
      "grants": .array(assistStatus.isEmpty ? [] : [.object(state)]),
      "events": .array(assistStatus.isEmpty ? [] : [.object(["title": .string(title), "at": .number(now)])])
    ])
  }

  private func decideAssistance(_ op: String, _ data: Fields) throws -> Value {
    guard scenario == "assist", data["round"] == 1,
      data[staffSeat ? "id" : "thread"] == "example", op == (staffSeat ? "deskAssist" : "supportRemote")
    else { throw Failure("invalid") }
    let action = data["action"]?.string ?? ""
    if action == "state" { return assistance }
    if action == "request", staffSeat, assistStatus.isEmpty, data["target"] == "sample-a",
      data["scope"] == "basic", !(data["key"]?.string ?? "").isEmpty {
      assistStatus = "pending"
      return assistance
    }
    guard data["request"] == "example-grant" else { throw Failure("invalid") }
    switch (staffSeat, action, assistStatus) {
    case (true, "cancel", "pending"): assistStatus = "cancelled"
    case (false, "later", "pending"): assistStatus = "later"
    case (false, "allow", "pending"), (false, "allow", "later"): assistStatus = "granted"
    case (false, "decline", "pending"), (false, "decline", "later"): assistStatus = "declined"
    case (false, "revoke", "granted"): assistStatus = "revoked"
    default: throw Failure("invalid")
    }
    return assistance
  }

  private var quotes = 0
  private(set) var overviewCalls = 0
  private var orders = 0
  private var readIDs: Set<Int> = []
  func remoteRead() {
    if scenario == "inboxBurst" { readIDs.formUnion(1...40) } else { readIDs.insert(1) }
  }
  private func makeQuote(_ cart: Fields) -> Value {
    quotes += 1
    let n = cart["months"]?.int ?? 1
    let original = 1900 * n
    let amount = n == 12 ? 16_800 : original
    let credit = cart["coupon"]?.string == "trial" ? 500 : 0
    let free = scenario == "checkoutZero"
    let expiry = Int(Date.now.timeIntervalSince1970) + (scenario == "checkoutExpired" && quotes <= 4 ? -1 : 300)
    var fields: Fields = [
      "action": "purchase", "plan": "sample", "months": .number(n), "kind": "new",
      "balance": .number(free ? amount - credit : 0), "coupon": .number(credit),
      "version": .string("quote-\(quotes)"), "valid_until": .number(expiry),
      "original": .number(original), "final": .number(amount - credit),
      "payable": .number(free ? 0 : amount - credit), "monthly": .number(amount / n),
    ]
    if n == 12 { fields["discount_bp"] = 2632; fields["activity"] = .number(original - amount) }
    return .object(fields)
  }

  private var messages: [Value] {
    let count = scenario == "inboxBurst" ? (readIDs.isEmpty ? 40 : 92) : 2
    return (1...count).reversed().map { id in
      .object(["id": .number(id), "read": .number(readIDs.contains(id) ? 1 : 0),
        "title": .string("示例通知 \(id)"), "created": 1_800_000_000, "body": "演示数据"])
    }
  }

  func call(_ op: String, _ data: Fields = [:]) async throws -> Value {
    if scenario == "assist" {
      rows[74] = .object(["seq": 75, "round": 1, "name": "演示客服", "staff": true, "source": "system",
        "text": "演示客服请求核对套餐、应用和连接状态。可拒绝或随时停止。", "at": 1_800_000_075])
      if op == "deskAssist" || op == "supportRemote" { return try decideAssistance(op, data) }
    }
    if scenario == "photo", rows.count == 75 {
      rows[74] = .object(["seq": 75, "round": 1, "staff": .bool(!staffSeat), "source": staffSeat ? "user" : "staff",
        "file": "sample", "at": 1_800_000_075])
    }
    if let photoAt, Date.now.timeIntervalSince(photoAt) >= 2.5, rows.count == 75 {
      rows.append(.object(["seq": 76, "round": 1, "staff": .bool(!staffSeat), "source": staffSeat ? "user" : "staff",
        "text": "遮挡期间到达", "at": 1_800_000_076]))
    }
    let count = rows.filter { $0["seq"].int > seen && $0["staff"].flag != staffSeat }.count
    let thread: Value = .object([
      "id": "example", "round": .number(scenario == "newRound" && op != "fixtureCache" ? 2 : 1), "unread": .number(count), "seen": .number(seen),
      "assigned": .bool(scenario == "assist"), "owner": "演示客服",
      "member": .bool(scenario == "assist"), "mine": .bool(staffSeat), "state": "assigned", "status": "assigned", "staff_name": "演示客服", "peer_seen": 236
    ])
    #if !FCP_DESK
      if scenario.hasPrefix("service-"), let value = ServicePreview.reply(op, data) { return value }
    #endif
    switch op {
    case "overview":
      overviewCalls += 1
      if scenario == "home" { try await Task.sleep(nanoseconds: 1_000_000_000) }
      return Self.overview
    case "quote":
      let value = makeQuote(data)
      try await Task.sleep(nanoseconds: data["coupon"]?.string == "trial" ? 450_000_000 : 80_000_000)
      return value
    case "checkout":
      orders += 1
      let n = data["cart"]?["months"].int ?? 0
      let version = data["expected"]?.string ?? ""
      let status = "\(orders) 笔 · \(n) 月 · \(version)"
      try await Task.sleep(nanoseconds: 1_600_000_000)
      NotificationCenter.default.post(name: .init("orderResult"), object: status)
      return .object(["id": "simulated", "state": "paid"])
    case "noticeArticle":
      return .array(Self.bulletins.filter { $0["id"] == data["id"] }.map { article in
        var fields = article.fields
        fields["runs"] = .array([.object(["text": article["body"], "bold": true])])
        return .object(fields)
      })
    case "noticeArticleRead":
      guard data["round"] == 1, data["revision"] == 1 else { throw Failure("invalid") }
      if ProcessInfo.processInfo.arguments.contains("-FailFirstReceipt") && !failedReceipt {
        failedReceipt = true
        throw Failure("offline")
      }
      return .object([:])
    case "noticeArticleView": return .object(["prompt": false])
    case "noticeAnnouncements": return .array([])
    case "noticeSync", "noticePage":
      let items = messages
      let unread = Value.number(items.count - readIDs.count)
      let before = data["before"]?.int ?? 0
      let page = items.filter { before == 0 || $0["id"].int < before }.prefix(50)
      return .object(["latest": .number(items.count), "messageUnread": unread, "unread": unread,
        "items": .array(Array(page))])
    case "noticeReceipt":
      if data["read"]?.flag == true { readIDs.formUnion(data["ids"]?.items.map(\.int) ?? []) }
      return .none
    case "supportOpen": return thread
    case "supportStatus" where ProcessInfo.processInfo.arguments.contains("-NoticeCheck"): return thread
    case "supportImage":
      let logo = Bundle.main.url(forResource: "fastcat_logo", withExtension: "png")!
      photoAt = .now
      return .object(["image": .string(try Data(contentsOf: logo).base64EncodedString())])
    case "supportMessages", "fixtureCache":
      if op == "supportMessages", scenario == "newRound" {
        // The test releases the response after observing or editing the draft.
        while !newRoundReady.withLock({ $0 }) {
          try await Task.sleep(nanoseconds: 50_000_000)
        }
      }
      if op == "supportMessages", scenario == "cached" {
        try await Task.sleep(nanoseconds: 2_500_000_000)
        throw Failure("offline")
      }
      let before = data["before"]?.int ?? 0
      let after = data["after"]?.int ?? 0
      let waiting = scenario == "assist" && !staffSeat && !newRoundReady.withLock({ $0 })
      let batch = rows.filter { $0["seq"].int > after && (before == 0 || $0["seq"].int < before)
          && (!waiting || $0["seq"].int < 75) }
      return .object([
        "remote": assistance, "thread": thread, "messages": .array(Array(after > 0 ? batch.prefix(60) : batch.suffix(60))),
        "more": .bool(batch.count > 60), "own_keys": .object(keys),
        "quotes": .object(scenario == "quote" ? ["74": rows[4]] :
          scenario == "quoteChain" ? ["74": rows[39], "40": rows[4]] :
          scenario == "history" ? ["240": rows[232]] : [:])
      ])
    case "supportRead":
      if let photoAt, Date.now.timeIntervalSince(photoAt) < 4, data["seq"]?.int == 76 {
        NotificationCenter.default.post(name: .init("earlyReceipt"), object: nil)
      }
      seen = max(seen, data["seq"]?.int ?? 0)
      return .none
    case "supportSend":
      let delayed = ProcessInfo.processInfo.arguments.contains("-SlowSend")
      try await Task.sleep(nanoseconds: delayed ? 12_000_000_000 : 650_000_000)
      if data["text"]?.string == "fail" {
        if failedKey == nil { failedKey = data["key"]; throw Failure("offline") }
        guard data["key"] == failedKey else { throw Failure("different-key") }
      }
      let seq = rows.count + 1
      let row: Value = .object([
        "seq": .number(seq), "round": 1, "name": "快猫", "staff": .bool(staffSeat), "source": staffSeat ? "staff" : "user",
        "text": data["text"] ?? "", "at": .number(Int(Date.now.timeIntervalSince1970))
      ])
      keys[String(seq)] = data["key"]
      rows.append(row)
      return row
    case "supportPresence": return .none
    default: throw Failure("offline")
    }
  }
}
