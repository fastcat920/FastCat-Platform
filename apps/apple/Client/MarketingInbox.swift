import SwiftUI

struct MarketingInbox: View {
  @EnvironmentObject private var model: Member
  @State private var saving = false

  var body: some View {
    let items = model.snapshot["marketing"]["items"].items
    if items.isEmpty { Text(tr("暂无记录")).foregroundStyle(.secondary) }
    if items.contains(where: { !$0["read"].flag }) {
      Button(tr("本页标为已读")) { Task { await read(items) } }.fcAction(.secondary, size: .medium, loading: saving).disabled(saving)
    }
    ForEach(items, id: \.messageID) { item in
      Block {
        Action(title: tr(item["title"].string), icon: item["read"].flag ? "envelope.open" : "envelope.fill",
               value: item["time"].date) {
          Task { await read([item], target: item["target"].string) }
        }
        .accessibilityValue(item["read"].flag ? tr("已读") : tr("未读"))
        .disabled(saving)
        if !item["body"].string.isEmpty { Text(tr(item["body"].string)).foregroundStyle(.secondary) }
      }
    }
  }

  private func read(_ items: [Value], target: String = "") async {
    guard !saving else { return }
    let generation = model.sessionGeneration
    saving = true
    defer { saving = false }
    do {
      let ids = items.filter { !$0["read"].flag }.map { $0["id"] }
      if !ids.isEmpty {
        _ = try await model.api.call("marketingRead", ["ids": .array(ids)])
        try await model.refresh()
      }
      guard generation == model.sessionGeneration, model.sheet == .news else { return }
      switch target {
      case "coupons": model.sheet = .coupons
      case "gifts": model.sheet = .giftHistory
      case "store", "invite", "home":
        model.sheet = nil
        model.tab = target == "store" ? 1 : (target == "invite" ? 2 : 0)
      default: break
      }
    } catch { if generation == model.sessionGeneration { model.handle(error) } }
  }
}

private extension Value {
  var messageID: Int { self["id"].int }
}

struct OfferRecords<Row: View>: View {
  let endpoint: String
  @ViewBuilder let row: (Value) -> Row
  @EnvironmentObject private var model: Member
  @State private var records: [Value]?
  @State private var failed = false

  var body: some View {
    ToolForm {
      if endpoint == "giftHistory" {
        Action(title: tr("兑换礼品卡"), icon: "gift") { model.sheet = .redeem }
      }
      if let records {
        if records.isEmpty { Text(tr("暂无记录")).foregroundStyle(.secondary) }
        ForEach(records.indices, id: \.self) { index in
          row(records[index])
            #if os(tvOS)
              .tvReadingFocus()
            #endif
        }
      } else if failed {
        Button(tr("重试")) { Task { await load() } }.fcAction(.secondary, size: .small)
      } else {
        ProgressView()
      }
    }.task(id: endpoint) { await load() }
  }

  private func load() async {
    let generation = model.sessionGeneration
    failed = false
    do {
      let list = try await model.api.call(endpoint)
      if !Task.isCancelled, generation == model.sessionGeneration { records = list.items }
    } catch {
      if !Task.isCancelled, generation == model.sessionGeneration {
        failed = true
        model.handle(error)
      }
    }
  }
}

