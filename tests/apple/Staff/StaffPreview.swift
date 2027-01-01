import SwiftUI

// A simulator-only host for the staff branches of the shared conversation.
// It uses the real in-memory desk drafts and cache with a synthetic seat.
@MainActor final class DeskModel: ObservableObject {
  let api = API()
  let cache = DeskCache()
  let drafts = DeskDrafts()
  let library = Library()
  let libraryFailed = false
  struct Library {
    let names = [String]()
    func matches(_ term: String, category: String) -> [Value] { [] }
  }
  func verifiedChat(_ id: String) -> Value? { nil }
  func discard(_ id: String) { drafts.forget(thread: id) }
  func syncLibrary(force: Bool = false) async {}
}

struct DeskAvatar: View {
  let source: Value
  let size: CGFloat
  var body: some View { Image(systemName: "person.circle").frame(width: size, height: size) }
}

@main
struct StaffPreviewApp: App {
  @StateObject private var model = DeskModel()
  @State private var remaining: Int?
  @State private var earlyReceipt = false
  @State private var instance = 0
  private let scenario = UserDefaults.standard.string(forKey: "Scenario") ?? "chat"

  var body: some Scene {
    WindowGroup {
      NavigationContainer {
        Conversation(api: model.api, seatID: "example", seatCapabilities: scenario == "assist" ? ["diagnose"] : [], deskDrafts: model.drafts,
          openCustomer: {}, failed: { print("Fixture error", $0) }, onUnreadChange: { remaining = $0 })
          .id(instance)
          .toolbar {
            if scenario == "reopen" || scenario == "reopenTail" {
              Button("重新进入") { remaining = nil; instance += 1 }
            }
          }
          .onReceive(NotificationCenter.default.publisher(for: .init("earlyReceipt")).receive(on: RunLoop.main)) {
            _ in earlyReceipt = true
          }
          .navigationTitle(earlyReceipt ? "提前已读" : remaining.map { "未读 \($0)" } ?? "客户会话")
          .navigationBarTitleDisplayMode(.inline)
      }
      .environmentObject(model)
      .tint(.fast)
      .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    }
  }
}
