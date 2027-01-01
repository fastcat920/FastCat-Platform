import XCTest

final class InterfaceTests: XCTestCase {
  override func setUp() {
    super.setUp()
    continueAfterFailure = false
  }

  @MainActor
  private func launch(_ page: String, _ extra: [String] = []) -> XCUIApplication {
    XCUIDevice.shared.orientation = .portrait
    let app = XCUIApplication()
    app.launchArguments = ["-Scenario", page, "-FastCat.interfaceLanguage", extra.contains("-English") ? "en" : "zh"] + extra
    app.launch()
    return app
  }

  @MainActor
  private func keepScreenshot(_ element: XCUIElement, named name: String) {
    let image = XCTAttachment(screenshot: element.screenshot())
    image.name = name
    image.lifetime = .keepAlways
    add(image)
  }

  @MainActor
  private func checkText(_ app: XCUIApplication) throws {
    try app.performAccessibilityAudit(for: .textClipped) { issue in
      print("Text audit:", issue.detailedDescription, issue.element?.debugDescription ?? "No element")
      return false // Keep every reported issue as a test failure.
    }
  }

  @MainActor
  func testRemoteAssistance() {
    let app = launch("assist")
    #if FCP_DESK
      let open = app.buttons["远程协助"].firstMatch
      XCTAssertTrue(open.waitForExistence(timeout: 7))
      open.tap()
      let basic = app.buttons["请求基础诊断"].firstMatch
      XCTAssertTrue(basic.waitForExistence(timeout: 4))
      XCTAssertFalse(basic.isEnabled, "Choose a device first")
      let device = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "iOS")).firstMatch
      XCTAssertTrue(device.exists)
      device.tap()
      XCTAssertTrue(basic.isEnabled)
      XCTAssertTrue(app.staticTexts["单次修复"].exists)
      RunLoop.current.run(until: Date().addingTimeInterval(0.35))
      keepScreenshot(app, named: "assist-choose")
      basic.tap()
      let stop = app.buttons["停止协助"].firstMatch
      XCTAssertTrue(stop.waitForExistence(timeout: 4))
      XCTAssertFalse(basic.isEnabled)
      if !stop.isHittable { app.swipeUp() }
      stop.tap()
      XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "已停止")).firstMatch.waitForExistence(timeout: 4))
      XCTAssertFalse(stop.exists)
    #else
      let trigger = app.buttons["模拟请求"].firstMatch
      XCTAssertTrue(trigger.waitForExistence(timeout: 6))
      XCTAssertFalse(app.alerts.firstMatch.exists)
      let began = Date()
      trigger.tap()
      let card = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "等待确认")).firstMatch
      XCTAssertTrue(card.waitForExistence(timeout: 7))
      let alert = app.alerts["协助授权"]
      XCTAssertTrue(alert.waitForExistence(timeout: 6))
      XCTAssertGreaterThanOrEqual(Date().timeIntervalSince(began), 3.0)
      XCTAssertTrue(alert.buttons["拒绝"].exists)
      keepScreenshot(app, named: "assist-consent")
      alert.buttons["稍后处理"].tap()
      let later = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "稍后处理")).firstMatch
      XCTAssertTrue(later.waitForExistence(timeout: 4))
      XCTAssertFalse(alert.waitForExistence(timeout: 3.4))
      later.tap()
      let request = app.buttons["授权请求"].firstMatch
      XCTAssertTrue(request.waitForExistence(timeout: 4))
      request.tap()
      XCTAssertTrue(alert.waitForExistence(timeout: 4))
      alert.buttons["允许本次操作"].tap()
      let revoke = app.buttons["撤销授权"].firstMatch
      XCTAssertTrue(revoke.waitForExistence(timeout: 4))
      keepScreenshot(app, named: "assist-revoke")
      revoke.tap()
      XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "已撤销")).firstMatch.waitForExistence(timeout: 4))
      XCTAssertFalse(revoke.exists)
    #endif
  }

  #if !FCP_DESK
  private var largeEnglish: [String] {
    ["-English", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryXXL"]
  }

  @MainActor
  func testDeviceHistoryAndSlots() throws {
    for english in [false, true] {
      let app = launch("service-devices", english ? largeEnglish + ["-Theme", "dark"] : ["-Theme", "light"])
      func matching(_ label: String) -> XCUIElement {
        app.descendants(matching: .any)
          .matching(NSPredicate(format: "label CONTAINS %@", label)).firstMatch
      }
      func scroll(to element: XCUIElement, forTap: Bool = false) {
        // Section headers can be visible without being tappable. Move less than
        // a screen so the compact list never scrolls past a whole section.
        for _ in 0..<10 {
          if element.exists, element.frame.minY >= 0, element.frame.maxY < app.frame.maxY,
            !forTap || element.isHittable { return }
          let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.78))
          start.press(
            forDuration: 0.08, thenDragTo: start.withOffset(CGVector(dx: 0, dy: -200)),
            withVelocity: .slow, thenHoldForDuration: 0.16)
        }
      }
      XCTAssertTrue(matching(english ? "3 active" : "活跃 3 台").waitForExistence(timeout:8))
      keepScreenshot(app,named: english ? "devices-en":"devices-zh")
      try checkText(app)
      let current=app.buttons["device.removeCurrent"].firstMatch
      XCTAssertTrue(current.isHittable)
      current.tap()
      XCTAssertTrue(matching(english ? "sign" : "立即退出登录").waitForExistence(timeout:4))
      app.buttons[english ? "Cancel":"取消"].firstMatch.tap()
      let history=app.buttons.matching(NSPredicate(format:"label CONTAINS %@",english ? "History":"历史设备")).firstMatch
      scroll(to:history,forTap:true)
      XCTAssertTrue(history.isHittable)
      XCTAssertFalse(matching("Living Room TV").exists)
      keepScreenshot(app,named: english ? "devices-rows-en":"devices-rows-zh")
      history.tap()
      let tv=matching("Living Room TV")
      scroll(to:tv)
      XCTAssertTrue(tv.waitForExistence(timeout:5))
      XCTAssertTrue(matching(english ? "90 days" : "90 天").exists)
      XCTAssertTrue(matching(english ? "Revoked at":"移除时间").exists)
      XCTAssertTrue(matching("demo1003").exists)
      XCTAssertFalse(app.buttons.matching(NSPredicate(format:"label CONTAINS %@","Living Room TV")).firstMatch.exists)
      keepScreenshot(app,named:english ? "devices-history-en":"devices-history-zh")
      try checkText(app)
      history.tap()
      XCTAssertFalse(tv.exists)
      app.terminate()
    }
  }

  @MainActor
  func testServicePages() throws {
    try auditServicePages(english: false)
  }

  @MainActor
  func testServicePagesLargeEnglish() throws {
    try auditServicePages(english: true)
  }

  @MainActor
  private func auditServicePages(english: Bool) throws {
    let pages = [
      ("devices", "活跃 3 台", "3 active"), ("traffic", "上传", "Upload"),
      ("orders", "待支付", "Pending payment"), ("guides", "第一次连接", "第一次连接"),
      ("dns", "覆写DNS", "DNS override"), ("status", "尚未检测", "Ready to check"),
      ("network", "检测域名", "Domain to check"), ("media", "完整", "Full"),
    ]
    for (scenario, chinese, translation) in pages {
      let options = english ? largeEnglish + ["-Theme", "dark"] : ["-Theme", "light"]
      let app = launch("service-" + scenario, options)
      let contains = NSPredicate(format: "label CONTAINS %@", english ? translation : chinese)
      XCTAssertTrue(app.descendants(matching: .any).matching(contains).firstMatch.waitForExistence(timeout: 8), scenario)
      if scenario == "devices" {
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format:"label CONTAINS %@", "demo1001")).firstMatch.exists)
      }
      if scenario == "network" || scenario == "media" || scenario == "status" {
        app.buttons[english ? "Run checks" : "开始检测"].firstMatch.tap()
        let again = app.buttons[english ? "Run again" : "重新检测"].firstMatch
        XCTAssertTrue(again.waitForExistence(timeout: 5))
        XCTAssertTrue(again.isHittable)
      }
      keepScreenshot(app, named: (english ? "large-service-" : "service-") + scenario)
      try checkText(app)
      app.terminate()
    }
  }

  @MainActor
  func testSavedMediaSelection() throws {
    let app = launch("service-media-saved")
    let latest = app.staticTexts["最近一次结果"].firstMatch
    XCTAssertTrue(latest.waitForExistence(timeout:8))
    app.buttons["完整"].firstMatch.tap()
    XCTAssertTrue(app.staticTexts["尚未检测"].waitForExistence(timeout:4))
    app.buttons["自定义"].firstMatch.tap()
    let services=app.buttons["Netflix"].firstMatch
    XCTAssertTrue(services.waitForExistence(timeout:5))
    keepScreenshot(app,named:"media-selection")
    XCTAssertEqual(services.value as? String, "已选择")
    XCTAssertEqual(app.buttons["YouTube Premium"].firstMatch.value as? String, "未选择")
    app.buttons["Disney+"].firstMatch.tap()
    services.tap()
    XCTAssertFalse(app.buttons["确定"].firstMatch.isEnabled)
    app.buttons["YouTube Premium"].firstMatch.tap()
    XCTAssertTrue(app.buttons["确定"].firstMatch.isEnabled)
    keepScreenshot(app,named:"media-chooser")
    app.buttons["确定"].firstMatch.tap()
    XCTAssertTrue(app.buttons["开始检测"].firstMatch.waitForExistence(timeout:5))
    app.terminate()
  }

  @MainActor
  func testServiceDetails() throws {
    let orders=launch("service-orders")
    let purchase=orders.buttons.matching(NSPredicate(format:"label CONTAINS %@","FC20261231000001")).firstMatch
    XCTAssertTrue(purchase.waitForExistence(timeout:7))
    purchase.tap()
    XCTAssertTrue(orders.staticTexts["商品信息"].firstMatch.waitForExistence(timeout:5))
    XCTAssertTrue(orders.staticTexts["优惠券优惠"].firstMatch.exists)
    XCTAssertTrue(orders.buttons["复制订单号"].firstMatch.exists)
    keepScreenshot(orders,named:"order-detail")
    try checkText(orders)
    orders.terminate()

    let dns=launch("service-dns")
    let entry=dns.buttons.matching(NSPredicate(format:"label CONTAINS %@","代理域名服务器")).firstMatch
    XCTAssertTrue(entry.waitForExistence(timeout:6))
    entry.tap()
    XCTAssertTrue(dns.staticTexts["每行一个地址"].firstMatch.waitForExistence(timeout:5))
    dns.buttons["保存"].firstMatch.tap()
    XCTAssertTrue(entry.waitForExistence(timeout:5))
    XCTAssertFalse(dns.buttons["设置待生效 · 立即应用"].exists)
    dns.buttons["重置"].firstMatch.tap()
    dns.alerts.firstMatch.buttons["重置"].tap()
    XCTAssertTrue(dns.buttons["设置待生效 · 立即应用"].firstMatch.waitForExistence(timeout:5))
    XCTAssertFalse(entry.isEnabled)
    keepScreenshot(dns,named:"dns-pending")
    dns.terminate()

    let offline=launch("service-network-offline")
    let run=offline.buttons["开始检测"].firstMatch
    XCTAssertTrue(run.waitForExistence(timeout:6))
    XCTAssertFalse(run.isEnabled)
    XCTAssertTrue(offline.staticTexts.matching(NSPredicate(format:"label CONTAINS %@","请先连接 VPN")).firstMatch.exists)
    offline.terminate()
  }

  @MainActor
  func testLargeLogin() throws {
    let app = launch("login", largeEnglish + ["-Theme", "light"])
    let field = app.secureTextFields.firstMatch
    XCTAssertTrue(field.waitForExistence(timeout: 6))
    let hint = app.staticTexts["Use at least 10 characters"].firstMatch
    XCTAssertTrue(hint.exists)
    XCTAssertGreaterThanOrEqual(hint.frame.minY, field.frame.maxY)
    for name in ["Language", "Support"] {
      let control = app.buttons[name].firstMatch
      print("Hit bounds", name, control.frame, app.frame)
      XCTAssertTrue(control.isHittable)
      XCTAssertGreaterThanOrEqual(control.frame.width, 44)
      XCTAssertGreaterThanOrEqual(control.frame.height, 44, name)
    }
    XCTAssertTrue(app.buttons["login.agree"].exists)
    XCTAssertFalse(app.buttons["Sign in"].isEnabled)
    try checkText(app)
    let signup = app.buttons["Create account"].firstMatch
    let recovery = app.buttons["Forgot password?"].firstMatch
    if !recovery.isHittable {
      app.swipeUp()
      try checkText(app)
    }
    XCTAssertTrue(signup.isHittable && recovery.isHittable)
    XCTAssertGreaterThanOrEqual(signup.frame.height, 44)
    XCTAssertGreaterThanOrEqual(recovery.frame.height, 44)
    XCTAssertLessThanOrEqual(signup.frame.maxY, recovery.frame.minY)
    keepScreenshot(app, named: "login-xxl")
    let language = app.buttons["Language"].firstMatch
    language.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.055)).tap()
    XCTAssertTrue(app.buttons["English"].firstMatch.waitForExistence(timeout: 3), app.debugDescription)
  }

  @MainActor
  func testLargeProfile() throws {
    let app = launch("profile", largeEnglish + ["-Theme", "dark"])
    let item = app.buttons.matching(NSPredicate(format: "label CONTAINS 'long-address-for-layout-review@subdomain.example.invalid'")).firstMatch
    XCTAssertTrue(item.waitForExistence(timeout: 6))
    XCTAssertTrue(item.isHittable)
    XCTAssertLessThanOrEqual(item.frame.maxX, app.frame.maxX)
    try checkText(app)
  }

  @MainActor
  func testLongEmail() throws {
    let app = launch("profile", ["-Theme", "light"])
    let address = app.buttons.matching(NSPredicate(format: "label CONTAINS 'long-address-for-layout-review@subdomain.example.invalid'")).firstMatch
    XCTAssertTrue(address.waitForExistence(timeout: 6))
    XCTAssertTrue(address.isHittable)
    try checkText(app)
  }

  @MainActor
  func testLargeHome() throws {
    let app = launch("home", largeEnglish + ["-Bulletins", "1", "-LargeCounts", "-Theme", "dark"])
    let power = app.buttons["Tap to connect"]
    XCTAssertTrue(power.waitForExistence(timeout: 7))
    let title = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Scheduled maintenance'")).firstMatch
    let more = app.buttons["All announcements"].firstMatch
    XCTAssertTrue(title.isHittable)
    XCTAssertTrue(more.isHittable)
    // CGRect subtraction can yield 43.99999999999997 for a 44 pt target.
    XCTAssertGreaterThanOrEqual(more.frame.width + 0.000001, 44)
    XCTAssertGreaterThanOrEqual(more.frame.height + 0.000001, 44)
    XCTAssertLessThanOrEqual(title.frame.maxX, more.frame.minX + 1)
    XCTAssertLessThanOrEqual(app.buttons["Messages"].frame.maxX, app.buttons["Support"].frame.minX)
    XCTAssertLessThanOrEqual(title.frame.maxY, power.frame.minY)
    XCTAssertTrue(app.buttons["Smart routing"].isHittable)
  }

  @MainActor
  func testLargeOrderRotation() throws {
    let app = launch("checkout", largeEnglish + ["-Theme", "light"])
    let submit = app.buttons["checkout.submit"]
    let period = app.buttons["checkout.period.12"]
    XCTAssertTrue(submit.waitForExistence(timeout: 7))
    XCTAssertTrue(period.waitForExistence(timeout: 5))
    if !period.isHittable { app.swipeUp() }
    period.tap()
    XCTAssertTrue(submit.label.contains("¥168.00"), submit.label)
    let size = app.frame.size
    defer {
      XCUIDevice.shared.orientation = .portrait
      XCTAssertTrue(app.wait(for: \.frame.height, toEqual: size.height, timeout: 5))
    }
    XCUIDevice.shared.orientation = .landscapeLeft
    XCTAssertTrue(app.wait(for: \.frame.width, toEqual: size.height, timeout: 5))
    XCTAssertGreaterThan(app.frame.width, app.frame.height)
    XCTAssertTrue(submit.isHittable)
    XCTAssertGreaterThanOrEqual(submit.frame.height, 52)
    XCTAssertLessThanOrEqual(submit.frame.maxY, app.frame.maxY)
    let y = submit.frame.midY
    app.swipeUp()
    XCTAssertEqual(submit.frame.midY, y, accuracy: 1)
    XCTAssertTrue(submit.label.contains("¥168.00"), submit.label)
    try checkText(app)
  }

  @MainActor
  func testInviteCopyFeedbackAndDetailReturn() throws {
    let app = launch("home", ["-ManualBulletins"])
    let tabs = app.tabBars.firstMatch
    XCTAssertTrue(tabs.waitForExistence(timeout: 5))
    app.buttons["线路维护提醒"].firstMatch.tap()
    XCTAssertTrue(app.buttons["全部公告"].waitForExistence(timeout: 4))
    XCTAssertFalse(tabs.exists)
    app.navigationBars.buttons.firstMatch.tap()
    XCTAssertTrue(tabs.waitForExistence(timeout: 4))
    tabs.buttons["邀请"].tap()
    let copy = app.buttons["复制邀请码"].firstMatch
    XCTAssertTrue(copy.waitForExistence(timeout: 3))
    copy.tap()
    let feedback = app.descendants(matching: .any).matching(identifier: "client.feedback")
    XCTAssertTrue(feedback.firstMatch.waitForExistence(timeout: 2))
    XCTAssertEqual(feedback.firstMatch.label, "邀请码已复制")
    copy.tap()
    XCTAssertEqual(feedback.count, 1)
    XCTAssertFalse(app.alerts.firstMatch.exists)
    XCTAssertTrue(feedback.firstMatch.waitForNonExistence(timeout: 5))
    XCTAssertTrue(copy.isHittable)
    copy.tap()
    XCTAssertTrue(feedback.firstMatch.waitForExistence(timeout: 2))
    tabs.buttons["首页"].tap()
    XCTAssertTrue(feedback.firstMatch.waitForNonExistence(timeout: 1))
  }

  @MainActor
  func testBulletinRetryPreservesArticle() {
    let app = launch("home", ["-ManualBulletins", "-FailFirstReceipt"])
    let link = app.buttons["线路维护提醒"].firstMatch
    XCTAssertTrue(link.waitForExistence(timeout: 5))
    link.tap()
    let retry = app.buttons["重试"].firstMatch
    let body = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "周四凌晨")).firstMatch
    XCTAssertTrue(retry.waitForExistence(timeout: 4))
    XCTAssertTrue(body.exists)
    retry.tap()
    XCTAssertTrue(retry.waitForNonExistence(timeout: 3))
    XCTAssertTrue(body.exists)
    XCTAssertFalse(app.alerts.firstMatch.exists)
  }

  @MainActor
  func testBulletinLoop() {
    let app = launch("home", ["-Bulletins", "2"])
    let pager = app.descendants(matching: .any)["home.pages"]
    func page(_ value: String) -> XCUIElement {
      app.descendants(matching: .any).matching(
        NSPredicate(format: "identifier == 'home.pages' AND value == %@", value)).firstMatch
    }
    let card = app.buttons["线路维护提醒"].firstMatch
    XCTAssertTrue(page("2/2").waitForExistence(timeout: 6))
    XCTAssertTrue(page("1/2").waitForExistence(timeout: 5))
    XCTAssertEqual(pager.value as? String, "1/2")
    card.swipeRight()
    XCTAssertTrue(page("2/2").waitForExistence(timeout: 2))
    XCTAssertTrue(app.buttons["出行前的小提示"].firstMatch.isHittable)
    app.buttons["出行前的小提示"].firstMatch.swipeLeft()
    XCTAssertTrue(page("1/2").waitForExistence(timeout: 2))
    XCTAssertTrue(app.tabBars.firstMatch.exists)
    XCTAssertTrue(page("2/2").waitForExistence(timeout: 5))
  }

  @MainActor
  func testBulletinCancel() {
    let app = launch("home", ["-ManualBulletins"])
    let pager = app.descendants(matching: .any)["home.pages"]
    XCTAssertTrue(pager.waitForExistence(timeout: 5))
    // Isolate the release threshold from the three-second timer. The
    // separate loop test exercises the normal automatic/manual handoff.
    XCTAssertEqual(pager.value as? String, "1/5")
    let frame = pager.frame
    let start = app.coordinate(withNormalizedOffset: .zero)
      .withOffset(CGVector(dx: frame.midX, dy: frame.minY - 90))
    start.press(forDuration: 0.08, thenDragTo: start.withOffset(CGVector(dx: -110, dy: 0)),
      withVelocity: .slow, thenHoldForDuration: 0.08)
    XCTAssertEqual(pager.value as? String, "2/5")
    start.press(forDuration: 0.1, thenDragTo: start.withOffset(CGVector(dx: -23, dy: 0)),
      withVelocity: .slow, thenHoldForDuration: 0.08)
    XCTAssertEqual(pager.value as? String, "2/5")
    XCTAssertTrue(app.tabBars.firstMatch.exists)
    start.tap()
    XCTAssertTrue(app.tabBars.firstMatch.waitForNonExistence(timeout: 3))
  }

  @MainActor
  func testPowerAnchor() {
    let app = launch("home", ["-Bulletins", "1", "-HomeCheck"])
    let power = app.buttons["点击连接"]
    XCTAssertTrue(power.waitForExistence(timeout: 5))
    XCTAssertTrue(app.buttons["线路维护提醒"].firstMatch.exists)
    XCTAssertFalse(app.descendants(matching: .any)["home.pages"].exists)
    let center = power.frame.midY
    app.buttons["切换"].tap()
    let connected = app.buttons["断开连接"]
    XCTAssertTrue(connected.waitForExistence(timeout: 2))
    XCTAssertEqual(connected.frame.midY, center, accuracy: 1)
    app.buttons["清空"].tap()
    app.buttons["切换"].tap()
    XCTAssertTrue(power.waitForExistence(timeout: 2))
    XCTAssertEqual(power.frame.midY, center, accuracy: 1)
    XCTAssertFalse(app.buttons["线路维护提醒"].firstMatch.exists)
  }

  @MainActor
  private func pullToRefresh(_ app: XCUIApplication, from point: XCUICoordinate) {
    // Use the same screen-relative pull over the banner and empty space.
    let end = point.withOffset(CGVector(dx: 0, dy: app.frame.height * 0.44))
    point.press(forDuration: 0.1, thenDragTo: end, withVelocity: .slow, thenHoldForDuration: 0.25)
  }

  @MainActor
  func testBulletinVertical() {
    let app = launch("home", ["-HomeCheck"])
    let pages = app.descendants(matching: .any)["home.pages"]
    XCTAssertTrue(pages.waitForExistence(timeout: 6))
    let point = pages.coordinate(withNormalizedOffset: CGVector(dx: 0.45, dy: 0))
      .withOffset(CGVector(dx: 0, dy: -90))
    pullToRefresh(app, from: point)
    XCTAssertTrue(app.tabBars.firstMatch.exists)
    let count = app.buttons["fixture.count"]
    count.tap()
    XCTAssertTrue(count.wait(for: \.label, toEqual: "请求 1", timeout: 3), count.label)
  }

  @MainActor
  func testTabRefresh() {
    let app = launch("home", ["-HomeCheck"])
    let bar = app.tabBars.firstMatch
    XCTAssertTrue(bar.waitForExistence(timeout: 5))
    for tab in ["商店", "邀请", "我的", "首页"] { bar.buttons[tab].tap() }
    let count = app.buttons["fixture.count"]
    count.tap()
    XCTAssertTrue(count.wait(for: \.label, toEqual: "请求 1", timeout: 2), count.label)
    let space = app.coordinate(withNormalizedOffset: CGVector(dx: 0.83, dy: 0.41))
    pullToRefresh(app, from: space)
    count.tap()
    XCTAssertTrue(count.wait(for: \.label, toEqual: "请求 2", timeout: 3), count.label)
  }

  @MainActor
  func testRootNavigation() {
    let app = launch("navigation")
    let inbox = app.buttons["消息中心"]
    let support = app.buttons["在线客服"]
    XCTAssertTrue(inbox.waitForExistence(timeout: 7))
    for button in [inbox, support] {
      XCTAssertTrue(button.isHittable)
      XCTAssertGreaterThanOrEqual(button.frame.width, 44)
      XCTAssertGreaterThanOrEqual(button.frame.height, 44)
    }
    XCTAssertLessThanOrEqual(inbox.frame.maxX, support.frame.minX)
    let bar = app.tabBars.firstMatch
    XCTAssertTrue(bar.exists)
    inbox.tap()
    XCTAssertTrue(bar.waitForNonExistence(timeout: 4))
    XCTAssertTrue(app.buttons["未读消息"].waitForExistence(timeout: 4))
    let edge = app.coordinate(withNormalizedOffset: CGVector(dx: 0.003, dy: 0.5))
    edge.press(forDuration: 0.1, thenDragTo: edge.withOffset(CGVector(dx: 28, dy: 0)),
      withVelocity: .slow, thenHoldForDuration: 0.45)
    XCTAssertTrue(app.buttons["未读消息"].exists)
    app.swipeRight()
    if !bar.waitForExistence(timeout: 2) { app.navigationBars.buttons.firstMatch.tap() }
    XCTAssertTrue(bar.waitForExistence(timeout: 4))
    support.tap()
    XCTAssertTrue(app.textViews["chat.editor"].waitForExistence(timeout: 5))
    XCTAssertFalse(bar.exists)
  }

  @MainActor
  func testSupportNoticeRoute() {
    let app = launch("navigation", ["-NoticeCheck"])
    let current = app.buttons["当前会话通知"]
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(current.waitForExistence(timeout: 6))
    XCTAssertEqual(current.value as? String, "5")
    app.buttons["旧会话通知"].tap()
    XCTAssertTrue(app.buttons["未读消息"].waitForExistence(timeout: 5))
    XCTAssertFalse(app.textViews["chat.editor"].exists)
    app.navigationBars.buttons.firstMatch.tap()
    XCTAssertTrue(current.waitForExistence(timeout: 4))
    XCTAssertEqual(current.value as? String, "5")
    current.tap()
    XCTAssertTrue(down.waitForExistence(timeout: 6))
    let first = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 3 ·'")).firstMatch
    XCTAssertTrue(first.wait(for: \.isHittable, toEqual: true, timeout: 5))
    let progress = NSPredicate(format: "value CONTAINS '条新消息' AND value != '73 条新消息'")
    XCTAssertEqual(XCTWaiter.wait(for: [expectation(for: progress, evaluatedWith: down)], timeout: 5), .completed)
    down.tap()
    XCTAssertTrue(down.waitForNonExistence(timeout: 5))
    app.navigationBars.buttons.firstMatch.tap()
    XCTAssertTrue(current.waitForExistence(timeout: 5))
    XCTAssertEqual(current.value as? String, "2")
    XCTAssertEqual(app.buttons["消息中心"].value as? String, "2 条未读")
  }

  @MainActor
  func testSupportRootBadge() {
    let app = launch("navigation")
    let support = app.buttons["在线客服"]
    let inbox = app.buttons["消息中心"]
    let home = app.tabBars.buttons["首页"]
    XCTAssertTrue(support.waitForExistence(timeout: 6))
    XCTAssertEqual(inbox.value as? String, "2 条未读")
    XCTAssertEqual(support.value as? String, "3 条未读")
    func captureBadge(_ stage: String) {
      XCTAssertTrue(home.isSelected)
      // UIKit does not expose the drawn tab badge as an XCUIElement value.
      keepScreenshot(home, named: "home-badge-" + stage)
    }
    captureBadge("initial-5")
    support.tap()
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(down.waitForExistence(timeout: 6))
    let alert = NSPredicate(format: "value CONTAINS '条新消息' AND value != '73 条新消息'")
    XCTAssertEqual(XCTWaiter.wait(for: [expectation(for: alert, evaluatedWith: down)], timeout: 5), .completed)
    let remaining = Int((down.value as? String ?? "").split(separator: " ").first ?? "") ?? -1
    XCTAssertTrue((1..<73).contains(remaining))
    app.navigationBars.buttons.firstMatch.tap()
    XCTAssertTrue(support.waitForExistence(timeout: 5))
    XCTAssertEqual(support.value as? String, "\(remaining) 条未读")
    XCTAssertEqual(inbox.value as? String, "2 条未读")
    captureBadge("partial-\(remaining + 2)")
    support.tap()
    XCTAssertTrue(down.waitForExistence(timeout: 5))
    down.tap()
    XCTAssertTrue(down.waitForNonExistence(timeout: 5))
    app.navigationBars.buttons.firstMatch.tap()
    XCTAssertTrue(support.waitForExistence(timeout: 5))
    XCTAssertEqual(support.value as? String ?? "", "")
    XCTAssertEqual(inbox.value as? String, "2 条未读")
    captureBadge("read-2")
  }

  @MainActor
  func testChatBadgeSizes() {
    let app = launch("badges")
    let controls = app.buttons.matching(identifier: "chat.latest")
    XCTAssertTrue(controls.firstMatch.waitForExistence(timeout: 5))
    XCTAssertEqual(controls.count, 4)
    // The preview repeats a single real control. Its accessibility order can
    // change as the tap result appears, so query the count rather than an index.
    func control(_ unread: Int) -> XCUIElement {
      let match = unread == 0 ? NSPredicate(format: "value == nil OR value == ''")
        : NSPredicate(format: "value == %@", "\(unread) 条新消息")
      return controls.matching(match).element
    }
    keepScreenshot(app, named: "chat-badge-sizes")
    // The accessibility frame may include the 7 pt badge outset and 1 pt of stroke.
    // Compare actual layout to the unbadged control, including its bottom hit area.
    let base = control(0).frame
    XCTAssertEqual(base.height, 44, accuracy: 1)
    for (index, unread) in [0, 1, 99, 100].enumerated() {
      let button = control(unread)
      let frame = button.frame
      XCTAssertEqual(frame.midX, base.midX + CGFloat(index) * (44 + 24), accuracy: 1)
      XCTAssertEqual(frame.maxY, base.maxY, accuracy: 1)
      XCTAssertEqual(frame.width, 44, accuracy: 1)
      XCTAssertGreaterThanOrEqual(frame.height, 44)
      XCTAssertLessThanOrEqual(frame.height, 52)
      XCTAssertEqual(button.value as? String ?? "", unread == 0 ? "" : "\(unread) 条新消息")
      button.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 1))
        .withOffset(CGVector(dx: 0, dy: -3)).tap()
      XCTAssertTrue(app.staticTexts["pressed-\(unread)"].waitForExistence(timeout: 2))
    }
  }

  @MainActor
  func testReselect() {
    let app = launch("navigation")
    let shop = app.tabBars.buttons["商店"]
    XCTAssertTrue(shop.waitForExistence(timeout: 7))
    shop.tap()
    let first = app.staticTexts["轻享套餐"]
    XCTAssertTrue(first.waitForExistence(timeout: 5))
    app.swipeUp()
    XCTAssertFalse(first.isHittable)
    shop.tap()
    XCTAssertTrue(first.wait(for: \.isHittable, toEqual: true, timeout: 4))
  }

  @MainActor
  func testCheckoutLock() {
    let app = launch("checkout")
    let annual = app.buttons["checkout.period.12"]
    XCTAssertTrue(annual.waitForExistence(timeout: 7))
    annual.tap()
    let submit = app.buttons["checkout.submit"]
    XCTAssertTrue(submit.isHittable)
    XCTAssertTrue(submit.label.contains("¥168.00"), submit.label)
    XCTAssertGreaterThanOrEqual(submit.frame.height, 52)
    let frame = submit.frame
    submit.coordinate(withNormalizedOffset: CGVector(dx: 0.18, dy: 0.5)).doubleTap()
    XCTAssertFalse(app.buttons["checkout.period.1"].isEnabled)
    XCTAssertFalse(submit.isEnabled)
    XCTAssertEqual(submit.frame.midY, frame.midY, accuracy: 1)
    XCTAssertTrue(app.staticTexts["1 笔 · 12 月 · quote-4"].waitForExistence(timeout: 6))
  }

  @MainActor
  func testCheckoutZero() {
    let app = launch("checkoutZero")
    let submit = app.buttons["checkout.submit"]
    XCTAssertTrue(submit.waitForExistence(timeout: 5))
    XCTAssertTrue(submit.wait(for: \.isEnabled, toEqual: true, timeout: 6))
    app.swipeUp()
    let due = app.descendants(matching: .any)["checkout.due"]
    XCTAssertTrue(due.waitForExistence(timeout: 4))
    XCTAssertEqual(due.value as? String, "¥0.00", due.debugDescription)
    XCTAssertTrue(submit.label.contains("¥0.00"), submit.label)
    submit.tap()
    XCTAssertTrue(app.staticTexts["1 笔 · 1 月 · quote-1"].waitForExistence(timeout: 6))
  }

  @MainActor
  func testCheckoutExpired() {
    let app = launch("checkoutExpired")
    let submit = app.buttons["checkout.submit"]
    XCTAssertTrue(submit.waitForExistence(timeout: 6))
    XCTAssertTrue(submit.wait(for: \.isEnabled, toEqual: true, timeout: 4))
    submit.tap()
    XCTAssertTrue(submit.wait(for: \.isEnabled, toEqual: true, timeout: 5))
    submit.tap()
    XCTAssertTrue(app.staticTexts["1 笔 · 1 月 · quote-5"].waitForExistence(timeout: 6))
  }

  @MainActor
  func testCheckoutCoupon() {
    let app = launch("checkout")
    let submit = app.buttons["checkout.submit"]
    XCTAssertTrue(submit.waitForExistence(timeout: 5))
    XCTAssertTrue(submit.wait(for: \.isEnabled, toEqual: true, timeout: 6))
    let coupon = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '优惠券'")).firstMatch
    if !coupon.isHittable { app.swipeUp() }
    coupon.tap()
    app.buttons["演示券"].tap()
    XCTAssertTrue(submit.exists)
    XCTAssertFalse(submit.isEnabled)
    XCTAssertFalse(submit.label.contains("¥19.00"))
    XCTAssertTrue(submit.wait(for: \.isEnabled, toEqual: true, timeout: 6))
    XCTAssertTrue(submit.label.contains("¥14.00"), submit.label)
    submit.tap()
    XCTAssertTrue(app.staticTexts["1 笔 · 1 月 · quote-5"].waitForExistence(timeout: 6))
  }

  @MainActor
  func testPressInListCanScroll() {
    let app = launch("navigation")
    let shop = app.tabBars.buttons["商店"]
    XCTAssertTrue(shop.waitForExistence(timeout: 7))
    shop.tap()
    let buy = app.buttons["立即购买"].firstMatch
    XCTAssertTrue(buy.waitForExistence(timeout: 6))
    let start = buy.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.5))
    start.press(forDuration: 0.15, thenDragTo: start.withOffset(CGVector(dx: 30, dy: -210)))
    XCTAssertTrue(app.tabBars.firstMatch.exists)
    XCTAssertFalse(app.staticTexts["轻享套餐"].isHittable)
    XCTAssertFalse(app.buttons["checkout.submit"].exists)
  }

  @MainActor
  func testInboxBurst() {
    let app = launch("inboxBurst")
    XCTAssertTrue(app.buttons["消息 40"].waitForExistence(timeout: 7))
    let table = app.collectionViews.firstMatch
    XCTAssertTrue(table.waitForExistence(timeout: 4))
    table.swipeUp()
    let first = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '示例通知 40'")).firstMatch
    XCTAssertFalse(first.isHittable)
    let rows = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '示例通知 '"))
    let center = app.frame.midY
    guard let anchor = rows.allElementsBoundByIndex.first(where: {
      $0.isHittable && abs($0.frame.midY - center) < 115
    }) else { return XCTFail("Missing a visible notice after scrolling") }
    let y = anchor.frame.midY
    let target = app.buttons[anchor.label].firstMatch
    XCTAssertEqual(target.value as? String, "未读")
    app.buttons["另一端"].tap()
    XCTAssertTrue(app.buttons["消息 52"].waitForExistence(timeout: 5))
    let read = expectation(for: NSPredicate(format: "value == '已读'"), evaluatedWith: target)
    XCTAssertEqual(XCTWaiter.wait(for: [read], timeout: 5), .completed)
    XCTAssertTrue(target.isHittable)
    XCTAssertEqual(target.frame.midY, y, accuracy: 2)
  }

  @MainActor
  func testInboxSync() {
    let app = launch("inbox")
    let messages = app.buttons["消息 2"]
    XCTAssertTrue(messages.waitForExistence(timeout: 7))
    messages.tap()
    let first = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '示例通知 2'")).firstMatch
    XCTAssertTrue(first.waitForExistence(timeout: 5))
    app.buttons["全部 2"].tap()
    first.tap()
    let unread = app.buttons["消息 1"]
    XCTAssertTrue(unread.waitForExistence(timeout: 5))
    unread.tap()
    XCTAssertEqual(first.value as? String, "已读")
    app.buttons["另一端"].tap()
    let second = app.buttons.matching(NSPredicate(format: "label BEGINSWITH '示例通知 1'")).firstMatch
    let read = expectation(for: NSPredicate(format: "value == '已读'"), evaluatedWith: second)
    XCTAssertEqual(XCTWaiter.wait(for: [read], timeout: 5), .completed)
    app.buttons["未读消息"].tap()
    XCTAssertTrue(app.staticTexts["无未读消息"].waitForExistence(timeout: 4))
  }

  #endif

  @MainActor
  func testHistoryStart() {
    // The first two records are read. The next belongs to the sender, so
    // the first unread is row 4 of 240, on a different page from the tail.
    checkHistoryStart(unread: 158)
  }

  @MainActor
  func testHistoryMiddle() {
    // Seen through 148. Record 149 is in the middle of a variable-height
    // history page, with another page still available above the target.
    checkHistoryStart(unread: 61, options: ["-LaterStart"])
  }

  @MainActor
  private func checkHistoryStart(unread: Int, options: [String] = []) {
    let app = launch("history", ["-VerifyBoundary"] + options)
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(down.waitForExistence(timeout: 8))
    let first = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '首条未读'")).firstMatch
    XCTAssertTrue(first.waitForExistence(timeout: 5), app.debugDescription)
    let title = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '未读 ' AND label != %@", "未读 \(unread)")).firstMatch
    XCTAssertTrue(title.waitForExistence(timeout: 5), app.debugDescription)
    let remaining = Int(title.label.split(separator: " ").last ?? "") ?? -1
    XCTAssertTrue(((unread - 13)..<unread).contains(remaining), title.label)
    XCTAssertTrue(first.isHittable, app.debugDescription)
    down.tap()
    XCTAssertTrue(app.staticTexts["未读 0"].waitForExistence(timeout: 5))
    XCTAssertTrue(down.waitForNonExistence(timeout: 3))
  }

  // Staff can reply from the extra toolbar above the editor. Its top edge,
  // not the editor's top edge, is the end of the unobstructed transcript.
  @MainActor
  private func transcriptBottom(_ app: XCUIApplication, input: XCUIElement) -> CGFloat {
    #if FCP_DESK
      let tools = app.scrollViews.containing(.button, identifier: "快捷回复").firstMatch
      XCTAssertTrue(tools.exists)
      let frame = tools.frame
      XCTAssertGreaterThanOrEqual(frame.height, 43)
      XCTAssertLessThanOrEqual(frame.maxY, input.frame.minY)
      return frame.minY
    #else
      return min(input.frame.minY, app.buttons["发送"].frame.minY)
    #endif
  }

  @MainActor
  func testLargeConversation() throws {
    let app = launch("history", ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXXXL"])
    let input = app.textViews["chat.editor"]
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    XCTAssertTrue(down.waitForExistence(timeout: 7), app.debugDescription)
    let send = app.buttons["发送"]
    XCTAssertEqual(down.frame.midX, send.frame.midX, accuracy: 2)
    XCTAssertLessThanOrEqual(down.frame.maxY, transcriptBottom(app, input: input))
    XCTAssertGreaterThanOrEqual(down.frame.height, 44)
    XCTAssertTrue(app.buttons["chat.mode"].isHittable)
    down.tap()
    XCTAssertTrue(down.waitForNonExistence(timeout: 5))
    XCTAssertTrue(input.isHittable)
    try checkText(app)
  }

  @MainActor
  func testChatSwipe() {
    let app = launch("older")
    let item = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 74 ·'")).firstMatch
    XCTAssertTrue(item.waitForExistence(timeout: 7))
    let cancel = app.buttons["取消引用"]
    let start = item.coordinate(withNormalizedOffset: CGVector(dx: 0.88, dy: 0.5))
    start.press(forDuration: 0.12, thenDragTo: start.withOffset(CGVector(dx: -33, dy: 1)))
    XCTAssertFalse(cancel.exists)
    start.press(forDuration: 0.12, thenDragTo: start.withOffset(CGVector(dx: -82, dy: 2)),
      withVelocity: .slow, thenHoldForDuration: 0.13)
    XCTAssertTrue(cancel.waitForExistence(timeout: 3), app.debugDescription)
    cancel.tap()
    XCTAssertFalse(cancel.exists)
    app.scrollViews["chat.timeline"].swipeDown()
    XCTAssertFalse(cancel.exists)
  }

  @MainActor
  func testChatTallTail() {
    let app = launch("tail")
    let input = app.textViews["chat.editor"]
    let tail = app.staticTexts.matching(NSPredicate(format: "label CONTAINS '最后一行'")).firstMatch
    XCTAssertTrue(tail.waitForExistence(timeout: 8))
    let scroll = app.scrollViews["chat.timeline"]
    let down = app.buttons["chat.latest"]
    let start = tail.frame
    let bottom = transcriptBottom(app, input: input)
    keepScreenshot(app, named: "tail-at-rest")
    print("Chat last line:", start.maxY, bottom)
    XCTAssertLessThanOrEqual(start.maxY, bottom)
    XCTAssertGreaterThan(start.maxY, bottom - 54)
    XCTAssertFalse(down.exists)

    func checkReturn(_ gesture: String) {
      XCTAssertTrue(down.waitForExistence(timeout: 4), gesture)
      if tail.exists { XCTAssertGreaterThan(tail.frame.maxY, bottom + 36, gesture) }
      down.tap()
      XCTAssertTrue(down.waitForNonExistence(timeout: 4), gesture)
      XCTAssertTrue(tail.waitForExistence(timeout: 4), gesture)
      XCTAssertEqual(tail.frame.maxY, start.maxY, accuracy: 2, gesture)
      XCTAssertLessThanOrEqual(tail.frame.maxY, transcriptBottom(app, input: input), gesture)
    }

    // Exercise the default swipe as well as slower drags starting over
    // the selectable text and the empty space opposite it.
    scroll.swipeDown()
    checkReturn("swipe")
    let frame = scroll.frame
    let textX = (start.midX - frame.minX) / frame.width
    let blankX: CGFloat = textX < 0.5 ? 0.82 : 0.18
    for (x, key) in [(textX, "text"), (blankX, "blank")] {
      let point = scroll.coordinate(withNormalizedOffset: CGVector(dx: x, dy: 0.28))
      let end = point.withOffset(CGVector(dx: 0, dy: min(200, (bottom - frame.minY) * 0.38)))
      point.press(forDuration: 0.08, thenDragTo: end, withVelocity: .slow, thenHoldForDuration: 0.2)
      checkReturn(key)
    }
  }

  @MainActor
  func testChatEarlier() {
    let app = launch("older")
    let earlier = app.buttons["查看更早消息"]
    let scroll = app.scrollViews["chat.timeline"]
    XCTAssertTrue(scroll.waitForExistence(timeout: 6))
    // A swipe does not guarantee that a lazy list has reached its top.
    // A subsequent tap on an offscreen button scrolls it into view, making
    // the pre-insertion frame meaningless. Check both ends of each comparison.
    func showAtStart(_ target: XCUIElement) {
      // A sliver under the header can already be hittable. Wait for the
      // whole leading edge before using the row as a reference.
      for _ in 0..<6 {
        if target.isHittable && target.frame.minY >= scroll.frame.minY - 1 { break }
        scroll.swipeDown(velocity: .fast)
      }
      XCTAssertTrue(target.isHittable)
      XCTAssertGreaterThanOrEqual(target.frame.minY, scroll.frame.minY - 1)
    }
    showAtStart(earlier)
    #if FCP_DESK
      let cached = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 26 ·'")).firstMatch
      XCTAssertTrue(cached.isHittable)
      let home = cached.frame.minY
      earlier.tap()
      XCTAssertTrue(cached.isHittable)
      XCTAssertEqual(cached.frame.minY, home, accuracy: 3)
      showAtStart(earlier)
    #endif
    let first = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 16 ·'")).firstMatch
    XCTAssertTrue(first.isHittable)
    let before = first.frame.minY
    keepScreenshot(app, named: "page-before")
    earlier.tap()
    XCTAssertTrue(earlier.waitForNonExistence(timeout: 5))
    XCTAssertTrue(first.isHittable, "Row 16 started at \(before). \(app.debugDescription)")
    XCTAssertEqual(first.frame.minY, before, accuracy: 3)
    keepScreenshot(app, named: "page-after")
    print("History row 16:", before, first.frame.minY)
    showAtStart(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 1 ·'")).firstMatch)
  }

  @MainActor
  func testChatReturn() {
    let app = launch("quote")
    let quote = app.buttons.matching(NSPredicate(format: "label CONTAINS '记录 5 ·'")).firstMatch
    XCTAssertTrue(quote.waitForExistence(timeout: 6), app.debugDescription)
    quote.tap()
    let original = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 5 ·'")).firstMatch
    XCTAssertTrue(original.waitForExistence(timeout: 5))
    XCTAssertTrue(original.isHittable)
    let jump = app.buttons["chat.latest"]
    XCTAssertEqual(jump.label, "返回引用位置")
    XCTAssertEqual(app.buttons.matching(identifier: "chat.latest").count, 1)
    jump.tap()
    XCTAssertTrue(quote.waitForExistence(timeout: 5))
    XCTAssertTrue(quote.isHittable)
    XCTAssertTrue(jump.waitForNonExistence(timeout: 3))
  }

  @MainActor
  func testChatNestedReturn() {
    let app = launch("quoteChain")
    let firstLink = app.buttons.matching(NSPredicate(format: "label CONTAINS '记录 40 ·'")).firstMatch
    let secondLink = app.buttons.matching(NSPredicate(format: "label CONTAINS '记录 5 ·'")).firstMatch
    let jump = app.buttons["chat.latest"]
    let scroll = app.scrollViews["chat.timeline"]
    XCTAssertTrue(firstLink.waitForExistence(timeout: 6))
    firstLink.tap()
    XCTAssertTrue(secondLink.waitForExistence(timeout: 5))
    XCTAssertTrue(secondLink.isHittable)
    secondLink.tap()
    let original = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 5 ·'")).firstMatch
    XCTAssertTrue(original.waitForExistence(timeout: 5))
    XCTAssertTrue(original.isHittable)
    XCTAssertEqual(jump.label, "返回引用位置")
    jump.tap()
    // Going straight to the latest message would lose this intermediate step.
    XCTAssertTrue(secondLink.waitForExistence(timeout: 5))
    XCTAssertTrue(secondLink.isHittable)
    XCTAssertEqual(jump.label, "返回引用位置")
    // Scrolling to the end by hand abandons the remaining return destination.
    for _ in 0..<6 where jump.exists { scroll.swipeUp(velocity: .fast) }
    XCTAssertTrue(jump.waitForNonExistence(timeout: 3))
    XCTAssertTrue(firstLink.isHittable)
    scroll.swipeDown()
    XCTAssertTrue(jump.waitForExistence(timeout: 4))
    XCTAssertEqual(jump.label, "查看最新消息")
  }

  @MainActor
  func testChatUnread() {
    let app = launch("chat")
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(down.waitForExistence(timeout: 8))
    let title = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '未读 ' AND label != '未读 73'")).firstMatch
    XCTAssertTrue(title.waitForExistence(timeout: 5))
    let count = Int(title.label.split(separator: " ").last ?? "") ?? -1
    XCTAssertTrue((1...72).contains(count), title.label)
    let first = app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH '记录 3 ·'")).firstMatch
    XCTAssertTrue(first.isHittable)
    down.tap()
    XCTAssertTrue(app.staticTexts["未读 0"].waitForExistence(timeout: 5), app.debugDescription)
    XCTAssertTrue(down.waitForNonExistence(timeout: 3))
  }

  @MainActor
  func testChatReopen() {
    let app = launch("reopen")
    let title = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '未读 ' AND label != '未读 73'")).firstMatch
    XCTAssertTrue(title.waitForExistence(timeout: 6))
    let count = Int(title.label.split(separator: " ").last ?? "") ?? -1
    app.scrollViews["chat.timeline"].swipeUp(velocity: .slow)
    let progress = NSPredicate(format: "label != %@", "未读 \(count)")
    XCTAssertEqual(XCTWaiter.wait(for: [expectation(for: progress, evaluatedWith: title)], timeout: 5), .completed)
    let before = Int(title.label.split(separator: " ").last ?? "") ?? -1
    XCTAssertTrue(before > 0 && before < count)
    app.buttons["重新进入"].tap()
    let first = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "记录 \(76 - before) ·")).firstMatch
    XCTAssertTrue(first.waitForExistence(timeout: 5))
    XCTAssertTrue(first.isHittable)
    XCTAssertTrue(app.buttons["chat.latest"].exists)
  }

  @MainActor
  func testChatReopenAtTail() {
    let app = launch("reopenTail")
    let input = app.textViews["chat.editor"]
    let last = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 75 ·'")).firstMatch
    var previous: CGFloat?
    for pass in 0..<6 {
      #if FCP_DESK
        if pass > 0 { app.buttons["重新进入"].tap() }
      #else
        if pass > 0 { app.navigationBars.buttons.firstMatch.tap() }
        let support = app.buttons["在线客服"]
        XCTAssertTrue(support.waitForExistence(timeout: 5))
        support.tap()
      #endif
      XCTAssertTrue(input.waitForExistence(timeout: 5))
      XCTAssertTrue(last.waitForExistence(timeout: 4))
      XCTAssertTrue(app.buttons["chat.latest"].waitForNonExistence(timeout: 3))
      let space = transcriptBottom(app, input: input) - last.frame.maxY
      print("Resting clearance \(pass): \(space)")
      XCTAssertTrue(last.isHittable)
      XCTAssertTrue((0...54).contains(space))
      if let previous { XCTAssertEqual(space, previous, accuracy: 2) }
      previous = space
    }
    keepScreenshot(app, named: "tail-reopened")
  }

  @MainActor
  func testChatRetry() {
    let app = launch("chat")
    let input = app.textViews["chat.editor"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    input.tap()
    input.typeText("fail")
    app.buttons["发送"].tap()
    input.typeText("draft")
    let retry = app.buttons["重试发送"]
    XCTAssertTrue(retry.waitForExistence(timeout: 6))
    retry.tap()
    XCTAssertTrue(retry.waitForNonExistence(timeout: 4))
    XCTAssertTrue(app.buttons["发送"].wait(for: \.isEnabled, toEqual: true, timeout: 5))
    XCTAssertFalse(retry.exists)
    XCTAssertEqual(input.value as? String, "draft")
  }

  @MainActor
  func testChatPhotoCover() {
    let app = launch("photo")
    let file = app.buttons["查看图片或文本"]
    XCTAssertTrue(file.waitForExistence(timeout: 6))
    file.tap()
    let photo = app.descendants(matching: .any).matching(NSPredicate(format: "label == '查看图片'")).firstMatch
    // Wait once for the preview to be tappable. The fixture's incoming
    // message is scheduled from the attachment download.
    XCTAssertTrue(photo.wait(for: \.isHittable, toEqual: true, timeout: 4))
    photo.tap()
    let close = app.buttons["关闭"]
    XCTAssertTrue(close.waitForExistence(timeout: 3))
    let delay = expectation(description: "arrival behind the photo")
    DispatchQueue.main.asyncAfter(deadline: .now() + 3.5) { delay.fulfill() }
    wait(for: [delay], timeout: 5)
    close.tap()
    XCTAssertFalse(app.staticTexts["提前已读"].exists)
    if app.buttons["chat.latest"].exists { app.buttons["chat.latest"].tap() }
    let incoming = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '遮挡期间到达'")).firstMatch
    XCTAssertTrue(incoming.waitForExistence(timeout: 4))
    XCTAssertTrue(incoming.isHittable)
    XCTAssertTrue(app.staticTexts["未读 0"].waitForExistence(timeout: 5))
  }

  // typeText can briefly move the software keyboard offscreen. A tap using
  // that transient frame hits the keyboard instead of the composer.
  @MainActor
  private func waitForTypingPosition(_ app: XCUIApplication, input: XCUIElement) {
    let deadline = Date.now.addingTimeInterval(6)
    let windowBottom = app.frame.maxY
    let keyboard = app.keyboards.firstMatch
    var stableSince = Date.now
    var last: CGFloat?
    repeat {
      let y = input.frame.maxY
      if windowBottom - y > 140 && keyboard.exists {
        if let last, abs(y - last) <= 1 {
          if Date.now.timeIntervalSince(stableSince) >= 0.35 { return }
        } else {
          last = y
          stableSince = Date.now
        }
      } else {
        last = nil
      }
      RunLoop.current.run(until: Date.now.addingTimeInterval(0.10))
    } while Date.now < deadline
    XCTFail("Expected a visible software keyboard and stationary editor")
  }

  @MainActor
  func testChatKeyboardWhilePending() {
    let app = launch("older", ["-SlowSend"])
    let input = app.textViews["chat.editor"]
    let send = app.buttons["发送"]
    let down = app.buttons["chat.latest"]
    let pending = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'pending'")).firstMatch
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    input.tap()
    input.typeText("pending")
    waitForTypingPosition(app, input: input)
    app.scrollViews["chat.timeline"].coordinate(withNormalizedOffset: CGVector(dx: 0.52, dy: 0.12)).tap()
    XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
    XCTAssertGreaterThan(input.frame.maxY, app.frame.maxY - 115)
    send.tap()
    XCTAssertTrue(pending.waitForExistence(timeout: 5))
    XCTAssertLessThanOrEqual(pending.frame.maxY, transcriptBottom(app, input: input))
    XCTAssertFalse(down.exists)
    // The scroll to the outgoing bubble has completed. Opening the keyboard
    // now must keep the bubble visible without waiting for a server response.
    input.tap()
    waitForTypingPosition(app, input: input)
    keepScreenshot(app, named: "tail-pending")
    let sending = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS '发送中'"))
    XCTAssertTrue(sending.firstMatch.exists)
    XCTAssertTrue(pending.exists)
    XCTAssertLessThanOrEqual(pending.frame.maxY, transcriptBottom(app, input: input))
    XCTAssertFalse(down.exists)
  }

  @MainActor
  func testChatScrollDuringSend() {
    // The server replaces the optimistic row while the user reads history.
    let app = launch("older", ["-SlowSend"])
    let input = app.textViews["chat.editor"]
    let send = app.buttons["发送"]
    let down = app.buttons["chat.latest"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    input.tap()
    input.typeText("slow")
    waitForTypingPosition(app, input: input)
    send.tap()
    input.typeText("draft")
    waitForTypingPosition(app, input: input)
    XCTAssertFalse(send.isEnabled)
    let tail = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'slow'")).firstMatch
    XCTAssertTrue(tail.waitForExistence(timeout: 3))
    let initial = tail.frame
    XCTAssertLessThanOrEqual(initial.maxY, transcriptBottom(app, input: input))
    XCTAssertFalse(down.exists)
    let scroll = app.scrollViews["chat.timeline"]
    // The transcript extends behind the keyboard. A default swipe can start
    // inside that keyboard, so drag only within the visible transcript.
    let height = min(transcriptBottom(app, input: input), scroll.frame.maxY) - scroll.frame.minY
    XCTAssertGreaterThan(height, 72)
    let start = scroll.coordinate(withNormalizedOffset: CGVector(dx: 0.45, dy: 0))
      .withOffset(CGVector(dx: 0, dy: min(42, height * 0.22)))
    let end = start.withOffset(CGVector(dx: 0, dy: min(142, height * 0.50)))
    start.press(forDuration: 0.08, thenDragTo: end, withVelocity: .fast, thenHoldForDuration: 0)
    XCTAssertTrue(down.waitForExistence(timeout: 4))
    if tail.exists { XCTAssertGreaterThan(tail.frame.maxY, initial.maxY + 36) }
    XCTAssertFalse(send.isEnabled, "The drag must happen before confirmation")
    XCTAssertTrue(send.wait(for: \.isEnabled, toEqual: true, timeout: 16))
    XCTAssertEqual(input.value as? String, "draft")
    XCTAssertTrue(down.isHittable)
    XCTAssertFalse(tail.isHittable)
    down.tap()
    XCTAssertTrue(down.waitForNonExistence(timeout: 4))
    XCTAssertTrue(tail.isHittable)
    XCTAssertLessThanOrEqual(tail.frame.maxY, transcriptBottom(app, input: input))
  }

  #if !FCP_DESK
  @MainActor
  func testCachedChatClearsPreviousRound() {
    let app = launch("newRound")
    let oldDraft = app.textViews.matching(NSPredicate(format: "value == '草稿示例'")).firstMatch
    XCTAssertTrue(oldDraft.waitForExistence(timeout: 5))
    app.buttons["同步新会话"].tap()
    XCTAssertTrue(oldDraft.waitForNonExistence(timeout: 6))
    XCTAssertTrue(app.textViews["chat.editor"].exists)
    XCTAssertFalse(app.buttons["取消引用"].exists)
    XCTAssertFalse(app.buttons["发送"].isEnabled)
  }

  @MainActor
  func testCachedChatKeepsNewEdits() {
    let app = launch("newRound")
    let input = app.textViews["chat.editor"]
    let quote = app.buttons["取消引用"]
    XCTAssertTrue(quote.waitForExistence(timeout: 3))
    input.tap()
    waitForTypingPosition(app, input: input)
    input.typeText("X")
    app.buttons["同步新会话"].tap()
    XCTAssertTrue(quote.waitForNonExistence(timeout: 6))
    XCTAssertTrue((input.value as? String)?.contains("X") == true)
    XCTAssertTrue(app.buttons["发送"].isEnabled)
  }

  @MainActor
  func testCachedChatWhileOffline() {
    let app = launch("cached")
    let input = app.textViews["chat.editor"]
    XCTAssertTrue(app.textViews.matching(NSPredicate(format: "value == '草稿示例'")).firstMatch.waitForExistence(timeout: 3))
    let latest = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 75'")).firstMatch
    XCTAssertTrue(latest.exists)
    XCTAssertTrue(app.buttons["消息同步失败，点此重试"].waitForExistence(timeout: 6))
    XCTAssertTrue(latest.exists)
    XCTAssertEqual(input.value as? String, "草稿示例")
    XCTAssertFalse(app.buttons["发送"].isEnabled)
  }
  #endif

  @MainActor
  func testChatDismiss() {
    let app = launch("reopenTail")
    #if !FCP_DESK
      let support = app.buttons["在线客服"]
      XCTAssertTrue(support.waitForExistence(timeout: 5))
      support.tap()
    #endif
    let last = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 75 ·'")).firstMatch
    XCTAssertTrue(last.waitForExistence(timeout: 5))
    let input = app.textViews["chat.editor"]
    let latest = app.buttons["chat.latest"]
    XCTAssertTrue(latest.waitForNonExistence(timeout: 5))
    let resting = input.frame.maxY
    for emoji in [false, true] {
      input.tap()
      waitForTypingPosition(app, input: input)
      if emoji { app.buttons["chat.mode"].tap() }
      let openInput = input.frame.maxY
      let openMessage = last.frame.maxY
      XCTAssertLessThan(openInput, resting)
      app.scrollViews["chat.timeline"].coordinate(withNormalizedOffset: CGVector(dx: 0.64, dy: 0.13)).tap()
      XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
      XCTAssertEqual(input.frame.maxY, resting, accuracy: 1)
      XCTAssertEqual(last.frame.maxY - openMessage, input.frame.maxY - openInput, accuracy: 1)
      XCTAssertTrue(latest.waitForNonExistence(timeout: 3))
    }
  }

  @MainActor
  func testChatSwitchAtTail() {
    let app = launch("reopenTail")
    #if !FCP_DESK
      let support = app.buttons["在线客服"]
      XCTAssertTrue(support.waitForExistence(timeout: 5))
      support.tap()
    #endif
    let last = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 75 ·'")).firstMatch
    XCTAssertTrue(last.waitForExistence(timeout: 5))
    checkSwitches(app, tracking: last, latest: true)
  }

  @MainActor
  func testChatSwitchInHistory() {
    let app = launch("older")
    let scroll = app.scrollViews["chat.timeline"]
    XCTAssertTrue(scroll.waitForExistence(timeout: 6))
    let start = scroll.coordinate(withNormalizedOffset: CGVector(dx: 0.45, dy: 0.15))
    let end = start.withOffset(CGVector(dx: 0, dy: 210))
    start.press(forDuration: 0.1, thenDragTo: end, withVelocity: .slow, thenHoldForDuration: 0.25)
    XCTAssertTrue(app.buttons["chat.latest"].waitForExistence(timeout: 4))
    let rows = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '记录 '")).allElementsBoundByIndex
    let reference = scroll.frame.minY + 100
    guard let message = rows.first(where: { abs($0.frame.midY - reference) <= 32 }) else {
      return XCTFail("No history row near the top of the transcript")
    }
    let marker = message.label
    let same = app.staticTexts.matching(NSPredicate(format: "label == %@", marker)).firstMatch
    checkSwitches(app, tracking: same, latest: false)
  }

  @MainActor
  private func checkSwitches(_ app: XCUIApplication, tracking message: XCUIElement, latest: Bool) {
    let input = app.textViews["chat.editor"]
    let mode = app.buttons["chat.mode"]
    XCTAssertTrue(input.waitForExistence(timeout: 5))
    let restingInputY = input.frame.maxY
    let restingMessageY = message.frame.maxY
    input.tap()
    waitForTypingPosition(app, input: input)
    let editorY = input.frame.maxY
    XCTAssertTrue(message.exists)
    let messageY = message.frame.maxY
    keepScreenshot(app, named: "keyboard-initial")
    XCTAssertLessThanOrEqual(messageY, transcriptBottom(app, input: input))
    let control = mode.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
    print("ANCHOR start \(messageY) \(editorY)")
    for pass in 1...30 {
      control.tap()
      let panel = !pass.isMultiple(of: 2)
      XCTAssertEqual(mode.label, panel ? "键盘" : "表情")
      XCTAssertTrue(message.exists, "tracked row, toggle \(pass)")
      let y = message.frame.maxY
      let bottom = input.frame.maxY
      print("ANCHOR \(pass) message=\(y - messageY) input=\(bottom - editorY)")
      XCTAssertEqual(y, messageY, accuracy: 1, "message, toggle \(pass)")
      XCTAssertEqual(bottom, editorY, accuracy: 1, "editor, toggle \(pass)")
      XCTAssertEqual(app.buttons["chat.latest"].exists, !latest)
    }
    app.scrollViews["chat.timeline"].coordinate(withNormalizedOffset: CGVector(dx: 0.64, dy: 0.13)).tap()
    XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
    XCTAssertEqual(input.frame.maxY, restingInputY, accuracy: 1)
    XCTAssertEqual(message.frame.maxY, restingMessageY, accuracy: 1)
    XCTAssertEqual(app.buttons["chat.latest"].exists, !latest)
  }

  @MainActor
  func testChatKeyboardHeight() {
    let app = launch("chat")
    let input = app.textViews["chat.editor"]
    let mode = app.buttons["chat.mode"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    XCTAssertTrue(app.buttons["chat.image"].isHittable)
    #if FCP_DESK
      XCTAssertTrue(app.buttons["chat.file"].isHittable)
    #endif
    let base = input.frame.maxY
    input.tap()
    waitForTypingPosition(app, input: input)
    let dock = input.frame.maxY
    let keyboard = app.keyboards.firstMatch
    let keyboardTop = keyboard.frame.minY
    keepScreenshot(app, named: "keyboard-before")
    for i in 0..<6 {
      mode.tap()
      let next = i.isMultiple(of: 2) ? "键盘" : "表情"
      XCTAssertTrue(mode.wait(for: \.label, toEqual: next, timeout: 4))
      if i.isMultiple(of: 2) {
        let emoji = app.buttons["😀"]
        XCTAssertTrue(emoji.waitForExistence(timeout: 4))
        XCTAssertTrue(emoji.wait(for: \.isHittable, toEqual: true, timeout: 4))
        if i > 0 {
          emoji.tap()
          XCTAssertEqual(input.value as? String, String(repeating: "😀", count: i / 2))
        }
        if i == 2 { keepScreenshot(app, named: "emoji-panel") }
        let panel = app.otherElements["chat.emoji"].firstMatch
        XCTAssertTrue(panel.exists)
        // Text view bottom inset (2), control padding (2), conversation margin (10).
        // The keyboard accessibility frame excludes the Chinese candidate strip.
        XCTAssertEqual(panel.frame.minY, dock + 14, accuracy: 1)
        XCTAssertEqual(panel.frame.maxY, app.frame.maxY, accuracy: 1)
        XCTAssertEqual(panel.frame.width, app.frame.width, accuracy: 1)
      } else {
        waitForTypingPosition(app, input: input)
        keepScreenshot(app, named: "keyboard-return-\(i)")
        XCTAssertEqual(keyboard.frame.minY, keyboardTop, accuracy: 1)
      }
      print("DOCK \(i) reference=\(dock) actual=\(input.frame.maxY)")
      XCTAssertEqual(input.frame.maxY, dock, accuracy: 1)
    }
    app.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.28)).tap()
    XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
    XCTAssertEqual(input.frame.maxY, base, accuracy: 1)
  }

  @MainActor
  func testChatPanelRotation() {
    let app = launch("older")
    let input = app.textViews["chat.editor"]
    let mode = app.buttons["chat.mode"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    input.tap()
    waitForTypingPosition(app, input: input)
    let initialY = input.frame.maxY
    mode.tap()
    let panel = app.otherElements["chat.emoji"].firstMatch
    XCTAssertTrue(panel.waitForExistence(timeout: 4))
    let initialHeight = panel.frame.height
    // The app can report its new bounds before the keyboard window rotates.
    func waitForRotation(landscape: Bool) {
      let deadline = Date.now.addingTimeInterval(5)
      repeat {
        let window = app.frame
        let keyboard = panel.frame
        if (window.width > window.height) == landscape,
          abs(keyboard.width - window.width) < 1,
          abs(keyboard.maxY - window.maxY) < 1,
          landscape ? keyboard.height <= window.height * 0.6 : abs(keyboard.height - initialHeight) < 1 {
          return
        }
        RunLoop.current.run(until: Date.now.addingTimeInterval(0.1))
      } while Date.now < deadline
      XCTFail("Keyboard did not reach the rotated window bounds")
    }
    XCUIDevice.shared.orientation = .landscapeLeft
    defer { XCUIDevice.shared.orientation = .portrait }
    waitForRotation(landscape: true)
    XCTAssertGreaterThan(app.frame.width, app.frame.height)
    XCTAssertLessThanOrEqual(panel.frame.height, app.frame.height * 0.6)
    XCTAssertTrue(app.buttons["😀"].isHittable)
    XCUIDevice.shared.orientation = .portrait
    waitForRotation(landscape: false)
    XCTAssertEqual(panel.frame.height, initialHeight, accuracy: 1)
    XCTAssertEqual(input.frame.maxY, initialY, accuracy: 1)
    mode.tap()
    waitForTypingPosition(app, input: input)
    XCTAssertEqual(input.frame.maxY, initialY, accuracy: 1)
  }

  @MainActor
  func testChatPanelFirst() {
    let app = launch("older")
    let input = app.textViews["chat.editor"]
    let mode = app.buttons["chat.mode"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    let base = input.frame.maxY
    mode.tap()
    let emoji = app.buttons["😀"]
    XCTAssertTrue(emoji.waitForExistence(timeout: 4))
    // On a device the input window may already expose its accessibility
    // elements while its first presentation is still moving.
    keepScreenshot(app, named: "emoji-first")
    if !emoji.wait(for: \.isHittable, toEqual: true, timeout: 4) {
      keepScreenshot(app, named: "emoji-blocked")
      return XCTFail("First emoji inaccessible: \(emoji.frame), panel \(app.otherElements["chat.emoji"].firstMatch.frame), input \(input.frame), mode \(mode.label)")
    }
    emoji.tap()
    XCTAssertEqual(input.value as? String, "😀")
    app.buttons["🥰"].tap()
    XCTAssertEqual(input.value as? String, "😀🥰")
    let panel = app.otherElements["chat.emoji"].firstMatch
    panel.swipeUp()
    let delete = app.buttons["删除表情"]
    XCTAssertTrue(delete.wait(for: \.isHittable, toEqual: true, timeout: 4))
    delete.tap()
    XCTAssertEqual(input.value as? String, "😀")
    input.tap()
    waitForTypingPosition(app, input: input)
    XCTAssertFalse(emoji.exists)
    XCTAssertEqual(mode.label, "表情")
    mode.tap()
    XCTAssertTrue(emoji.waitForExistence(timeout: 4))
    app.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.28)).tap()
    XCTAssertTrue(panel.waitForNonExistence(timeout: 4))
    keepScreenshot(app, named: "emoji-dismiss")
    XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 3))
    XCTAssertEqual(input.frame.maxY, base, accuracy: 1)
  }

  @MainActor
  func testChatSend() {
    let app = launch("chat")
    let input = app.textViews["chat.editor"]
    XCTAssertTrue(input.waitForExistence(timeout: 6))
    input.tap()
    input.typeText("hello")
    waitForTypingPosition(app, input: input)
    app.buttons["发送"].tap()
    input.typeText("next")
    waitForTypingPosition(app, input: input)
    let sent = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'hello'")).firstMatch
    XCTAssertTrue(sent.waitForExistence(timeout: 5))
    XCTAssertTrue(sent.isHittable)
    XCTAssertLessThanOrEqual(sent.frame.maxY, transcriptBottom(app, input: input))
    XCTAssertEqual(input.value as? String, "next")
    let mode = app.buttons["chat.mode"]
    mode.tap()
    XCTAssertTrue(mode.wait(for: \.label, toEqual: "键盘", timeout: 4))
    XCTAssertTrue(app.buttons["😀"].waitForExistence(timeout: 4))
    mode.tap()
    XCTAssertTrue(mode.wait(for: \.label, toEqual: "表情", timeout: 4))
    waitForTypingPosition(app, input: input)
    input.typeText("2")
    waitForTypingPosition(app, input: input)
    XCTAssertEqual(input.value as? String, "next2")
    app.buttons["发送"].tap()
    let tail = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'next2'")).firstMatch
    XCTAssertTrue(tail.waitForExistence(timeout: 5))
    XCTAssertTrue(tail.isHittable)
    XCTAssertLessThanOrEqual(tail.frame.maxY, transcriptBottom(app, input: input))
    keepScreenshot(app, named: "tail-sent")
  }
}
