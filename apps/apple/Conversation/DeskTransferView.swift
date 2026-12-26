#if FCP_DESK
  import SwiftUI

  struct DeskTransferView: View {
    let api: API
    let thread: Value
    let done: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var targets: [Value]?
    @State private var selected = ""
    @State private var busy = false
    @State private var errorText = ""

    var body: some View {
      NavigationContainer {
        List {
          Section {
            Text(thread["label"].string).font(.headline)
            Text(tr("转交后将保留聊天记录，清除未发送的草稿。新坐席需要重新获得用户授权。"))
              .font(.footnote).foregroundStyle(.secondary)
          }
          if !errorText.isEmpty { Text(errorText).foregroundStyle(.red) }
          Section(tr("在班坐席")) {
            if let targets {
              if targets.isEmpty { Text(tr("暂无可接待的其他坐席")).foregroundStyle(.secondary) }
              ForEach(targets, id: \.id) { target in
                Button {
                  selected = target.id
                } label: {
                  HStack {
                    VStack(alignment: .leading, spacing: 5) {
                      Text(target.name).foregroundStyle(.primary)
                      Text(
                        tr(
                          "{0} · 接待 {1}/{2}", target["foreground"].flag ? tr("前台在线") : tr("在班"),
                          target["active"].int, target["capacity"].int)
                      )
                      .font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    if selected == target.id {
                      Image(systemName: "checkmark").accessibilityHidden(true)
                    }
                  }
                }.accessibilityAddTraits(selected == target.id ? .isSelected : [])
              }
            } else if errorText.isEmpty {
              ProgressView()
            }
            Button(tr("刷新坐席")) { Task { await load() } }
          }
        }.disabled(busy)
          .navigationTitle(tr("转交会话")).navigationBarTitleDisplayMode(.inline)
          .toolbar {
            ToolbarItem(placement: .cancellationAction) {
              Button(tr("取消")) { dismiss() }.disabled(busy)
            }
            ToolbarItem(placement: .confirmationAction) {
              Button(tr("确认转交")) { Task { await transfer() } }
                .disabled(busy || selected.isEmpty || thread["owner_id"].string.isEmpty)
            }
          }
      }
      .interactiveDismissDisabled(busy)
      .task { await load() }
    }

    private func load() async {
      guard !busy else { return }
      busy = true
      defer { busy = false }
      selected = ""
      targets = nil
      errorText = ""
      do {
        let available = try await api.call("deskTargets")
        targets = available.items.filter { $0.id != thread["owner_id"].string }
      } catch { errorText = error.localizedDescription }
    }
    private func transfer() async {
      guard !busy, targets?.contains(where: { $0.id == selected }) == true else { return }
      busy = true
      defer { busy = false }
      do {
        _ = try await api.call(
          "deskTransfer",
          [
            "id": thread["id"], "owner": thread["owner_id"], "target": .string(selected),
            "round": thread["round"],
          ])
        dismiss()
        done()
      } catch {
        errorText =
          (error as? Failure)?.code == "conflict"
          ? tr("会话归属或坐席状态已变化，请刷新后重新选择。") : error.localizedDescription
        targets = nil
        selected = ""
      }
    }
  }
#endif
