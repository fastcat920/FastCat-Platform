#if !FCP_DESK
import SwiftUI

struct MemberAssistance: View {
  let api: API
  let chat: Value
  @Binding var state: Value
  let through: Int
  let canPrompt: Bool
  let refresh: () async -> Void
  @Binding var presented: Bool
  @State private var prompted = ""
  @State private var confirming = false
  @State private var working = false
  @State private var failed = false
  @Environment(\.scenePhase) private var phase

  private var pending: Value {
    state["grants"].items.first { $0["current"].flag && $0["state"].string == "pending" } ?? .none
  }
  private var promptID: String {
    guard ChatAssistancePrompt.eligible(
      state: pending["state"].string, current: pending["current"].flag,
      sequence: pending["seq"].int, through: through,
      active: phase == .active && canPrompt && !presented && !working
    ), pending["expires"].int > state["now"].int else { return "" }
    return pending.id
  }
  private var title: String {
    if !pending.id.isEmpty { return pending.localized("title") }
    if let active = state["grants"].items.first(where: { $0["state"].string == "later" }) { return active.localized("title") }
    return state["tasks"].items.first?.localized("title") ?? tr("协助记录")
  }

  var body: some View {
    Button { presented = true } label: {
      HStack(spacing: 8) {
        Image(systemName: "checkmark.shield").accessibilityHidden(true)
        Text(verbatim: failed ? tr("协助状态已改变，请刷新后重试。") : title)
          .font(.subheadline).multilineTextAlignment(.leading)
        Spacer(minLength: 4)
        Image(systemName: "chevron.right").accessibilityHidden(true)
      }.frame(minHeight: 44).contentShape(Rectangle())
    }
    .accessibilityHint(tr("查看协助记录"))
    .disabled(working)
    .sheet(isPresented: $presented, onDismiss: { Task { await refresh() } }) {
      RemoteAssistance(api: api, thread: chat.id, round: chat["round"].int)
    }
    .onChange(of: pending.id) { value in
      if value != prompted { confirming = false }
      failed = false
    }
    .task(id: promptID) {
      let request = promptID
      guard !request.isEmpty, prompted != request else { return }
      do { try await Task.sleep(nanoseconds: 3_000_000_000) } catch { return }
      guard !Task.isCancelled, promptID == request else { return }
      prompted = request
      confirming = true
    }
    .alert(tr("协助授权"), isPresented: $confirming, presenting: pending) { g in
      Button(tr("允许本次操作")) { decide("allow", g) }
      Button(tr("拒绝"), role: .destructive) { decide("decline", g) }
      Button(tr("稍后处理"), role: .cancel) { decide("later", g) }
    } message: { g in Text(g["name"].string + "\n" + g.localized("explanation")) }
  }

  private func decide(_ action: String, _ grant: Value) {
    guard !working, grant.id == prompted, grant.id == pending.id, !grant.id.isEmpty else { return }
    working = true
    Task {
      defer { working = false }
      do {
        state = try await api.call("supportRemote", [
          "thread": .string(chat.id), "round": chat["round"], "action": .string(action), "request": .string(grant.id)
        ])
        failed = false
      } catch { failed = true }
      await refresh()
    }
  }
}
#endif
