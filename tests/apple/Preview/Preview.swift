import SwiftUI

// Resolve the foreground tint in the same environment as Root, including dark mode.
private struct PreviewTint: ViewModifier {
  @Environment(\.colorScheme) private var appearance
  func body(content: Content) -> some View { content.tint(Color.fastInk(in: appearance)) }
}

// Separate bundle. No production API, entitlements, account or network configuration.
@main
struct PreviewApp: App {
  @StateObject private var model: Member
  @State private var result = ""
  @State private var count = -1
  init() {
    let member = Member()
    member.signedIn = scenario != "login"
    member.ready = true
    member.remote = .object(["features": .object(["support": true, "registration": true]),
      "privacy": "https://example.invalid/privacy", "terms": "https://example.invalid/terms"])
    member.snapshot = scenario.hasPrefix("service-") ? ServicePreview.overview : API.overview
    let largeCounts = ProcessInfo.processInfo.arguments.contains("-LargeCounts")
    member.unread = largeCounts ? 94 : 3
    member.noticeUnread = largeCounts ? 120 : 2
    if scenario.hasPrefix("checkout") { member.shop(API.plan) }
    if scenario.hasPrefix("inbox") { member.sheet = .notices }
    if ["service-status", "service-network", "service-media", "service-media-saved"].contains(scenario) { member.connected = true }
    if scenario == "profile" { member.tab = 3 }
    if scenario == "home" { member.headlines = API.bulletins }
    _model = StateObject(wrappedValue: member)
  }
  @State private var remaining: Int?
  @State private var instance = 0
  @State private var earlyReceipt = false
  private let scenario = UserDefaults.standard.string(forKey: "Scenario") ?? "chat"

  var body: some Scene {
    WindowGroup {
      Group {
        if scenario == "badges" {
          HStack(spacing: 24) {
            ForEach([0, 1, 99, 100], id: \.self) { unread in
              ChatJumpButton(count: unread, returning: false) { count = unread }
            }
          }
          .overlay(alignment: .bottom) {
            if count >= 0 { Text(verbatim: "pressed-\(count)").offset(y: 44) }
          }
          .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Color(uiColor: .systemGroupedBackground))
        } else if scenario == "login" {
          NavigationContainer { SignIn() }
        } else if ["navigation", "home", "profile", "reopenTail"].contains(scenario) {
          MainTabs()
            .transformEnvironment(\.bulletinRotationDelay) { delay in
              if ProcessInfo.processInfo.arguments.contains("-ManualBulletins") { delay = nil }
            }
            .overlay(alignment: .center) {
              if model.sheet == nil && ProcessInfo.processInfo.arguments.contains("-NoticeCheck") {
                // Simulate the resolved notification destination. No APNs permission,
                // token, personal notification or system badge is used by the preview.
                HStack(spacing: 24) {
                  Button("旧会话通知") { Task { await model.openSupportNotice(thread: "previous") } }
                  Button("当前会话通知") { Task { await model.openSupportNotice(thread: "example") } }
                    .accessibilityValue(String(model.iconUnread))
                }
                .buttonStyle(.borderedProminent)
              } else if ProcessInfo.processInfo.arguments.contains("-HomeCheck") {
                HStack {
                  Button("切换") { model.connected.toggle() }
                  Button("清空") { model.headlines = [] }
                  Spacer()
                  Button(count < 0 ? "查询" : "请求 \(count)") {
                    Task { count = await model.api.overviewCalls }
                  }.accessibilityIdentifier("fixture.count")
                }
              }
            }
        } else {
          details
        }
      }
      .background(PreviewWindow(scenario: scenario, model: model))
      .environmentObject(model)
      .modifier(PreviewTint())
      .modifier(MemberFeedbackLayer(feedback: model.feedback))
      .dynamicTypeSize(...DynamicTypeSize.xxLarge)
      .preferredColorScheme(UserDefaults.standard.string(forKey: "Theme").flatMap {
        $0 == "light" ? ColorScheme.light : $0 == "dark" ? .dark : nil
      })
    }
  }

  private var details: some View {
      NavigationContainer {
        if scenario.hasPrefix("service-") {
          ServicePreview(scenario: scenario)
        } else if scenario.hasPrefix("checkout") {
          Checkout()
            .navigationTitle(result.isEmpty ? tr("确认订单") : result)
            .navigationBarTitleDisplayMode(.inline)
            .onReceive(NotificationCenter.default.publisher(for: .init("orderResult")).receive(on: RunLoop.main)) { note in
              result = note.object as? String ?? ""
            }
        } else if scenario.hasPrefix("inbox") {
          MessageCenter()
            .navigationTitle("消息中心")
            .navigationBarTitleDisplayMode(.inline)
            .task { await model.syncNotices() }
            .toolbar {
              Button("另一端") {
                Task { await model.api.remoteRead(); await model.syncNotices() }
              }
            }
        } else {
          Conversation(api: model.api, failed: { print("Fixture error", $0) }, onUnreadChange: { remaining = $0 })
            .id(instance)
            .toolbar {
              if scenario == "assist" {
                Button("模拟请求") { model.api.releaseNewRound() }
              }
              if scenario == "newRound" {
                Button("同步新会话") { model.api.releaseNewRound() }
              }
              if scenario == "reopen" {
                Button("重新进入") { remaining = nil; instance += 1 }
              }
            }
            .onReceive(NotificationCenter.default.publisher(for: .init("earlyReceipt")).receive(on: RunLoop.main)) { _ in earlyReceipt = true }
            .navigationTitle(earlyReceipt ? "提前已读" : remaining.map { "未读 \($0)" } ?? "在线客服")
            .navigationBarTitleDisplayMode(.inline)
        }
      }
  }
}
