#if FCP_DESK
  import SwiftUI

  struct DeskSummaryView: View {
    let api: API
    let thread: Value
    @Binding var note: String
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var busy = false
    @State private var warning = ""

    var body: some View {
      NavigationContainer {
        Form {
          Section {
            Text(tr("摘要取自本轮最近 6 条对话，仅在本次接待页暂存，不会发送给客户。"))
            if busy { ProgressView() }
            if !warning.isEmpty {
              Text(warning).foregroundStyle(.secondary)
              Button(tr("重新获取")) { Task { await load() } }.disabled(busy)
            }
            TextEditor(text: $text).frame(minHeight: 230).disabled(busy)
              .accessibilityLabel(tr("摘要内容"))
          }
        }
        .navigationTitle(tr("会话摘要")).navigationBarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) { Button(tr("取消")) { dismiss() } }
          ToolbarItem(placement: .confirmationAction) {
            Button(tr("暂存")) {
              note = text
              dismiss()
            }.disabled(busy)
          }
        }
      }
      .task {
        if note.isEmpty { await load() } else { text = note }
      }
    }

    private func load() async {
      guard !busy else { return }
      busy = true
      warning = ""
      defer { busy = false }
      do {
        let result = try await api.call("deskSummary", ["id": thread["id"]])
        if !Task.isCancelled { text = result["text"].string }
      } catch { warning = error.localizedDescription }
    }
  }
#endif
