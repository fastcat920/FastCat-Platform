import CoreGraphics
import Foundation

@main
struct ClientStateTests {
  static func testAssistancePrompt() {
    func canShow(_ state: String = "pending", current: Bool = true, sequence: Int = 8,
                 through: Int = 8, active: Bool = true) -> Bool {
      ChatAssistancePrompt.eligible(
        state: state, current: current, sequence: sequence, through: through, active: active)
    }
    precondition(canShow())
    precondition(!canShow(current: false))
    precondition(!canShow(through: 7))
    precondition(!canShow(sequence: 0))
    precondition(!canShow(active: false))
    for state in ["later", "cancelled", "granted", "used", "expired", "declined", "revoked"] {
      precondition(!canShow(state))
    }
  }
  static func testPushRegistration() {
    typealias Policy = ApplePushPolicy
    precondition(Policy.shouldAsk(enabled: nil, active: true, undetermined: true))
    precondition(!Policy.shouldAsk(enabled: false, active: true, undetermined: true))
    precondition(!Policy.shouldAsk(enabled: nil, active: false, undetermined: true))
    precondition(!Policy.shouldAsk(enabled: nil, active: true, undetermined: false))
    let now = Date()
    precondition(Policy.requestDue(last: nil, token: "", now: now))
    precondition(!Policy.requestDue(last: now, token: "", now: now.addingTimeInterval(29)))
    precondition(Policy.requestDue(last: now, token: "", now: now.addingTimeInterval(30)))
    precondition(!Policy.requestDue(last: now, token: "bound", now: now.addingTimeInterval(31)))
    precondition(Policy.requestDue(last: now, token: "bound", now: now.addingTimeInterval(3600)))
    var status: Fields = ["configured": .object(["apns": false])]
    precondition(Policy.route(.object(status), bundle: "example.user") == .unavailable)
    status["configured"] = .object(["apns": true])
    precondition(Policy.route(.object(status), bundle: "example.user") == .generic)
    status["apns_topic"] = "example.user"
    status["chat_preview_supported"] = true
    precondition(Policy.route(.object(status), bundle: "example.user") == .preview)
    precondition(Policy.route(.object(status), bundle: "example.staff") == .mismatched)
  }

  static func main() {
    testLanguageAndNotificationSounds()
    testPushRegistration()
    testAssistancePrompt()
    let rejected = Failure("unauthorized")
    precondition(rejected.deskMessage(submittingCredentials: true) == tr("账号或密码错误"))
    precondition(rejected.deskMessage(submittingCredentials: false) == tr("登录已过期，请重新登录"))
    for code in ["forbidden", "invalid_input", "unavailable"] {
      let failure = Failure(code)
      precondition(failure.deskMessage(submittingCredentials: true) == failure.localizedDescription)
    }
    testDock()
    testReading()
    testTailFollow()
    testQuotePath()
    precondition(ChatReplyDrag.isLeftward(CGSize(width: -38, height: 2)))
    precondition(!ChatReplyDrag.isLeftward(CGSize(width: -1, height: 200)))
    precondition(!ChatReplyDrag.isLeftward(CGSize(width: -50, height: 30)))
    precondition(!ChatReplyDrag.isLeftward(CGSize(width: 45, height: 0)))
    var swipe = ChatReplyDrag()
    swipe.update(CGSize(width: -47, height: 2), outgoing: false)
    precondition(swipe.crossed && swipe.distance > 45 && swipe.distance < 47)
    precondition(!ChatReplyDrag.accepts(CGSize(width: -47, height: 2), outgoing: true))
    swipe.update(CGSize(width: -15, height: 1), outgoing: false)
    precondition(swipe.crossed && !ChatReplyDrag.accepts(CGSize(width: -15, height: 1), outgoing: false))
    swipe.update(CGSize(width: -100, height: 260), outgoing: true)
    precondition(swipe.distance == 0)
    precondition(ChatReplyDrag.accepts(CGSize(width: -61, height: 8), outgoing: true))
    let start = CGRect(x: 0, y: 90, width: 50, height: 100)
    precondition(ChatReadWindow.historyAnchor(start, height: 400) == 0.3)
    precondition(ChatReadWindow.historyAnchor(start, height: 50) == 0)
    testCheckout()
    testReceipts()
    testHome()
    print("FastCat client state checks passed")
  }

  static func testLanguageAndNotificationSounds() {
    for language in ["zh", "zh-TW", "zh-Hant-HK", "zh_Hans_CN"] {
      precondition(!InterfaceLanguage.usesEnglish(choice: "system", preferred: language))
    }
    precondition(InterfaceLanguage.usesEnglish(choice: "auto", preferred: "de-DE"))
    precondition(!InterfaceLanguage.usesEnglish(choice: "zh", preferred: "ja"))
    precondition(InterfaceLanguage.usesEnglish(choice: "en", preferred: "zh-Hant"))
    let item = Value.object(["title": "中文标题", "title_en": "English title",
                             "body": "保留中文", "body_en": "   "])
    precondition(item.localized("title", english: false) == "中文标题")
    precondition(item.localized("title", english: true) == "English title")
    precondition(item.localized("body", english: true) == "保留中文")
    var state = NoticeSounds()
    precondition(!state.advance(.object(["cursor": 1, "message": 1]), reading: false))
    precondition(!state.advance(.object(["cursor": 2, "support": 2]), reading: true))
    precondition(!state.advance(.object(["cursor": 2, "support": 2]), reading: false))
    precondition(state.advance(.object(["cursor": 3, "message": 3]), reading: true))
    precondition(!state.advance(.object(["cursor": 3, "message": 3]), reading: false))
    precondition(state.advance(.object(["cursor": 4, "support": 4]), reading: false))
    precondition(state.accept("notification/42"))
    precondition(!state.accept("notification/42"))
    precondition(state.accept("support.reply/42"))
  }

  static func testDock() {
    var dock = ChatDock()
    let window = CGRect(x: 0, y: 0, width: 390, height: 844)
    let keyboard = CGRect(x: 0, y: 508, width: 390, height: 336)
    let floating = CGRect(x: 70, y: 450, width: 260, height: 220)
    let hardware = CGRect(x: 0, y: 775, width: 390, height: 69)
    let rotated = CGRect(x: 0, y: 0, width: 844, height: 390)
    dock.measure(floating, in: window)
    precondition(dock.showEmoji(in: window, bottomInset: 0) == 302)
    dock.endEditing()
    dock.measure(keyboard, in: window, language: "zh-Hans")
    for _ in 0..<30 {
      precondition(dock.showEmoji(in: window, bottomInset: 0) == 336)
      dock.measure(keyboard.insetBy(dx: 0, dy: -20), in: window)
      dock.returnToText(available: 315)
      precondition(dock.contentHeight(343) == 315 && dock.contentHeight(315) == 315)
      precondition(dock.contentHeight(120) == 120 && dock.contentHeight(617) == 617)
      dock.measure(keyboard.offsetBy(dx: 0, dy: 28), in: window)
      precondition(dock.needsCandidateRefresh && dock.contentHeight(343) == 315)
      // Switch back while the candidate bar is still absent.
      precondition(dock.showEmoji(in: window, bottomInset: 34, replacingTextAt: 315) == 336)
      precondition(!dock.needsCandidateRefresh && dock.contentHeight(343) == 315)
      dock.returnToText(available: 315)
      dock.measure(keyboard.offsetBy(dx: 0, dy: 28), in: window)
      precondition(dock.needsCandidateRefresh)
      dock.measure(keyboard, in: window)
      precondition(!dock.needsCandidateRefresh && dock.contentHeight(343) == 343)
      dock.measure(hardware, in: window)
      dock.measure(floating, in: window)
      dock.measure(keyboard.offsetBy(dx: 0, dy: 336), in: window)
      precondition(!dock.emoji)
    }
    precondition(dock.showEmoji(in: window, bottomInset: 34) == 336)
    dock.returnToText(available: 315)
    dock.measure(keyboard.offsetBy(dx: 0, dy: 28), in: window, language: "en-US")
    precondition(dock.contentHeight(343) == 343)
    precondition(dock.showEmoji(in: window, bottomInset: 34) == 308)
    dock.returnToText(available: 343)
    dock.finishHandoff()
    precondition(dock.contentHeight(371) == 371)
    precondition(dock.showEmoji(in: rotated, bottomInset: 21) == 195)
    dock.endEditing()
    dock.measure(CGRect(x: 0, y: 185, width: 844, height: 205), in: rotated)
    precondition(dock.showEmoji(in: rotated, bottomInset: 21) == 205)
  }

  static func testHome() {
    precondition(!BulletinMotion.isHorizontal(CGSize(width: 3, height: 260)))
    precondition(BulletinMotion.step(CGSize(width: 23, height: 0)) == 0)
    precondition(BulletinMotion.step(CGSize(width: -40, height: 20)) == 0)
    precondition(BulletinMotion.step(CGSize(width: -30, height: 2)) == 1)
    precondition(BulletinMotion.step(CGSize(width: 32, height: 4)) == -1)
    for count in [1, 2, 5] {
      for page in -6...6 {
        for shift in [-320, -160, 0, 64, 320, 480] {
          let progress = BulletinMotion.progress(page: page, drag: CGFloat(shift), stride: 320)
          let weights = (0..<count).map { BulletinMotion.weight(page: $0, count: count, progress: progress) }
          precondition(abs(weights.reduce(0, +) - 1) < 0.0001)
          precondition(weights.allSatisfy { (0...1).contains($0) })
          precondition(abs(progress - CGFloat(page)) <= 1)
        }
      }
    }
    precondition(BulletinMotion.weight(page: 0, count: 5, progress: 4.75) == 0.75)
    precondition(BulletinMotion.weight(page: 1, count: 2, progress: -0.25) == 0.25)
    var gate = OverviewRefresh()
    precondition(gate.needsRefresh(now: 0))
    let login = gate.begin()
    precondition(!gate.needsRefresh(now: 1, foreground: true))
    precondition(gate.complete(login, success: true, now: 1))
    precondition(!gate.needsRefresh(now: 1) && gate.needsRefresh(now: 1, foreground: true))
    let first = gate.begin()
    precondition(!gate.needsRefresh(now: 1))
    let forced = gate.begin()
    precondition(!gate.complete(first, success: true, now: 2))
    precondition(!gate.needsRefresh(now: 2, foreground: true))
    precondition(gate.complete(forced, success: true, now: 3))
    precondition(!gate.needsRefresh(now: 17.9) && gate.needsRefresh(now: 18))
    let retry = gate.begin()
    precondition(gate.complete(retry, success: false, now: 18))
    precondition(gate.needsRefresh(now: 18))
    gate = OverviewRefresh()
    precondition(gate.needsRefresh(now: 1))
  }

  static func testCheckout() {
    let request = CheckoutRequest(session: 1, plan: "demo", coupon: "", deposit: 0, periods: [1, 12], revision: 0)
    let free: Value = .object(["action": "purchase", "plan": "demo", "months": 12, "version": "one",
      "valid_until": 100, "payable": 0, "final": 8900, "balance": 8900])
    precondition(request.matches(free, months: 12) && !request.matches(free, months: 1))
    let changed = CheckoutRequest(session: 1, plan: "demo", coupon: "-", deposit: 0,
      periods: [1, 12], revision: 0)
    precondition(request != changed && request.cart(12) != changed.cart(12))
    precondition(!request.matches(.object(["version": "v"]), months: 12))
    let prices = CheckoutPrices(request: request, offers: [12: free])
    precondition(prices.selection(1, preferred: 1) == 12)
    let deposit = CheckoutRequest(session: 1, plan: "", coupon: "", deposit: 200,
      periods: [0], revision: 0)
    precondition(deposit.matches(.object(["action": "deposit", "original": 200, "payable": 200,
      "version": "two", "valid_until": 120]), months: 0))
    precondition(!deposit.matches(free, months: 12))
    precondition(deposit.cart(0) == ["action": "deposit", "amount": 200])
  }

  static func testReceipts() {
    var state = InboxReadState()
    state.acknowledge([12, 14, 14])
    state.acknowledge([12])
    precondition(state.revision == 1 && state.confirmed == [12, 14])
    state.merge([8, 0])
    state.merge([])
    precondition(state.confirmed == [8, 12, 14])
    state.remoteChange()
    precondition(state.revision == 2 && state.remoteRevision == 1)
    state = InboxReadState()
    precondition(state.confirmed.isEmpty && state.revision == 0)
  }

  static func testQuotePath() {
    var path = ChatQuotePath()
    path.follow(from: 74, to: 5)
    // A lazy list can report the old bottom after the scroll command.
    path.reachedTail()
    path.reachedTail()
    precondition(path.popLast() == 74 && path.isEmpty)
    path.follow(from: 74, to: 40)
    path.follow(from: 74, to: 40)
    path.scrollBegan(atTail: false)
    path.follow(from: 40, to: 5)
    path.reachedTail()
    precondition(path.popLast() == 40)
    path.reachedTail()
    precondition(path.popLast() == 74 && path.isEmpty)
    path.follow(from: 74, to: 40)
    path.scrollBegan(atTail: false)
    precondition(!path.isEmpty)
    path.reachedTail()
    precondition(path.isEmpty)
    path.follow(from: 74, to: 73)
    path.scrollBegan(atTail: true)
    precondition(path.isEmpty)
    path.follow(from: nil, to: 5)
    path.follow(from: 4, to: 5)
    precondition(path.isEmpty)
    path.follow(from: 74, to: 5)
    path.removeAll()
    precondition(path.popLast() == nil)
  }

  static func testTailFollow() {
    // A 32-line final bubble on the small staff screen produced a 0.19 pt
    // marker offset while the lazy stack's estimated offset was 21.5 pt.
    precondition(ChatReadWindow.atTail(markerEnd: 573.19, height: 573))
    precondition(ChatReadWindow.atTail(markerEnd: 577, height: 573))
    precondition(!ChatReadWindow.atTail(markerEnd: 577.01, height: 573))
    precondition(!ChatReadWindow.atTail(markerEnd: 594.5, height: 573))
    precondition(!ChatReadWindow.atTail(markerEnd: 0, height: 0))
    var follow = ChatTailFollow()
    precondition(follow.request(sending: nil) == nil)
    follow.begin()
    let pending = follow.request(sending: "draft")!
    follow.finish(pending)
    let confirmed = follow.request(sending: nil)!
    precondition(!pending.animated && pending != confirmed)
    follow.begin(animated: true)
    follow.finish(confirmed)
    let next = follow.request(sending: nil)!
    precondition(next.animated && next != confirmed)
    follow.stop()
    precondition(follow.request(sending: nil) == nil)
    follow.begin()
    let latest = follow.request(sending: nil)!
    follow.finish(latest)
    precondition(!follow.active && latest != next)
    precondition(ChatTailFollow.correctionDelays.count <= 3)
  }

  static func testReading() {
    var read = ChatReadWindow()
    let visible = ChatVisibleRange(first: 12, last: 20)
    precondition(read.receipt(visible: visible, allowed: true) == nil)
    precondition(ChatReadWindow.needsEarlierPage(unread: 61, loaded: 60, oldest: 10, seen: 1, more: true))
    precondition(!ChatReadWindow.needsEarlierPage(unread: 50, loaded: 60, oldest: 10, seen: 1, more: true))
    precondition(!ChatReadWindow.needsEarlierPage(unread: 99, loaded: 60, oldest: 10, seen: 10, more: true))
    let items = [12, 17, 20, 51, 81].map { ChatReadWindow.Entry(sequence: $0, system: $0 == 17) }
    read.replace(items, through: 10)
    precondition(read.initiallyAtTail == false)
    precondition(read.firstUnread == 12 && read.badge == 4)
    precondition(!read.mayFollowTail(placed: true, atTail: true))
    let tail = ChatVisibleRange(first: 51, last: 81)
    precondition(read.receipt(visible: tail, allowed: true) == nil)
    read.reachedInitialPosition(visible)
    precondition(read.mayFollowTail(placed: true, atTail: true))
    precondition(!read.mayFollowTail(placed: false, atTail: true))
    precondition(!read.mayFollowTail(placed: true, atTail: false))
    precondition(read.receipt(visible: visible, allowed: false) == nil)
    precondition(read.receipt(visible: visible, allowed: true) == 20)
    read.confirm(20)
    precondition(read.badge == 2 && read.receipt(visible: visible, allowed: true) == nil)
    read.replace(items, through: 10)
    precondition(read.badge == 2 && read.seen == 20)
    read.replace(items, through: 51)
    precondition(read.badge == 1 && read.receipt(visible: tail, allowed: true) == 81)
    read.confirm(81)
    precondition(read.badge == 0)
    precondition(read.initiallyAtTail == false)
    var tailStart = ChatReadWindow()
    tailStart.replace([], through: 10)
    precondition(tailStart.initiallyAtTail == true)
    tailStart.replace(items, through: 10)
    precondition(tailStart.initiallyAtTail == true && tailStart.firstUnread == nil)
    for (y, height, visible) in [(401, 70, false), (393, 70, false), (360, 70, true),
      (-100, 50, false), (-100, 900, true), (350, 1600, true), (0, 18, true)]
    {
      let frame = CGRect(x: 0, y: y, width: 200, height: height)
      precondition(ChatReadWindow.readable(frame, height: 400) == visible)
    }
  }
}
