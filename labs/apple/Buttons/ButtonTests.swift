import XCTest

@MainActor final class ButtonTests: XCTestCase {
  func testActions() {
    let app = XCUIApplication()
    app.launch()
    let buttons = app.buttons
    let status = app.staticTexts["status"]
    XCTAssertTrue(status.waitForExistence(timeout: 8))
    func verify(_ value: Int, _ mode: Int = 0, line: UInt = #line) {
      XCTAssertEqual(status.label, "value=\(value) mode=\(mode)", line: line)
    }

    let buy = buttons["Buy"]
    XCTAssertEqual(buy.frame.height, 48, accuracy: 1)
    buy.tap()
    verify(1)
    let renew = buttons["Renew"], next = buttons["Next"]
    XCTAssertEqual(renew.frame.width, next.frame.width, accuracy: 1)
    XCTAssertEqual(next.frame.minX - renew.frame.maxX, 12, accuracy: 1)
    renew.tap()
    verify(3)
    next.tap()
    verify(7)

    // Hit the edge of the 44 pt target outside the visible 40 and 32 pt capsules.
    let center = CGVector(dx: 0.5, dy: 0.5)
    buttons["Redeem"].coordinate(withNormalizedOffset: center).withOffset(CGVector(dx: 0, dy: 21)).tap()
    verify(15)
    buttons["Copy"].coordinate(withNormalizedOffset: center).withOffset(CGVector(dx: 0, dy: 20)).tap()
    verify(31)
    let refresh = buttons["Refresh"]
    XCTAssertEqual(refresh.frame.width, 44, accuracy: 1)
    XCTAssertEqual(refresh.frame.height, 44, accuracy: 1)
    refresh.tap()
    verify(63)

    for button in [buttons["Blocked"], buttons["loading"]] {
      XCTAssertFalse(button.isEnabled)
      XCTAssertFalse(button.label.isEmpty)
      XCTAssertEqual(button.frame.height, buy.frame.height, accuracy: 1)
    }
    buttons["Global"].tap()
    verify(63, 1)
    XCTAssertGreaterThanOrEqual(buttons["Choose"].frame.height, 44)
    buttons["Choose"].tap()
    let coupon = buttons["Coupon"]
    XCTAssertTrue(coupon.waitForExistence(timeout: 3))
    coupon.tap()
    verify(319, 1)

    // VoiceOver includes the badge border in the union of the decorated frame.
    // Its overlay must not change the layout or move the following control.
    let messages = buttons["Messages"], send = buttons["Send"]
    XCTAssertEqual(send.frame.minX - refresh.frame.minX, 2 * (44 + 12), accuracy: 1)
    XCTAssertEqual(send.frame.minY, refresh.frame.minY, accuracy: 1)
    XCTAssertEqual(messages.value as? String, "3 unread")
    XCTAssertFalse(send.isEnabled)
    messages.tap()
    verify(831, 1)
  }

  func testSeparateActionsInFormAndChangingBusyState() {
    let app = XCUIApplication()
    app.launchArguments = ["--form"]
    app.launch()
    let submit = app.buttons["submit"], cancel = app.buttons["Cancel order"]
    XCTAssertTrue(submit.waitForExistence(timeout: 8))
    let original = submit.frame
    cancel.tap()
    let keep = app.alerts.buttons["Keep order"]
    XCTAssertTrue(keep.waitForExistence(timeout: 3))
    keep.tap()
    XCTAssertTrue(submit.isEnabled)
    submit.tap()
    XCTAssertTrue(submit.waitForExistence(timeout: 3))
    XCTAssertEqual(submit.label, "Submitting…")
    XCTAssertFalse(submit.isEnabled)
    XCTAssertFalse(cancel.isEnabled)
    XCTAssertEqual(submit.frame.width, original.width, accuracy: 1)
    XCTAssertEqual(submit.frame.height, original.height, accuracy: 1)
    XCTAssertFalse(app.alerts.firstMatch.exists)
  }

  func testStackingForNarrowWidthsAndAccessibilityText() {
    let app = XCUIApplication()
    app.launchArguments = ["--compact"]
    app.launch()
    XCTAssertTrue(app.buttons["Renew plan"].waitForExistence(timeout: 8))
    for (first, second) in [("Renew plan", "Start next cycle"), ("Pay", "Cancel")] {
      let upper = app.buttons[first].frame, lower = app.buttons[second].frame
      XCTAssertEqual(upper.width, lower.width, accuracy: 1)
      XCTAssertEqual(upper.midX, lower.midX, accuracy: 1)
      XCTAssertGreaterThanOrEqual(lower.minY - upper.maxY, 11)
      XCTAssertGreaterThanOrEqual(upper.height, 47)
    }
  }
}
