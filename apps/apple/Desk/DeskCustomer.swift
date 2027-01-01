import SwiftUI

struct DeskCustomer: View {
  @EnvironmentObject private var model: DeskModel
  @Environment(\.scenePhase) private var phase
  let route: DeskRoute
  @State private var info = Value.none
  @State private var failed = false
  @State private var retry = 0
  @State private var copied = false
  @State private var history = false
  private var profile: Value { info["profile"] }
  private var canRead: Bool { !profile.fields.isEmpty && model.capabilities.contains("profile") }

  private var state: String {
    switch profile["state"].string {
    case "active": tr("有效")
    case "expired": tr("已过期")
    case "quota_exhausted": tr("流量已用完")
    case "suspended": tr("已停用")
    case "closed": tr("已注销")
    default: tr("未开通")
    }
  }

  private func detail(_ name: String, _ value: String) -> some View {
    HStack(alignment: .firstTextBaseline) {
      Text(name).foregroundStyle(.secondary)
      Spacer()
      Text(value).multilineTextAlignment(.trailing)
    }.accessibilityElement(children: .combine)
  }

  @ViewBuilder private var account: some View {
    Section(tr("客户资料")) {
      if !info["member"].flag {
        Text(tr("访客尚未登录，无法核验会员身份。")).foregroundStyle(.secondary)
      } else if !canRead {
        Text(tr("当前坐席无会员资料权限")).foregroundStyle(.secondary)
      } else {
        HStack(spacing: 12) {
          DeskAvatar(source: profile)
          VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 4) {
              let email = profile["email"].string
              Text(verbatim: email).font(.headline).fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
              if !email.isEmpty {
                Button {
                  UIPasteboard.general.string = email
                  copied = true
                } label: {
                  Image(systemName: copied ? "checkmark" : "doc.on.doc").frame(
                    width: 44, height: 44
                  ).contentShape(Rectangle())
                }.buttonStyle(.borderless).accessibilityLabel(Text(copied ? tr("已复制") : tr("复制邮箱")))
                  .task(id: copied) {
                    if copied {
                      try? await Task.sleep(nanoseconds: 2_000_000_000)
                      if !Task.isCancelled { copied = false }
                    }
                  }
              }
            }
            Text(tr("会员号") + " " + String(profile["member_no"].int)).font(.subheadline)
              .foregroundStyle(.secondary)
          }
        }
        detail(tr("佣金余额"), profile.fields["commission"]?.price ?? "—")
        detail(tr("钱包余额"), profile.fields["balance"]?.price ?? "—")
        detail(tr("套餐状态"), state)
        if profile["state"].string != "no_plan" {
          detail(tr("套餐"), profile["plan"].string)
          detail(tr("可用流量"), profile["remaining"].bytes + " / " + profile["quota"].bytes)
          detail(tr("到期时间"), profile["expires"].date)
          detail(
            tr("设备"),
            String(profile["devices"].int) + " / "
              + (profile["limit"].int > 0 ? String(profile["limit"].int) : tr("不限")))
        }
      }
    }
    if model.capabilities.contains("profile") {
      let env = info["environment"]
      Section(tr("会话来源")) {
        if env.fields.isEmpty {
          Text(tr("未上报")).foregroundStyle(.secondary)
        } else {
          let version = env["version"].string
          let os = env["os"].string
          detail(
            env["kind"].string == "web" ? tr("浏览器版本") : tr("客户端版本"),
            version.isEmpty ? tr("未上报") : version)
          detail(tr("操作系统"), os.isEmpty ? tr("未上报") : os)
        }
      }
    }
    if model.capabilities.contains("orders"), case .array(let orders) = info["orders"] {
      Section(tr("最近订单")) {
        if orders.isEmpty { Text(tr("暂无订单")).foregroundStyle(.secondary) }
        ForEach(orders.indices, id: \.self) { index in
          let order = orders[index]
          VStack(alignment: .leading, spacing: 4) {
            detail(order["plan"].string, order["payable"].price)
            Text(
              tr(
                "尾号 {0} · {1} · {2}", order["number"].string, orderStatus(order),
                order["created"].date)
            )
            .font(.footnote).foregroundStyle(.secondary)
          }
        }
      }
    }
  }

  private func orderStatus(_ order: Value) -> String {
    switch order["state"].string {
    case "pending": tr("待支付")
    case "paid": tr("已支付")
    case "expired": tr("已过期")
    case "cancelled", "canceled": tr("已取消")
    case "refunded": tr("已退款")
    default: order["state"].string
    }
  }

  var body: some View {
    List {
      if failed {
        Button(tr("同步失败，点此重试")) { retry += 1 }
      }
      if info.fields.isEmpty {
        if !failed { ProgressView() }
      } else {
        if route.kind == .customer {
          Button {
            model.path = [DeskRoute(route, kind: .chat)]
          } label: {
            Label(tr("继续接待"), systemImage: "bubble.left.and.bubble.right")
          }
        }
        if model.capabilities.contains("diagnose"), info["member"].flag,
          let chat = model.verifiedChat(route.id), chat["mine"].flag, !chat["closed"].flag {
          NavigationLink {
            RemoteAssistance(api: model.api, thread: route.id, round: chat["round"].int)
          } label: { Label(tr("远程协助"), systemImage: "checkmark.shield") }
        }
        if canRead {
          Picker(tr("客户资料"), selection: $history) {
            Text(tr("客户资料")).tag(false)
            Text(tr("历史会话")).tag(true)
          }.pickerStyle(.segmented)
        }
        if canRead && history { DeskHistory(id: route.id) } else { account }
      }
    }
    .navigationTitle(route.label).navigationBarTitleDisplayMode(.inline)
    .task(id: phase == .active ? retry : nil) {
      guard phase == .active else { return }
      let generation = model.serial
      if let cached = model.customerInfo[route.id], model.capabilities.contains("profile") {
        info = cached
      }
      while !Task.isCancelled {
        do {
          let next = try await model.api.call("deskContext", ["id": .string(route.id)])
          guard !Task.isCancelled, generation == model.serial else { return }
          failed = false
          info = next
          if model.customerInfo.count >= 20, let key = model.customerInfo.keys.first { model.customerInfo[key] = nil }
          model.customerInfo[route.id] = next
        } catch {
          guard !Task.isCancelled, generation == model.serial else { return }
          failed = true
          if let fault = error as? Failure, ["forbidden", "unauthorized", "not_found"].contains(fault.code) {
            info = .none
            model.discard(route.id)
            if model.path.last == route { model.path = [] }
            model.failure(error)
          }
          return
        }
        do { try await Task.sleep(nanoseconds: 15_000_000_000) } catch { return }
      }
    }
  }
}

private struct DeskHistory: View {
  @EnvironmentObject private var model: DeskModel
  @Environment(\.scenePhase) private var phase
  let id: String
  @State private var page = Value.none
  @State private var failed = false
  @State private var query = HistoryQuery()

  private struct HistoryQuery: Hashable {
    var round = 0
    var before = [Int]()
    var retry = 0
  }

  var body: some View {
    Section(tr("历史会话")) {
      if failed {
        Button(tr("同步失败，点此重试")) { query.retry += 1 }
      } else if page.fields.isEmpty {
        ProgressView()
      } else if page["rounds"].items.isEmpty {
        Text(tr("暂无已结束的会话")).foregroundStyle(.secondary)
      } else {
        Menu(tr("第 {0} 次咨询", page["round"].int)) {
          Button(tr("最近会话")) { query = HistoryQuery() }
          ForEach(page["rounds"].items.indices, id: \.self) { i in
            let item = page["rounds"].items[i]
            Button(tr("第 {0} 次咨询 · {1}", item["round"].int, item["started"].date)) {
              query = HistoryQuery(round: item["round"].int)
            }
          }
        }
        if page["more"].flag, let first = page["messages"].items.first {
          Button(tr("更早消息")) {
            query.round = page["round"].int
            query.before.append(first["seq"].int)
          }
        }
        if !query.before.isEmpty { Button(tr("较新消息")) { _ = query.before.popLast() } }
        DeskTranscript(messages: page["messages"].items)
      }
    }
    .task(id: phase == .active ? query : nil) {
      guard phase == .active else { return }
      let generation = model.serial
      let current = query
      page = .none
      failed = false
      do {
        let next = try await model.api.call(
          "deskHistory",
          [
            "id": .string(id), "round": .number(current.round),
            "before": .number(current.before.last ?? 0),
          ])
        guard !Task.isCancelled, generation == model.serial, query == current else {
          return
        }
        page = next
      } catch {
        guard !Task.isCancelled, generation == model.serial, query == current else {
          return
        }
        failed = true
        if (error as? Failure)?.code == "unauthorized" { model.failure(error) }
      }
    }
  }
}
