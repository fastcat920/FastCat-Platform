import SwiftUI

struct NotificationPreferences: View {
  @EnvironmentObject private var model: InboxModel
  #if !FCP_DESK
    #if os(macOS)
      @EnvironmentObject private var navigation: ToolNavigation
    #else
      @Environment(\.dismiss) private var dismiss
    #endif
  #endif
  @State private var saveTask: Task<Void, Never>?
  @State private var saved = Value.none
  @State private var disabled: Set<String> = []
  @State private var muted: Set<String> = []
  @State private var marketingAlerts = false
  @State private var language = "zh"
  @State private var start = 0
  @State private var end = 0
  @State private var offset = 480
  @State private var busy = false
  @State private var failed = false
  @State private var telegram = Value.none
  @State private var unlink = false
  @State private var ticket: URL?
  #if FCP_DESK
    private let categories = [
      ("接待队列", ["desk.new", "desk.handoff", "desk.assignment"]),
      ("会话新消息", ["desk.message"]),
      ("等待超时", ["desk.timeout"]),
    ]
  #else
    private let categories = [
      (
        "账号与安全",
        [
          "account.security", "account.device", "account.revoked", "account.welcome",
          "account.rights",
        ]
      ),
      (
        "套餐与流量",
        [
          "plan.expiring", "plan.expired", "plan.changed", "traffic.low", "traffic.empty",
          "traffic.reset",
        ]
      ),
      ("订单与支付", ["order.paid", "order.refund"]),
      ("在线客服", ["support.reply"]),
      ("系统与公告", ["announcement.normal", "announcement.important", "announcement.maintenance", "announcement.urgent", "account.broadcast", "client.update"]),
      (
        "奖励与权益",
        [
          "marketing.coupon", "marketing.gift", "marketing.referral",
          "marketing.expiry", "marketing.update",
        ]
      ),
      ("营销推广", ["marketing.promotion"]),
    ]
  #endif
  private func receive(_ group: [String], in hidden: Binding<Set<String>>) -> Binding<Bool> {
    Binding(
      get: { !group.allSatisfy { hidden.wrappedValue.contains($0) } },
      set: { enabled in
        if enabled {
          hidden.wrappedValue.subtract(group)
        } else {
          hidden.wrappedValue.formUnion(group)
        }
      })
  }
  @ViewBuilder private func time(_ title: String, _ value: Binding<Int>) -> some View {
    HStack {
      Text(title)
      Spacer()
      Picker(title, selection: value) {
        ForEach(
          Array(Set(Array(stride(from: 0, to: 1440, by: 30)) + [value.wrappedValue])).sorted(),
          id: \.self
        ) { minute in
          Text(String(format: "%02d:%02d", minute / 60, minute % 60)).tag(minute)
        }
      }.labelsHidden().accessibilityLabel(title)
        #if os(iOS)
          .pickerStyle(.menu)
        #endif
    }
  }
  var body: some View {
    InboxPage {
      if failed {
        Button(tr("重试")) { Task { await load() } }
      } else if saved.fields.isEmpty {
        ProgressView()
      } else {
        Block(title: tr("本机通知")) {
          Text(model.pushDescription).foregroundStyle(.secondary)
          Button(model.pushOptIn ? tr("关闭本机通知") : tr("开启本机通知")) {
            Task { await NoticeBridge.shared.change(model, enable: !model.pushOptIn) }
          }
          Text(tr("出于隐私保护，锁屏仅显示提醒。")).font(.footnote).foregroundStyle(.secondary)
        }
        Block(title: tr("接收通知")) {
          Toggle(tr("客户端推送"), isOn: receive(["push"], in: $disabled))
          Toggle(tr("邮件通知"), isOn: receive(["mail"], in: $disabled))
          Toggle(tr("Telegram 私聊"), isOn: receive(["telegram"], in: $disabled))
          Picker(tr("通知语言"), selection: $language) {
            Text("中文").tag("zh")
            Text("English").tag("en")
          }
        }
        Block(title: tr("消息类型")) {
          ForEach(categories.indices, id: \.self) { i in
            let keys = categories[i].1
            let partial = keys.contains { muted.contains($0) } && keys.contains { !muted.contains($0) }
            Toggle(tr(categories[i].0) + (partial ? " · " + tr("部分开启") : ""), isOn: receive(categories[i].1, in: $muted))
          }
          #if !FCP_DESK
            Toggle(tr("接收营销公告提醒"), isOn: $marketingAlerts)
          #endif
        }
        Block(title: tr("免打扰")) {
          time(tr("开始时间"), $start)
          time(tr("结束时间"), $end)
          Text(
            tr(
              "当前时区 UTC{0}",
              String(
                format: "%@%02d:%02d", offset < 0 ? "-" : "+", abs(offset) / 60, abs(offset) % 60)))
          Button(tr("使用本机时区")) { offset = TimeZone.current.secondsFromGMT() / 60 }
          Text(tr("时间相同时关闭免打扰，消息中心仍会保留提醒。")).font(.footnote).foregroundStyle(.secondary)
        }
        Button(tr("保存设置")) { saveTask = Task { await save() } }.buttonStyle(.borderedProminent).disabled(busy)
        if telegram["enabled"].flag || telegram["linked"].flag {
          Block(title: "Telegram") {
            Text(telegram["linked"].flag ? tr("已绑定") : tr("未绑定"))
            if telegram["linked"].flag {
              Button(unlink ? tr("确认解绑") : tr("解除 Telegram 绑定")) {
                if unlink { Task { await bot(true) } } else { unlink = true }
              }.disabled(busy)
              if unlink { Button(tr("取消")) { unlink = false } }
            } else {
              #if !os(tvOS)
                Button(tr("绑定 Telegram")) { Task { await bot(false) } }.disabled(busy)
                if let ticket {
                  Text(tr("请在 5 分钟内通过 Telegram 确认绑定。"))
                  SwiftUI.Link(tr("打开 Telegram"), destination: ticket)
                }
              #endif
            }
            Button(tr("刷新")) { Task { await refreshBot() } }
          }
        }
      }
      #if FCP_DESK
        Button(tr("返回消息中心")) { model.sheet = .notices }
      #endif
    }.task { await load() }
      .onDisappear { saveTask?.cancel() }
  }
  private func load() async {
    let generation = model.sessionGeneration
    do {
      let profile = try await model.api.call("noticePreferences")
      guard generation == model.sessionGeneration, !Task.isCancelled else { return }
      let prefs = profile["preferences"]
      saved = profile
      disabled = Set(prefs["disabled"].items.map(\.string))
      muted = Set(prefs["muted"].items.map(\.string))
      marketingAlerts = prefs["announcementMarketing"].flag
      language = prefs["language"].string
      start = prefs["quietStart"].int
      end = prefs["quietEnd"].int
      offset = prefs["offset"].int
      failed = false
      await refreshBot()
    } catch {
      if generation == model.sessionGeneration {
        failed = true
        model.handle(error)
      }
    }
  }
  private func save() async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    let generation = model.sessionGeneration
    do {
      _ = try await model.api.call(
        "noticeSave",
        [
          "revision": saved["revision"],
          "preferences": .object([
            "disabled": .array(disabled.sorted().map(Value.string)),
            "muted": .array(muted.sorted().map(Value.string)),
            "announcementMarketing": .bool(marketingAlerts),
            "language": .string(language), "offset": .number(offset), "quietStart": .number(start),
            "quietEnd": .number(end),
          ]),
        ])
      guard !Task.isCancelled, generation == model.sessionGeneration else { return }
      #if FCP_DESK
        if model.sheet == .noticeSettings { model.sheet = .notices }
      #elseif os(macOS)
        if navigation.stack.last == .noticeSettings { navigation.stack.removeLast() }
      #else
        dismiss()
      #endif
    } catch { if !Task.isCancelled, generation == model.sessionGeneration { model.handle(error) } }
  }
  private func refreshBot() async {
    let generation = model.sessionGeneration
    if let next = try? await model.api.call("noticeBot"), generation == model.sessionGeneration {
      telegram = next
      if next["linked"].flag { ticket = nil }
    }
  }
  private func bot(_ removing: Bool) async {
    guard !busy else { return }
    busy = true
    defer { busy = false }
    let generation = model.sessionGeneration
    do {
      let result = try await model.api.call(
        removing ? "noticeUnlink" : "noticeLink", ["confirmed": true])
      guard generation == model.sessionGeneration else { return }
      if !removing, let url = URL(string: result["url"].string), url.scheme == "https",
        url.host == "t.me"
      {
        ticket = url
      }
      unlink = false
      await refreshBot()
    } catch { if generation == model.sessionGeneration { model.handle(error) } }
  }
}
